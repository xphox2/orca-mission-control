// Command mcfake writes scripted demo events to an event log so the dashboard
// can be seen working without live agents.
//
//	mcfake [--events PATH] [--reset] [--seed N]
//
// The events come from fake.Events: the same seed gives the same events.
// --reset empties the event log first, so a demo always starts from a clean
// slate. The log is written through eventlog.Append, the same path `mc event`
// uses, so the data is validated and gets IDs and timestamps.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/xphox2/orca-mission-control/internal/config"
	"github.com/xphox2/orca-mission-control/internal/eventlog"
	"github.com/xphox2/orca-mission-control/internal/fake"
)

func main() {
	eventsPath := flag.String("events", "", "event log to write (default: <repo>/mission-control/data/events.jsonl)")
	reset := flag.Bool("reset", false, "empty the event log before writing")
	seed := flag.Int64("seed", 1, "seed for the fake data; the same seed gives the same events")
	flag.Parse()

	path := *eventsPath
	if path == "" {
		repo, err := config.ResolveRepo("")
		if err != nil {
			fmt.Fprintln(os.Stderr, "mcfake:", err)
			os.Exit(1)
		}
		path = filepath.Join(repo, "mission-control", "data", "events.jsonl")
	}

	if *reset {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			fmt.Fprintln(os.Stderr, "mcfake:", err)
			os.Exit(1)
		}
		if err := os.WriteFile(path, nil, 0o644); err != nil {
			fmt.Fprintln(os.Stderr, "mcfake:", err)
			os.Exit(1)
		}
	}

	now := time.Now().UTC()
	events := fake.Events(now, *seed)
	for i, e := range events {
		if _, err := eventlog.Append(path, e); err != nil {
			fmt.Fprintf(os.Stderr, "mcfake: event %d (%s): %v\n", i, e.Type, err)
			os.Exit(1)
		}
	}
	fmt.Printf("mcfake: wrote %d events to %s (seed %d, reset=%t)\n", len(events), path, *seed, *reset)
}
