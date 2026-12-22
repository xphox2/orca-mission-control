// Command mc is Mission Control: `mc serve` runs the dashboard server and
// `mc event` appends one event to the event log.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/xphox2/orca-mission-control/defaults"
	"github.com/xphox2/orca-mission-control/internal/api"
	"github.com/xphox2/orca-mission-control/internal/collect"
	"github.com/xphox2/orca-mission-control/internal/config"
	"github.com/xphox2/orca-mission-control/internal/editorlock"
	"github.com/xphox2/orca-mission-control/internal/eventlog"
	"github.com/xphox2/orca-mission-control/internal/hub"
	"github.com/xphox2/orca-mission-control/internal/model"
	"github.com/xphox2/orca-mission-control/internal/store"
	"github.com/xphox2/orca-mission-control/web"
)

const Version = "0.3.3"

// command is one word of the command line. The tables of them (commands,
// lockCommands, skillsCommands) are what the program has; the tests read them.
type command struct {
	names []string // the first one is its name, the others are aliases
	run   func(args []string, stdout, stderr io.Writer) error
	subs  []command
}

var commands = []command{
	{names: []string{"serve"}, run: func(args []string, _, _ io.Writer) error { return runServe(args) }},
	{names: []string{"event"}, run: func(args []string, _, _ io.Writer) error { return runEvent(args) }},
	{names: []string{"lock"}, run: runLock, subs: lockCommands},
	{names: []string{"init"}, run: func(args []string, stdout, _ io.Writer) error { return runInit(args, stdout) }},
	{names: []string{"dispatch"}, run: runDispatch},
	{names: []string{"presence"}, run: func(args []string, _, stderr io.Writer) error { return runPresence(args, stderr) }},
	{names: []string{"themes"}, run: runThemes},
	{names: []string{"skills"}, run: runSkills, subs: skillsCommands},
	{names: []string{"version", "--version", "-v"}, run: runVersion},
}

// findCommand returns the command called name, or nil.
func findCommand(table []command, name string) *command {
	for i := range table {
		if slices.Contains(table[i].names, name) {
			return &table[i]
		}
	}
	return nil
}

func isHelp(arg string) bool { return arg == "--help" || arg == "-help" || arg == "-h" }

func main() {
	os.Exit(runMain(os.Args[1:], os.Stdout, os.Stderr))
}

// runMain runs one command line and returns the exit code.
func runMain(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || isHelp(args[0]) {
		usage(stderr)
		return lockExitUsage
	}
	cmd := findCommand(commands, args[0])
	if cmd == nil {
		fmt.Fprintf(stderr, "mc: unknown command %q\n", args[0])
		return 1
	}
	err := cmd.run(args[1:], stdout, stderr)
	var exit exitError
	switch {
	case err == nil:
		return 0
	case errors.As(err, &exit):
		return int(exit) // the command has said why
	case !errors.Is(err, flag.ErrHelp):
		fmt.Fprintln(stderr, "mc:", err)
	}
	return exitCode(err)
}

// exitError is the exit code of a command that has already printed its error.
type exitError int

func (e exitError) Error() string { return fmt.Sprintf("exit code %d", int(e)) }

// parseNoFlags is for a command without flags: it answers --help with line and
// refuses any other flag.
func parseNoFlags(name, line string, args []string, stderr io.Writer) error {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprintln(stderr, "Usage:\n  "+line) }
	return fs.Parse(args)
}

func runVersion(args []string, stdout, stderr io.Writer) error {
	if err := parseNoFlags("version", "mc version", args, stderr); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "mc %s (Orca Mission Control)\n", Version)
	return nil
}

// exitCode is 2 for a command line that is wrong and for --help, as in
// `mc lock`, else 1.
func exitCode(err error) int {
	var usageErr usageError
	if errors.As(err, &usageErr) || errors.Is(err, flag.ErrHelp) {
		return lockExitUsage
	}
	return 1
}

