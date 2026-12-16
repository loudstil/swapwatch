package main

import (
	"fmt"
	"io"
	"strings"

	"github.com/loudstil/swapwatch/internal/sampler"
	"github.com/loudstil/swapwatch/internal/units"
)

// maxRows limits the text report; JSON always has every row.
const maxRows = 20

// writeText renders the report in memory and writes it with one checked
// write, so a closed pipe or full disk is reported.
func writeText(out io.Writer, r sampler.Report) error {
	var b strings.Builder
	renderText(&b, r)
	_, err := io.WriteString(out, b.String())
	return err
}

func renderText(w *strings.Builder, r sampler.Report) {
	p := func(format string, a ...any) { fmt.Fprintf(w, format+"\n", a...) }

	p("swapwatch %s   host %s   %s   sampled over %s", r.Version, r.Host,
		r.Time.Format("2006-01-02 15:04:05"), units.Seconds(r.IntervalSeconds))
	p("")

	if r.Status == sampler.StatusNone {
		p("NONE: no swap is configured")
		p("RAM %s of %s used   pressure %s", units.Size(r.MemTotal-r.MemAvailable), units.Size(r.MemTotal), pressure(r))
		return
	}

	if r.StatusReason != "" {
		p("%s: %s", r.Status, r.StatusReason)
	} else {
		p("%s", r.Status)
	}
	p("Swap %s of %s (%.0f%%)   in %s/s   out %s/s   pressure %s",
		units.Size(r.SwapUsed), units.Size(r.SwapTotal), r.SwapUsedPercent,
		units.Size(uint64(r.SwapInRate)), units.Size(uint64(r.SwapOutRate)), pressure(r))
	p("RAM %s of %s used", units.Size(r.MemTotal-r.MemAvailable), units.Size(r.MemTotal))
	for _, d := range r.Devices {
		kind := d.Type
		if d.Zram {
			kind = "zram"
		}
		p("Device %s (%s) %s of %s, priority %d", d.Name, kind, units.Size(d.Used), units.Size(d.Size), d.Priority)
	}
	if c := r.LikelyCause; c != nil {
		p("Likely cause: %s (%d), memory %s in %s", c.Name, c.PID, units.Change(c.MemoryChange), units.Seconds(c.Seconds))
	}
	p("")

	writeRows(w, r)
	writeNotes(w, r.Notes)
}

func writeRows(w *strings.Builder, r sampler.Report) {
	const nameW = 28
	head := map[string]string{
		sampler.GroupProcess: "PROCESS",
		sampler.GroupService: "SERVICE",
		sampler.GroupUser:    "USER",
	}[r.Group]
	switch r.Group {
	case sampler.GroupProcess:
		fmt.Fprintf(w, "%-*s %7s  %-10s %9s %9s %9s\n", nameW, head, "PID", "USER", "SWAP", "CHANGE", "RAM")
	case sampler.GroupService:
		fmt.Fprintf(w, "%-*s %7s  %-10s %9s %9s %9s %11s %9s\n", nameW, head, "PROCS", "USER", "SWAP", "CHANGE", "RAM", "KERNEL SWAP", "PEAK")
	default:
		fmt.Fprintf(w, "%-*s %7s %9s %9s %9s\n", nameW, head, "PROCS", "SWAP", "CHANGE", "RAM")
	}

	for i, row := range r.Rows {
		if i == maxRows {
			fmt.Fprintf(w, "... %d more (use --json for all)\n", len(r.Rows)-maxRows)
			break
		}
		count := fmt.Sprint(row.Processes)
		if r.Group == sampler.GroupProcess {
			count = fmt.Sprint(row.PID)
		}
		user := row.User
		if user == "" {
			user = "-" // the group spans several users
		}
		line := fmt.Sprintf("%-*s %7s  %-10s %9s %9s %9s", nameW, trunc(row.Name, nameW), count, trunc(user, 10),
			units.Size(row.Swap), units.Change(row.SwapChange), units.Size(row.RAM))
		if r.Group == sampler.GroupUser {
			line = fmt.Sprintf("%-*s %7s %9s %9s %9s", nameW, trunc(row.Name, nameW), count,
				units.Size(row.Swap), units.Change(row.SwapChange), units.Size(row.RAM))
		}
		if r.Group == sampler.GroupService {
			ks, pk := "-", "-"
			if row.KernelSwap != nil {
				ks = units.Size(*row.KernelSwap)
			}
			if row.KernelSwapPeak != nil {
				pk = units.Size(*row.KernelSwapPeak)
			}
			line += fmt.Sprintf(" %11s %9s", ks, pk)
		}
		fmt.Fprintln(w, strings.TrimRight(line, " "))
	}
	if len(r.Rows) == 0 {
		fmt.Fprintln(w, "(no process holds swap)")
	}
	label, pad := "Shared / unattributed", 7+2+10+1
	if r.PartialView {
		// Hidden processes' swap lands here too, so do not call it shared.
		label = "Hidden, shared, unattributed"
	}
	if r.Group == sampler.GroupUser {
		pad = 7
	}
	fmt.Fprintf(w, "%-*s %*s%9s\n", nameW, label, pad, "", units.Size(r.UnattributedSwap))
}

func writeNotes(w *strings.Builder, notes []string) {
	if len(notes) == 0 {
		return
	}
	fmt.Fprintln(w)
	for _, n := range notes {
		fmt.Fprintf(w, "Note: %s\n", n)
	}
}

func pressure(r sampler.Report) string {
	if r.PressurePercent == nil {
		return "n/a"
	}
	return fmt.Sprintf("%.1f%%", *r.PressurePercent)
}

func trunc(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "~"
	}
	return s
}
