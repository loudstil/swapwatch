// Package store keeps swap history in SQLite. Only the recorder writes;
// the screen opens the database read-only.
//
// The database uses the classic rollback journal, not WAL: readers of a WAL
// database need write access to its -shm file, which a member of the
// swapwatch group does not have. Writes are a few kilobytes every few
// seconds, so the journal mode costs nothing here.
//
// Process names, users and services are stored once in a names table and
// referenced by id. Full command lines are never stored.
package store

import (
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	_ "modernc.org/sqlite" // registers the "sqlite" driver

	"github.com/loudstil/swapwatch/internal/procfs"
	"github.com/loudstil/swapwatch/internal/sampler"
)

// SchemaVersion is stored in meta. A reader refuses a newer schema.
const SchemaVersion = 1

// DefaultPath is where the systemd service keeps its history.
const DefaultPath = "/var/lib/swapwatch/history.db"

// Errors a caller may want to tell apart.
var (
	ErrNoHistory = errors.New("no history database")
	ErrLocked    = errors.New("another recorder is writing this database")
)

const schema = `
CREATE TABLE IF NOT EXISTS meta (
	key   TEXT PRIMARY KEY,
	value TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS names (
	id   INTEGER PRIMARY KEY,
	name TEXT NOT NULL UNIQUE
);
CREATE TABLE IF NOT EXISTS samples (
	id            INTEGER PRIMARY KEY,
	t             INTEGER NOT NULL, -- Unix milliseconds
	swap_total    INTEGER NOT NULL,
	swap_used     INTEGER NOT NULL,
	swap_in       REAL    NOT NULL, -- bytes per second
	swap_out      REAL    NOT NULL,
	pressure      REAL,             -- some avg10 %, NULL without PSI
	mem_total     INTEGER NOT NULL,
	mem_available INTEGER NOT NULL,
	unattributed  INTEGER NOT NULL,
	partial       INTEGER NOT NULL,
	window_s      REAL    NOT NULL, -- seconds the changes cover
	cause_pid     INTEGER,
	cause_name    INTEGER REFERENCES names(id),
	cause_change  INTEGER,
	cause_seconds REAL
);
CREATE INDEX IF NOT EXISTS samples_t ON samples(t);
CREATE TABLE IF NOT EXISTS procs (
	sample_id   INTEGER NOT NULL,
	kind        INTEGER NOT NULL, -- 0 swap holder, 1 RAM grower
	rank        INTEGER NOT NULL,
	pid         INTEGER NOT NULL,
	start       INTEGER NOT NULL, -- clock ticks since boot
	name        INTEGER NOT NULL REFERENCES names(id),
	user        INTEGER NOT NULL REFERENCES names(id),
	service     INTEGER NOT NULL REFERENCES names(id),
	swap        INTEGER NOT NULL,
	ram         INTEGER NOT NULL,
	swap_change INTEGER NOT NULL,
	ram_change  INTEGER NOT NULL,
	PRIMARY KEY (sample_id, kind, rank)
) WITHOUT ROWID;
`

// Kinds of process rows.
const (
	KindHolder = 0
	KindGrower = 1
)

// Sample is one recorded moment.
type Sample struct {
	Time         time.Time
	SwapTotal    uint64
	SwapUsed     uint64
	SwapIn       float64
	SwapOut      float64
	Pressure     *float64
	MemTotal     uint64
	MemAvailable uint64
	Unattributed uint64
	Partial      bool
	Window       float64
	Cause        *sampler.Cause
	Holders      []Proc
	Growers      []Proc
}

// Proc is one process at a sample.
type Proc struct {
	PID        int
	Start      uint64
	Name       string
	User       string
	Service    string
	Swap       uint64
	RAM        uint64
	SwapChange int64
	RAMChange  int64
}