func usage(w io.Writer) {
	fmt.Fprintln(w, `mc — Orca Mission Control (portable studio dashboard for Orca multi-agent projects)

Usage:
  mc init     [--theme T] [--dir DIR] [--name NAME] [--editor-host HOST] [--with-tracker] [--with-skill=true] [--force]
  mc serve    [--addr ADDR] [--repo DIR] [--theme T] [--name NAME] [--editor-host HOST] [--events FILE] [--roles FILE] [--orca-run ID] [--no-compute]
  mc dispatch --role R --model M --title S (--spec S | --spec-file F) [--item I] [--agent A] [--worktree W] [--run ID] [--repo DIR] [-- extra...]
  mc presence [--agent ID] [--role R] [--model M] [--repo DIR] <working|waiting|blocked|idle|reviewing> [title] [item]
  mc event    --type T [--agent ID] [--role R] [--model M] [--item I] [--title S]
              [--state S] [--level L] [--text S] [--ref S] [--tokens N] [--events FILE] [--repo DIR]
  mc lock     acquire|beat|release|status --name editor|commandlet --holder ID [--item I] [--text S] [--ttl D] [--no-renew] [--token S] [--json] [--repo DIR] [--events FILE]
  mc themes   list built-in studio themes (unreal-game, reverse-engineering, app-dev, devops-infra)
  mc skills   list | install [--dir DIR | --global] [--theme T | --name S | --all] [--force]
  mc version

Project resolution: --repo flag, else MC_REPO, else nearest parent holding
mission-control/config.json, .mission-control.json, mission-control/roles.json,
tracking/tracker.json, a *.uproject file, or .git.`)
}

// ---- mc serve ---------------------------------------------------------------

// publishEvery is the coarsest publish rate: snapshots are coalesced to at
// most one hub.Publish every 250 ms.
const publishEvery = 250 * time.Millisecond

// heartbeat is how long a publish may be delayed when nothing changed, so
// ages and staleness stay current.
const heartbeat = 5 * time.Second

// minCollectTimeout is the smallest time a collector may take before its run
// is cancelled.
const minCollectTimeout = 10 * time.Second

