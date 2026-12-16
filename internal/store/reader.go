package store

import (
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"sort"
	"strconv"
	"time"

	"github.com/loudstil/swapwatch/internal/peak"
	"github.com/loudstil/swapwatch/internal/sampler"
)

// Reader opens history read-only, as the screen does.
type Reader struct {
	db *sql.DB
}

// Open opens the database at path read-only. It returns ErrNoHistory when
// the file does not exist, and fs.ErrPermission when the user may not read
// it (not in the swapwatch group).
func Open(path string) (*Reader, error) {
	f, err := os.Open(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, ErrNoHistory
	case err != nil:
		return nil, err
	}
	_ = f.Close()
	db, err := sql.Open("sqlite", dsn(path, true))
	if err != nil {
		return nil, err
	}
	r := &Reader{db: db}
	if _, err := r.Info(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return r, nil
}

// Close closes the database.
func (r *Reader) Close() error { return r.db.Close() }

// Info describes the history.
type Info struct {
	Interval time.Duration // the recorder's sampling interval
	Keep     time.Duration
	Host     string
	First    time.Time // zero when there are no samples
	Last     time.Time
}

// Running reports whether the recorder looks alive: its last sample is no
// older than three intervals.
func (i Info) Running(now time.Time) bool {
	return !i.Last.IsZero() && now.Sub(i.Last) <= 3*max(i.Interval, time.Second)
}

// Info reads the recorder's settings and the span of history.
func (r *Reader) Info() (Info, error) {
	var i Info
	rows, err := r.db.Query(`SELECT key, value FROM meta`)
	if err != nil {
		return i, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return i, err
		}
		switch k {
		case "schema":
			if n, _ := strconv.Atoi(v); n > SchemaVersion {
				return i, fmt.Errorf("history schema %d is newer than this swapwatch (%d)", n, SchemaVersion)
			}
		case "interval":
			i.Interval, _ = time.ParseDuration(v)
		case "keep":
			i.Keep, _ = time.ParseDuration(v)
		case "host":
			i.Host = v
		}
	}
	if err := rows.Err(); err != nil {
		return i, err
	}
	var first, last sql.NullInt64
	if err := r.db.QueryRow(`SELECT MIN(t), MAX(t) FROM samples`).Scan(&first, &last); err != nil {
		return i, err
	}
	if first.Valid {
		i.First, i.Last = time.UnixMilli(first.Int64), time.UnixMilli(last.Int64)
	}
	return i, nil
}

// Buckets splits [from, to) into n slices and returns the highest swap used
// in each, or NaN where there is no sample, like peak.Series.Buckets.
func (r *Reader) Buckets(from, to time.Time, n int) ([]float64, error) {
	out := make([]float64, n)
	for i := range out {
		out[i] = math.NaN()
	}
	f, t := from.UnixMilli(), to.UnixMilli()
	if n <= 0 || t <= f {
		return out, nil
	}
	rows, err := r.db.Query(`SELECT (t - ?1) * ?2 / (?3 - ?1) AS b, MAX(swap_used)
		FROM samples WHERE t >= ?1 AND t < ?3 GROUP BY b`, f, n, t)
	if err != nil {
		return out, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var b, v int64
		if err := rows.Scan(&b, &v); err != nil {
			return out, err
		}
		if b >= 0 && b < int64(n) {
			out[b] = float64(v)
		}
	}
	return out, rows.Err()
}

// Ref points at a recorded peak.
type Ref struct {
	ID    int64
	Time  time.Time
	Used  uint64
	Total uint64
}

// Max returns the sample with the most swap used in [from, to], the
// earliest if several tie. ok is false when there is none.
func (r *Reader) Max(from, to time.Time) (ref Ref, ok bool, err error) {
	var t, used, total int64
	err = r.db.QueryRow(`SELECT id, t, swap_used, swap_total FROM samples
		WHERE t >= ? AND t <= ? ORDER BY swap_used DESC, t ASC LIMIT 1`,
		from.UnixMilli(), to.UnixMilli()).Scan(&ref.ID, &t, &used, &total)
	if errors.Is(err, sql.ErrNoRows) {
		return ref, false, nil
	}
	if err != nil {
		return ref, false, err
	}
	ref.Time, ref.Used, ref.Total = time.UnixMilli(t), uint64(used), uint64(total)
	return ref, true, nil
}

// DailyPeaks returns the highest sample of each calendar day in loc within
// [from, to], newest day first.
func (r *Reader) DailyPeaks(from, to time.Time, loc *time.Location) ([]Ref, error) {
	rows, err := r.db.Query(`SELECT id, t, swap_used, swap_total FROM samples
		WHERE t >= ? AND t <= ? ORDER BY t`, from.UnixMilli(), to.UnixMilli())
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Ref
	var day string
	for rows.Next() {
		var ref Ref
		var t, used, total int64
		if err := rows.Scan(&ref.ID, &t, &used, &total); err != nil {
			return nil, err
		}
		ref.Time, ref.Used, ref.Total = time.UnixMilli(t).In(loc), uint64(used), uint64(total)
		d := ref.Time.Format("2006-01-02")
		switch {
		case d != day:
			out = append(out, ref)
			day = d
		case ref.Used > out[len(out)-1].Used:
			out[len(out)-1] = ref
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, nil
}

// Peak loads a recorded sample with its processes as a peak.
func (r *Reader) Peak(id int64) (*peak.Peak, error) {
	var (
		t, used, total, unattr int64
		partial                bool
		window                 float64
		causePID, causeChange  sql.NullInt64
		causeName              sql.NullString
		causeSecs              sql.NullFloat64
	)
	err := r.db.QueryRow(`SELECT s.t, s.swap_used, s.swap_total, s.unattributed, s.partial, s.window_s,
		s.cause_pid, n.name, s.cause_change, s.cause_seconds
		FROM samples s LEFT JOIN names n ON n.id = s.cause_name WHERE s.id = ?`, id).Scan(
		&t, &used, &total, &unattr, &partial, &window, &causePID, &causeName, &causeChange, &causeSecs)
	if err != nil {
		return nil, err
	}
	info, err := r.Info()
	if err != nil {
		return nil, err
	}
	p := &peak.Peak{
		Time: time.UnixMilli(t), Used: uint64(used), Total: uint64(total),
		Unattributed: uint64(unattr), Partial: partial, Window: window, Interval: info.Interval,
	}
	if causePID.Valid {
		p.Cause = &sampler.Cause{PID: int(causePID.Int64), Name: causeName.String,
			MemoryChange: causeChange.Int64, Seconds: causeSecs.Float64}
	}

	rows, err := r.db.Query(`SELECT p.kind, p.pid, n.name, u.name, p.swap, p.ram, p.swap_change, p.ram_change
		FROM procs p JOIN names n ON n.id = p.name JOIN names u ON u.id = p.user
		WHERE p.sample_id = ? ORDER BY p.kind, p.rank`, id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var kind int
		var row sampler.Row
		var swap, ram int64
		if err := rows.Scan(&kind, &row.PID, &row.Name, &row.User, &swap, &ram, &row.SwapChange, &row.RAMChange); err != nil {
			return nil, err
		}
		row.Swap, row.RAM, row.Processes = uint64(swap), uint64(ram), 1
		if kind == KindHolder {
			p.Holders = append(p.Holders, row)
		} else {
			p.Growers = append(p.Growers, row)
		}
	}
	return p, rows.Err()
}

func sortRows(rows []sampler.Row, less func(a, b sampler.Row) bool) {
	sort.SliceStable(rows, func(i, j int) bool { return less(rows[i], rows[j]) })
}
