package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/xphox2/orca-mission-control/internal/config"
	"github.com/xphox2/orca-mission-control/internal/eventlog"
	"github.com/xphox2/orca-mission-control/internal/model"
)

var dispatchIDRe = regexp.MustCompile(`dispatchId=([A-Za-z0-9_-]+)`)

// runDispatch starts an Orca worker and records its agent.start event in the
// project's Mission Control event log in one portable command, replacing the
// need to copy per-repo dispatch.sh scripts across Unreal projects.
func runDispatch(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("dispatch", flag.ContinueOnError)
	fs.SetOutput(stderr)
	role := fs.String("role", "", "role id from roles.json (required)")
	modelName := fs.String("model", "", "model id for the worker (required)")
	title := fs.String("title", "", "short task title (required)")
	item := fs.String("item", "", "optional tracker item id")
	spec := fs.String("spec", "", "inline spec text (mutually exclusive with --spec-file)")
	specFile := fs.String("spec-file", "", "path to spec file (mutually exclusive with --spec)")
	agent := fs.String("agent", "opencode", "Orca worker agent harness (e.g. opencode, antigravity)")
	worktree := fs.String("worktree", "", "Orca worktree selector (default: MC_ORCA_WORKTREE or path:<repo>)")
	runID := fs.String("run", "", "Orca run id (default: MC_ORCA_RUN or config orcaRun)")
	repo := fs.String("repo", "", "project checkout (default: MC_REPO or nearest project root)")
	rolesPath := fs.String("roles", "", "roles.json path")
	eventsPath := fs.String("events", "", "event log path (default: MC_EVENTS_FILE or <repo>/mission-control/data/events.jsonl)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	extra := fs.Args()

	if *role == "" {
		return errors.New("--role is required")
	}
	if *modelName == "" {
		return errors.New("--model is required")
	}
	if *title == "" {
		return errors.New("--title is required")
	}
	if *spec != "" && *specFile != "" {
		return errors.New("give --spec or --spec-file, not both")
	}
	if *spec == "" && *specFile == "" {
		return errors.New("--spec or --spec-file is required")
	}

	repoDir, err := resolveRepo(*repo)
	if err != nil {
		return err
	}
	projCfg, _, err := config.Load(repoDir)
	if err != nil {
		return err
	}
	depts, rolesSrc, err := config.LoadRoles(repoDir, projCfg, *rolesPath, *rolesPath != "")
	if err != nil {
		return err
	}
	if !roleExists(depts, *role) {
		return fmt.Errorf("unknown role %q (checked %s)", *role, rolesSrc)
	}

	wt := *worktree
	if wt == "" {
		wt = strings.TrimSpace(os.Getenv("MC_ORCA_WORKTREE"))
	}
	if wt == "" {
		wt = "path:" + repoDir
	}

	run := *runID
	if run == "" {
		run = strings.TrimSpace(os.Getenv("MC_ORCA_RUN"))
	}
	if run == "" {
		run = projCfg.OrcaRun
	}

	orcaBin := strings.TrimSpace(os.Getenv("ORCA_CLI_COMMAND"))
	if orcaBin == "" {
		orcaBin = "orca"
	}

	cmdArgs := []string{
		"orchestration", "worker-start",
		"--environment", "local",
		"--worktree", wt,
		"--agent", *agent,
		"--model", *modelName,
		"--task-title", *title,
	}
	if run != "" {
		cmdArgs = append(cmdArgs, "--run", run)
	}
	if *specFile != "" {
		cmdArgs = append(cmdArgs, "--spec-file", *specFile)
	} else {
		cmdArgs = append(cmdArgs, "--spec", *spec)
	}
	cmdArgs = append(cmdArgs, extra...)

	cmd := exec.Command(orcaBin, cmdArgs...)
	out, runErr := cmd.CombinedOutput()
	if len(out) > 0 {
		_, _ = stdout.Write(out)
		if out[len(out)-1] != '\n' {
			_, _ = io.WriteString(stdout, "\n")
		}
	}
	if runErr != nil {
		return fmt.Errorf("worker-start failed: %w", runErr)
	}

	m := dispatchIDRe.FindSubmatch(out)
	if len(m) < 2 {
		return errors.New("worker started, but its dispatchId could not be read from the receipt; post agent.start with `mc event`")
	}
	dispatchID := string(m[1])

	evPath := *eventsPath
	if evPath == "" {
		evPath = strings.TrimSpace(os.Getenv("MC_EVENTS_FILE"))
	}
	if evPath == "" && strings.TrimSpace(projCfg.EventsFile) != "" {
		evPath = config.ResolvePath(repoDir, projCfg.EventsFile)
	}
	if evPath == "" {
		evPath = filepath.Join(repoDir, "mission-control", "data", "events.jsonl")
	}

	ev := model.Event{
		Type: model.EvAgentStart,
		Text: fmt.Sprintf("%s: started on %s", *title, *modelName),
		Agent: &model.AgentRef{
			ID:    dispatchID,
			Role:  *role,
			Model: *modelName,
			Item:  *item,
			Title: *title,
		},
	}
	if _, err := eventlog.Append(evPath, ev); err != nil {
		return fmt.Errorf("worker started as %s, but agent.start could not be written: %w", dispatchID, err)
	}
	fmt.Fprintf(stdout, "dispatch: %s is on the dashboard as %s\n", dispatchID, *role)
	return nil
}

func roleExists(depts []model.Department, roleID string) bool {
	for _, d := range depts {
		for _, r := range d.Roles {
			if r.ID == roleID {
				return true
			}
		}
	}
	return false
}
