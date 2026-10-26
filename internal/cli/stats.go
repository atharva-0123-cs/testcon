package cli

import (
	"fmt"
	"os"
	"text/tabwriter"
	"time"

	"github.com/atharva/pika/internal/cgroupfs"
	"github.com/atharva/pika/internal/state"
)

type statSample struct {
	usage uint64
	at    time.Time
}

type statRow struct {
	st    *state.State
	stats cgroupfs.Stats
	since statSample
	at    statSample
}

func cmdStats(args []string) int {
	fs := newFlagSet("stats")
	noStream := fs.Bool("no-stream", false, "print one sample and exit")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	root := state.DefaultRoot()
	reconcileContainers(root)
	var ids []string
	if fs.NArg() > 0 {
		for _, arg := range fs.Args() {
			st, err := state.Find(root, arg)
			if err != nil {
				fmt.Fprintf(os.Stderr, "pika: %v\n", err)
				return 1
			}
			ids = append(ids, st.ID)
		}
	} else {
		list, err := state.List(root)
		if err != nil {
			fmt.Fprintf(os.Stderr, "pika: %v\n", err)
			return 1
		}
		for _, st := range list {
			if st.Status == state.StatusRunning {
				ids = append(ids, st.ID)
			}
		}
	}
	if len(ids) == 0 {
		fmt.Fprintln(os.Stderr, "pika: no running containers")
		return 1
	}
	prev := collectStats(root, ids)
	if *noStream {
		time.Sleep(200 * time.Millisecond)
		cur := collectStats(root, ids)
		printStats(cur, prev)
		return 0
	}
	for {
		cur := collectStats(root, ids)
		printStats(cur, prev)
		prev = cur
		time.Sleep(2 * time.Second)
	}
}

func collectStats(root string, ids []string) []statRow {
	rows := make([]statRow, 0, len(ids))
	for _, id := range ids {
		st, err := state.Load(root, id)
		if err != nil {
			continue
		}
		row := statRow{st: st}
		if st.Status == state.StatusRunning {
			stats, err := cgroupfs.ReadStats(st.InitPid)
			if err == nil {
				row.stats = stats
				row.at = statSample{usage: stats.CPUUsageUsec, at: time.Now()}
				row.since = row.at
			}
		}
		rows = append(rows, row)
	}
	return rows
}

func printStats(rows, prev []statRow) {
	previous := map[string]statSample{}
	for _, row := range prev {
		previous[row.st.ID] = row.at
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "CONTAINER ID\tNAME\tCPU %\tMEM USAGE\tMEM LIMIT\tMEM %\tPIDS")
	for _, row := range rows {
		pct := 0.0
		if p, ok := previous[row.st.ID]; ok && row.at.at.After(p.at) && row.at.usage >= p.usage {
			delta := float64(row.at.usage - p.usage)
			pct = delta / row.at.at.Sub(p.at).Seconds() / 1e6 * 100
		}
		memPct := "-"
		limit := "N/A"
		if row.stats.MemoryMax > 0 {
			limit = humanBytes(row.stats.MemoryMax)
			memPct = fmt.Sprintf("%.2f%%", float64(row.stats.MemoryCurrent)/float64(row.stats.MemoryMax)*100)
		}
		fmt.Fprintf(w, "%s\t%s\t%.2f%%\t%s\t%s\t%s\t%d\n",
			shortID(row.st.ID), row.st.Name, pct, humanBytes(row.stats.MemoryCurrent),
			limit, memPct, row.stats.PidsCurrent)
	}
	w.Flush()
}

func humanBytes(n uint64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%dB", n)
	}
	div, exp := uint64(unit), 0
	for v := n / unit; v >= unit; v /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f%ciB", float64(n)/float64(div), "KMGTPE"[exp])
}