// NewSample builds a sample from the screen's two reports, which must be
// grouped by process, and the snapshot they end with. It keeps the top
// holders by swap and the top growers by RAM plus swap growth.
func NewSample(tick, window sampler.Report, cur sampler.Snapshot, holders, growers int) Sample {
	s := Sample{
		Time:         window.Time,
		SwapTotal:    tick.SwapTotal,
		SwapUsed:     tick.SwapUsed,
		SwapIn:       tick.SwapInRate,
		SwapOut:      tick.SwapOutRate,
		Pressure:     tick.PressurePercent,
		MemTotal:     tick.MemTotal,
		MemAvailable: tick.MemAvailable,
		Unattributed: window.UnattributedSwap,
		Partial:      window.PartialView,
		Window:       window.IntervalSeconds,
		Cause:        window.LikelyCause,
	}
	proc := func(r sampler.Row) Proc {
		p := Proc{Name: r.Name, PID: r.PID, User: r.User, Swap: r.Swap, RAM: r.RAM, SwapChange: r.SwapChange, RAMChange: r.RAMChange}
		if len(r.Members) > 0 {
			p.Start = r.Members[0].Start
			if cp, ok := cur.Procs[r.Members[0]]; ok {
				p.Service = procfs.ServiceName(cp.Cgroup)
			}
		}
		return p
	}
	rows := window.Rows // sorted by swap, largest first
	for i := 0; i < len(rows) && i < holders; i++ {
		s.Holders = append(s.Holders, proc(rows[i]))
	}
	grow := func(r sampler.Row) int64 { return r.RAMChange + r.SwapChange }
	var g []sampler.Row
	for _, r := range rows {
		if grow(r) > 0 {
			g = append(g, r)
		}
	}
	sortRows(g, func(a, b sampler.Row) bool { return grow(a) > grow(b) })
	for i := 0; i < len(g) && i < growers; i++ {
		s.Growers = append(s.Growers, proc(g[i]))
	}
	return s
}

// dsn builds a SQLite URI for path with the given query parameters.
func dsn(path string, readOnly bool) string {
	q := url.Values{}
	q.Add("_pragma", "busy_timeout(5000)")
	if readOnly {
		q.Add("mode", "ro")
	} else {
		q.Add("_pragma", "journal_mode(delete)")
	}
	u := url.URL{Scheme: "file", Path: path, RawQuery: q.Encode()}
	return u.String()
}

// Meta is what the recorder writes about itself.
type Meta struct {
	Interval time.Duration
	Keep     time.Duration
	Host     string
}

// Writer is the recorder's handle. It holds an exclusive lock on
// PATH.lock, so two recorders cannot write the same history. The lock is a
// separate file because on macOS and BSD flock and SQLite's own fcntl locks
// on the same file conflict.
type Writer struct {
	db    *sql.DB
	lock  *os.File
	names map[string]int64
}

// Create opens or creates the database at path for writing. The folder is
// created 0750 and the file 0640, so only the owner and its group (the
// systemd service sets swapwatch) can read history.
func Create(path string, m Meta) (*Writer, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path+".lock", os.O_RDWR|os.O_CREATE, 0o640)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, fmt.Errorf("%s: %w", path, ErrLocked)
		}
		return nil, err
	}
	// Create the database file ourselves, so its mode is 0640 rather than
	// SQLite's default 0644.
	df, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o640)
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	_ = df.Close()
	db, err := sql.Open("sqlite", dsn(path, false))
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	db.SetMaxOpenConns(1)
	w := &Writer{db: db, lock: f, names: map[string]int64{}}
	if err := w.init(m); err != nil {
		_ = w.Close()
		return nil, err
	}
	return w, nil
}

func (w *Writer) init(m Meta) error {
	// auto_vacuum only takes effect before the first table is created.
	if _, err := w.db.Exec(`PRAGMA auto_vacuum = INCREMENTAL`); err != nil {
		return err
	}
	if _, err := w.db.Exec(schema); err != nil {
		return err
	}
	var v string
	err := w.db.QueryRow(`SELECT value FROM meta WHERE key = 'schema'`).Scan(&v)
	switch {
	case errors.Is(err, sql.ErrNoRows):
	case err != nil:
		return err
	case v != strconv.Itoa(SchemaVersion):
		return fmt.Errorf("history schema %s; this swapwatch writes %d", v, SchemaVersion)
	}
	for k, val := range map[string]string{
		"schema":   strconv.Itoa(SchemaVersion),
		"interval": m.Interval.String(),
		"keep":     m.Keep.String(),
		"host":     m.Host,
	} {
		if _, err := w.db.Exec(`INSERT INTO meta(key, value) VALUES (?, ?)
			ON CONFLICT(key) DO UPDATE SET value = excluded.value`, k, val); err != nil {
			return err
		}
	}
	return nil
}