func runServe(args []string) error {
	flags := flag.NewFlagSet("serve", flag.ContinueOnError)
	addr := flags.String("addr", "", "listen address (default: config addr or 127.0.0.1:7777)")
	repo := flags.String("repo", "", "project checkout (default: MC_REPO, else search upward for project root)")
	themeFlag := flags.String("theme", "", "studio theme override (unreal-game, reverse-engineering, app-dev, devops-infra)")
	nameFlag := flags.String("name", "", "project display name (default: config name, *.uproject stem, or folder name)")
	editorHostFlag := flags.String("editor-host", "", "exclusive workstation label (default: config editorHost or theme default)")
	eventsPath := flags.String("events", "", "event log path (default: <repo>/mission-control/data/events.jsonl)")
	rolesPath := flags.String("roles", "", "roles.json path (default: <repo>/mission-control/roles.json or embedded theme roster)")
	orcaRun := flags.String("orca-run", "", "Orca run to list (default: config orcaRun or all runs)")
	noCompute := flags.Bool("no-compute", false, "do not run the compute status command")
	if err := flags.Parse(args); err != nil {
		return err
	}

	repoDir, err := resolveRepo(*repo)
	if err != nil {
		return err
	}
	projCfg, cfgPath, err := config.Load(repoDir)
	if err != nil {
		return err
	}
	if *themeFlag != "" {
		spec, ok := defaults.Theme(*themeFlag)
		if !ok {
			return fmt.Errorf("unknown theme %q (run `mc themes`)", *themeFlag)
		}
		projCfg.Theme = spec.ID
	}
	if *nameFlag != "" {
		projCfg.Name = *nameFlag
	}
	if *editorHostFlag != "" {
		projCfg.EditorHost = *editorHostFlag
	}
	listenAddr := *addr
	if listenAddr == "" {
		listenAddr = projCfg.Addr
	}
	if listenAddr == "" {
		listenAddr = "127.0.0.1:7777"
	}
	runID := *orcaRun
	if runID == "" {
		runID = projCfg.OrcaRun
	}
	evPath := *eventsPath
	if evPath == "" && strings.TrimSpace(projCfg.EventsFile) != "" {
		evPath = config.ResolvePath(repoDir, projCfg.EventsFile)
	}
	if evPath == "" {
		evPath = filepath.Join(repoDir, "mission-control", "data", "events.jsonl")
	}

	departments, rolesSrc, err := config.LoadRoles(repoDir, projCfg, *rolesPath, rolesGiven(flags))
	if err != nil {
		return err
	}
	if *noCompute {
		off := false
		projCfg.Compute.Enabled = &off
	}
	st := store.New(departments)
	st.SetProject(projCfg.ToProjectInfo())
	h := hub.New()
	b := &broker{st: st, h: h, wake: make(chan struct{}, 1)}

	base, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithCancel(base)
	defer cancel()

	if !loopbackAddr(listenAddr) {
		log.Printf("mc serve: WARNING: listening on %s, which is not a loopback address: the plan, the tracker and the event feed are reachable from the network", listenAddr)
	}

	// The dashboard does not show the locks an older mc took here.
	if dir, err := editorlock.DefaultDir(); err == nil {
		folder, locks := editorlock.Old(repoDir, dir)
		if msg := oldLocksWarning(folder, locks, dir, time.Now()); msg != "" {
			log.Println("mc serve:", msg)
		}
	}

	cfg := collect.Config{
		RepoDir:         repoDir,
		EventsLog:       evPath,
		OrcaRun:         runID,
		ComputeCommand:  projCfg.Compute.Command,
		TrackerOptional: true,
		Run:             collect.ExecRunner,
		RunDir:          collect.ExecRunnerInDir,
	}
	collectors := []collect.Collector{
		collect.NewOrca(cfg),
		collect.NewEvents(cfg),
		collect.NewTracker(cfg),
		collect.NewGit(cfg),
		collect.NewLocks(cfg),
	}
	if projCfg.ComputeStatus() == model.ComputeStatusOn {
		compute := collect.NewCompute(cfg)
		collectors = append(collectors, compute)
		// The name comes from a file of the project, which somebody else may
		// have written: say what is about to run.
		log.Printf("mc serve: running the compute status command %q every %s, as %s says (--no-compute to leave it out)",
			strings.TrimSpace(projCfg.Compute.Command), compute.Interval(), cfgPath)
	}
	go b.run(ctx)
	for _, c := range collectors {
		go runCollector(ctx, c, st, b)
	}

	srv := &http.Server{
		Addr:              listenAddr,
		Handler:           api.New(b.snapshot, h, h.Clients, web.Files),
		ReadHeaderTimeout: 10 * time.Second,
		// Every request gets a context derived from ctx, so cancelling ctx
		// ends the request contexts too. Without this an open SSE stream
		// would keep the server alive until the shutdown timeout ran out.
		BaseContext: func(net.Listener) context.Context { return ctx },
	}
	errc := make(chan error, 1)
	go func() {
		cfgNote := "defaults"
		if cfgPath != "" {
			cfgNote = cfgPath
		}
		log.Printf("mc serve: listening on http://%s (project %q, repo %s, config %s, roles %s, events %s)",
			listenAddr, projCfg.Name, repoDir, cfgNote, rolesSrc, evPath)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errc <- err
			return
		}
		errc <- nil
	}()

	select {
	case <-ctx.Done():
		log.Println("mc serve: shutting down")
	case err := <-errc:
		return err
	}
	cancel() // stop the collectors and the broker, and end the open streams
	shutCtx, shutCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer shutCancel()
	if err := srv.Shutdown(shutCtx); err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			// A client that will not let go is not a crash: the server
			// closes the connection and stops with success.
			log.Println("mc serve: shutdown timed out; closing the remaining connections")
			_ = srv.Close()
			return nil
		}
		return err
	}
	return nil
}

