package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/xphox2/orca-mission-control/internal/config"
	"github.com/xphox2/orca-mission-control/internal/eventlog"
	"github.com/xphox2/orca-mission-control/internal/model"
)

// runPresence posts the lead session's live state (working, waiting, blocked,
// idle, reviewing) for Claude Code / Antigravity hooks or manual updates.
// By default it stays quiet and returns nil on transient errors so hooks never
// interrupt an active session; pass --verbose to surface errors.
func runPresence(args []string, stderr io.Writer) error {
	fs := flag.NewFlagSet("presence", flag.ContinueOnError)
	fs.SetOutput(stderr)
	agentID := fs.String("agent", "", "agent id (default: MC_AGENT or config defaultLeadAgent)")
	role := fs.String("role", "", "role id (default: MC_ROLE or config defaultLeadRole)")
	modelName := fs.String("model", "", "model name (default: MC_MODEL or config defaultLeadModel)")
	repo := fs.String("repo", "", "project checkout (default: MC_REPO or nearest project root)")
	eventsPath := fs.String("events", "", "event log path")
	verbose := fs.Bool("verbose", false, "return errors instead of exiting quietly (for debugging hooks)")
	if err := fs.Parse(args); err != nil {
		return err
	}

	pos := fs.Args()
	state := "working"
	if len(pos) >= 1 && strings.TrimSpace(pos[0]) != "" {
		state = strings.TrimSpace(pos[0])
	}
	title := ""
	if len(pos) >= 2 {
		title = pos[1]
	}
	item := ""
	if len(pos) >= 3 {
		item = pos[2]
	}

	switch state {
	case model.StateWorking, model.StateWaiting, model.StateBlocked, model.StateIdle, model.StateReviewing:
	default:
		if *verbose {
			return fmt.Errorf("invalid presence state %q", state)
		}
		return nil
	}

	fail := func(err error) error {
		if *verbose {
			return err
		}
		return nil
	}

	repoDir, err := resolveRepo(*repo)
	if err != nil {
		return fail(err)
	}
	projCfg, _, err := config.Load(repoDir)
	if err != nil {
		return fail(err)
	}

	id := firstNonEmpty(*agentID, os.Getenv("MC_AGENT"), projCfg.DefaultLeadAgent, "lead")
	r := firstNonEmpty(*role, os.Getenv("MC_ROLE"), projCfg.DefaultLeadRole, "executive")
	m := firstNonEmpty(*modelName, os.Getenv("MC_MODEL"), projCfg.DefaultLeadModel, "claude")

	evPath := *eventsPath
	if evPath == "" && strings.TrimSpace(projCfg.EventsFile) != "" {
		evPath = config.ResolvePath(repoDir, projCfg.EventsFile)
	}
	if evPath == "" {
		evPath = filepath.Join(repoDir, "mission-control", "data", "events.jsonl")
	}

	ev := model.Event{
		Type:  model.EvAgentState,
		State: state,
		Agent: &model.AgentRef{
			ID:    id,
			Role:  r,
			Model: m,
			Item:  item,
			Title: title,
		},
	}
	if _, err := eventlog.Append(evPath, ev); err != nil {
		return fail(err)
	}
	return nil
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}