// Close releases the database and the lock.
func (w *Writer) Close() error {
	err := w.db.Close()
	if cerr := w.lock.Close(); err == nil {
		err = cerr
	}
	return err
}

// Write stores one sample in a single transaction.
func (w *Writer) Write(s Sample) error {
	tx, err := w.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	// Names added in this transaction are cached only once it commits.
	added := map[string]int64{}

	var causePID, causeName, causeChange, causeSecs any // NULL without a cause
	if c := s.Cause; c != nil {
		id, err := w.name(tx, c.Name, added)
		if err != nil {
			return err
		}
		causePID, causeName, causeChange, causeSecs = c.PID, id, c.MemoryChange, c.Seconds
	}
	var pressure any
	if s.Pressure != nil {
		pressure = *s.Pressure
	}
	res, err := tx.Exec(`INSERT INTO samples (t, swap_total, swap_used, swap_in, swap_out, pressure,
		mem_total, mem_available, unattributed, partial, window_s,
		cause_pid, cause_name, cause_change, cause_seconds)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		s.Time.UnixMilli(), int64(s.SwapTotal), int64(s.SwapUsed), s.SwapIn, s.SwapOut, pressure,
		int64(s.MemTotal), int64(s.MemAvailable), int64(s.Unattributed), s.Partial, s.Window,
		causePID, causeName, causeChange, causeSecs)
	if err != nil {
		return err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return err
	}
	for kind, list := range [][]Proc{KindHolder: s.Holders, KindGrower: s.Growers} {
		for rank, p := range list {
			ids := [3]int64{}
			for i, n := range []string{p.Name, p.User, p.Service} {
				if ids[i], err = w.name(tx, n, added); err != nil {
					return err
				}
			}
			if _, err := tx.Exec(`INSERT INTO procs (sample_id, kind, rank, pid, start, name, user, service,
				swap, ram, swap_change, ram_change) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				id, kind, rank, p.PID, int64(p.Start), ids[0], ids[1], ids[2],
				int64(p.Swap), int64(p.RAM), p.SwapChange, p.RAMChange); err != nil {
				return err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	for n, id := range added {
		w.names[n] = id
	}
	return nil
}

// name returns the id of a name, adding it when new. New ids go to added
// rather than the cache, so a rolled-back transaction leaves no stale id.
func (w *Writer) name(tx *sql.Tx, n string, added map[string]int64) (int64, error) {
	if id, ok := w.names[n]; ok {
		return id, nil
	}
	if id, ok := added[n]; ok {
		return id, nil
	}
	if _, err := tx.Exec(`INSERT OR IGNORE INTO names(name) VALUES (?)`, n); err != nil {
		return 0, err
	}
	var id int64
	if err := tx.QueryRow(`SELECT id FROM names WHERE name = ?`, n).Scan(&id); err != nil {
		return 0, err
	}
	added[n] = id
	return id, nil
}

// Prune deletes samples older than before and returns how many went.
func (w *Writer) Prune(before time.Time) (int64, error) {
	tx, err := w.db.Begin()
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	ms := before.UnixMilli()
	if _, err := tx.Exec(`DELETE FROM procs WHERE sample_id IN (SELECT id FROM samples WHERE t < ?)`, ms); err != nil {
		return 0, err
	}
	res, err := tx.Exec(`DELETE FROM samples WHERE t < ?`, ms)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	if n > 0 {
		_, err = w.db.Exec(`PRAGMA incremental_vacuum`)
	}
	return n, err
}