// resolveRepo finds the checkout a command works on: the --repo flag, else
// the MC_REPO environment variable, else the nearest project above the working
// directory (config.FindRepoFrom).
//
// MC_REPO matters for workers in a worktree: the search upward finds the
// worktree's own copy of the tracker, but the dashboard watches the checkout
// the server was started with. One environment variable points both at the
// same place.
func resolveRepo(flagValue string) (string, error) {
	return config.ResolveRepo(flagValue)
}

// defaultEventsPath is the event log of a checkout when --events is not given.
func defaultEventsPath(repoDir string) string {
	return filepath.Join(repoDir, "mission-control", "data", "events.jsonl")
}

// noTrailingArgs refuses arguments that are not flags. The flag package stops
// at the first one and drops every flag after it, so a stray word before
// --repo or --events would make the command write to another checkout.
func noTrailingArgs(fs *flag.FlagSet) error {
	if fs.NArg() == 0 {
		return nil
	}
	return fmt.Errorf("unexpected argument %q: quote a value that holds spaces, and write a boolean flag without a value", fs.Arg(0))
}

// loopbackAddr reports whether addr listens on the loopback interface only.
func loopbackAddr(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		host = addr
	}
	switch host {
	case "localhost", "127.0.0.1", "::1":
		return true
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsLoopback()
	}
	return false
}

// findRepo walks up from the working directory to the nearest project root.
func findRepo() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	return config.FindRepoFrom(dir)
}

// loadRoles reads roles.json into departments with empty agentIds.
//
// A roles.json that was asked for explicitly must be there and must be
// readable: the caller named it. The default path — <repo>/mission-control/
// roles.json — is allowed to be missing: a --repo that points somewhere
// without one (a checkout of something else, a test directory) then gives the
// dashboard an empty roster instead of a server that refuses to start. One
// line says so.
func loadRoles(path string, required bool) ([]model.Department, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if !required && errors.Is(err, fs.ErrNotExist) {
			log.Printf("mc serve: no roles.json at %s: starting with an empty roster", path)
			return nil, nil
		}
		return nil, err
	}
	var f struct {
		Departments []model.Department `json:"departments"`
	}
	if err := json.Unmarshal(data, &f); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return f.Departments, nil
}

// rolesGiven reports whether the --roles flag was set on the command line.
func rolesGiven(fs *flag.FlagSet) bool {
	given := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "roles" {
			given = true
		}
	})
	return given
}

// broker coalesces store changes into hub publishes: at most one publish
// every publishEvery, whatever the number of collector changes in between.
type broker struct {
	st   *store.Store
	h    *hub.Hub
	wake chan struct{} // buffered, capacity 1

	mu   sync.Mutex
	last time.Time // last publish time; zero until the first
}

// snapshot is the func the API serves on GET /api/state.
func (b *broker) snapshot() model.Snapshot { return b.st.Snapshot(time.Now().UTC()) }

// lastPub reports when the hub last published; zero before the first publish.
func (b *broker) lastPub() time.Time {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.last
}

// request wakes the publisher. Requests that arrive while a publish is being
// prepared coalesce into that one publish.
func (b *broker) request() {
	select {
	case b.wake <- struct{}{}:
	default:
	}
}

func (b *broker) run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-b.wake:
		}
		if d := publishEvery - time.Since(b.lastPub()); d > 0 {
			t := time.NewTimer(d)
			select {
			case <-t.C:
			case <-ctx.Done():
				t.Stop()
				return
			}
		}
	drain:
		for {
			select {
			case <-b.wake:
			default:
				break drain
			}
		}
		b.h.Publish(b.snapshot())
		b.mu.Lock()
		b.last = time.Now().UTC()
		b.mu.Unlock()
	}
}

