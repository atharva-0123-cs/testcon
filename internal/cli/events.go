package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/atharva/pika/internal/event"
	"github.com/atharva/pika/internal/spec"
	"github.com/atharva/pika/internal/state"
)

func cmdEvents(args []string) int {
	fs := newFlagSet("events")
	sinceText := fs.String("since", "", "show events after this duration or timestamp")
	untilText := fs.String("until", "", "show events before this duration or timestamp")
	follow := fs.Bool("f", false, "follow events")
	fs.BoolVar(follow, "follow", false, "follow events")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 0 {
		fs.Usage()
		return 2
	}
	root := state.DefaultRoot()
	reconcileContainers(root)
	since, err := parseEventTime(*sinceText)
	if err != nil {
		fmt.Fprintf(os.Stderr, "pika: %v\n", err)
		return 1
	}
	until, err := parseEventTime(*untilText)
	if err != nil {
		fmt.Fprintf(os.Stderr, "pika: %v\n", err)
		return 1
	}
	printed := 0
	for {
		if *follow {
			reconcileContainers(root)
		}
		list, err := event.Read(root, since, until)
		if err != nil {
			fmt.Fprintf(os.Stderr, "pika: %v\n", err)
			return 1
		}
		if printed > len(list) {
			printed = 0
		}
		for _, ev := range list[printed:] {
			data, _ := json.Marshal(ev)
			fmt.Println(string(data))
		}
		printed = len(list)
		if !*follow || (!until.IsZero() && time.Now().After(until)) {
			return 0
		}
		time.Sleep(500 * time.Millisecond)
	}
}

func parseEventTime(value string) (time.Time, error) {
	if value == "" {
		return time.Time{}, nil
	}
	if d, err := time.ParseDuration(value); err == nil {
		return time.Now().Add(-d), nil
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02 15:04:05"} {
		if t, err := time.Parse(layout, value); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("invalid time %q", value)
}

func recordEvent(root, action string, st *state.State, exitCode *int) {
	if st == nil {
		return
	}
	image := ""
	if c, err := spec.Load(state.Dir(root, st.ID)); err == nil {
		image = c.Image
	}
	_ = event.Append(root, event.Event{
		Action:   action,
		ID:       st.ID,
		Name:     st.Name,
		Image:    image,
		ExitCode: exitCode,
	})
}

func reconcileContainers(root string) []state.State {
	stopped := state.ReconcileTransitions(root)
	for i := range stopped {
		code := stopped[i].ExitCode
		recordEvent(root, "die", &stopped[i], &code)
	}
	return stopped
}