// runCollector calls one collector every interval until ctx ends. A collector
// that fails or panics is logged and retried at its next interval; it never
// stops the server.
func runCollector(ctx context.Context, c collect.Collector, st *store.Store, b *broker) {
	interval := c.Interval()
	if interval <= 0 {
		interval = 10 * time.Second
	}
	timeout := interval
	if timeout < minCollectTimeout {
		timeout = minCollectTimeout
	}
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}
		cctx, cancel := context.WithTimeout(ctx, timeout)
		patch, err := safeCollect(cctx, c)
		cancel()
		if patch.Source == "" {
			patch.Source = c.Name()
		}
		now := time.Now().UTC()
		changed := st.Apply(patch, err, interval, now)
		if err != nil {
			log.Printf("mc: collector %s: %v", c.Name(), err)
		}
		if changed || now.Sub(b.lastPub()) >= heartbeat {
			b.request()
		}
		t := time.NewTimer(interval)
		select {
		case <-t.C:
		case <-ctx.Done():
			t.Stop()
			return
		}
	}
}

// safeCollect calls Collect, turning a panic into an error.
func safeCollect(ctx context.Context, c collect.Collector) (patch model.Patch, err error) {
	defer func() {
		if r := recover(); r != nil {
			patch, err = model.Patch{Source: c.Name()}, fmt.Errorf("panic: %v", r)
		}
	}()
	return c.Collect(ctx)
}

// ---- mc event ---------------------------------------------------------------

func runEvent(args []string) error {
	fs := flag.NewFlagSet("event", flag.ContinueOnError)
	typ := fs.String("type", "", "event type (required)")
	agentID := fs.String("agent", "", "agent id")
	role := fs.String("role", "", "role id")
	modelName := fs.String("model", "", "model name")
	item := fs.String("item", "", "tracker item id")
	title := fs.String("title", "", "task title")
	state := fs.String("state", "", "agent state")
	level := fs.String("level", "", "event level")
	text := fs.String("text", "", "human-readable line")
	ref := fs.String("ref", "", "related event id, PR URL or tracker item")
	tokens := fs.Int("tokens", 0, "estimated tokens")
	repo := fs.String("repo", "", "project checkout (default: MC_REPO, else search upward for project root)")
	eventsPath := fs.String("events", "", "event log path (default: <repo>/mission-control/data/events.jsonl)")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return err
		}
		return usageError{err}
	}
	if err := noTrailingArgs(fs); err != nil {
		return usageError{err}
	}
	if *typ == "" {
		return usageError{errors.New("--type is required")}
	}
	// An agent reference without an id is a no-op: the store keeps agents by
	// id, so a role or a model without one would be dropped on the way in
	// and the caller would believe it had reported.
	if *agentID == "" && (*role != "" || *modelName != "" || *item != "" || *title != "") {
		return usageError{errors.New("--role, --model, --item and --title need --agent: an agent is identified by its id")}
	}
	if *eventsPath == "" {
		repoDir, err := resolveRepo(*repo)
		if err != nil {
			return err
		}
		*eventsPath = defaultEventsPath(repoDir)
	}
	// The resolved path goes to stderr: a worker that writes its event into
	// the wrong log sees where it went. The event itself is on stdout.
	fmt.Fprintf(os.Stderr, "mc event: writing to %s\n", *eventsPath)

	ev := model.Event{Type: *typ, State: *state, Level: *level, Text: *text, Ref: *ref, Tokens: *tokens}
	if *agentID != "" || *role != "" || *modelName != "" || *item != "" || *title != "" {
		ev.Agent = &model.AgentRef{ID: *agentID, Role: *role, Model: *modelName, Item: *item, Title: *title}
	}
	stored, err := eventlog.Append(*eventsPath, ev)
	if err != nil {
		return err
	}
	out, err := json.Marshal(stored)
	if err != nil {
		return err
	}
	fmt.Println(string(out))
	return nil
}
