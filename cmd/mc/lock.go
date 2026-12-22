// `mc lock` takes, beats, releases and shows the two Mission Control locks:
// the interactive Unreal editor and the headless commandlet runs. The lock
// files written here (internal/editorlock) are the source of truth; the
// events posted alongside them are the feed the dashboard shows.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/xphox2/orca-mission-control/internal/editorlock"
	"github.com/xphox2/orca-mission-control/internal/eventlog"
	"github.com/xphox2/orca-mission-control/internal/model"
)

// The exit codes of `mc lock`.
const (
	lockExitOK      = 0
	lockExitUsage   = 2
	lockExitHeld    = 3 // acquire refused: the lock is held, here or in the old folder
	lockExitNotHeld = 4 // beat or release by somebody who is not the holder
	// 1 is any other error, the code main() uses.
)

// lockDefaultTTL is the time-to-live an acquire gets when --ttl is not
// given: ten minutes for the interactive editor, forty-five for a headless
// run, which may legitimately go quiet while it bakes.
var lockDefaultTTL = map[string]time.Duration{
	model.LockEditor:     10 * time.Minute,
	model.LockCommandlet: 45 * time.Minute,
}

var lockCommands = []command{
	{names: []string{"acquire"}, run: lockAcquire},
	{names: []string{"beat"}, run: lockBeat},
	{names: []string{"release"}, run: lockRelease},
	{names: []string{"status"}, run: lockStatus},
}

// runLock is the `mc lock` entry point: lockMain has its own exit codes and
// prints its own errors.
func runLock(args []string, stdout, stderr io.Writer) error {
	if code := lockMain(args, stdout, stderr); code != lockExitOK {
		return exitError(code)
	}
	return nil
}

// lockMain is the testable core of `mc lock`: it writes what it has to say
// to the streams it is given and returns the process exit code.
func lockMain(args []string, stdout, stderr io.Writer) int {
	err := runLockCommand(args, stdout, stderr)
	if err == nil {
		return lockExitOK
	}
	var held *editorlock.HeldError
	var oldHeld *oldHeldError
	var usageErr usageError
	switch {
	case errors.As(err, &oldHeld):
		fmt.Fprintln(stderr, oldHeld)
		return lockExitHeld
	case errors.As(err, &held):
		fmt.Fprintln(stderr, heldLine(held.State))
		return lockExitHeld
	case errors.Is(err, flag.ErrHelp), errors.Is(err, errPrinted):
		// The flag package, or the command itself, already said it.
		return lockExitUsage
	case errors.As(err, &usageErr):
		fmt.Fprintln(stderr, "mc lock:", err)
		return lockExitUsage
	case errors.Is(err, editorlock.ErrNotHolder):
		fmt.Fprintln(stderr, "mc lock:", err)
		return lockExitNotHeld
	default:
		fmt.Fprintln(stderr, "mc lock:", err)
		return 1
	}
}

// usageError marks an error as a usage error: `mc lock` prints the message
// and exits with the usage code.
type usageError struct{ err error }

func (e usageError) Error() string { return e.err.Error() }
func (e usageError) Unwrap() error { return e.err }

// errPrinted marks an error that was already written to stderr: the process
// still exits with the usage code, and nothing more is printed.
var errPrinted = errors.New("already reported on stderr")

func runLockCommand(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "mc lock: a subcommand is required: acquire, beat, release or status")
		usageLock(stderr)
		return errPrinted
	}
	if isHelp(args[0]) {
		usageLock(stderr)
		return flag.ErrHelp
	}
	cmd := findCommand(lockCommands, args[0])
	if cmd == nil {
		fmt.Fprintf(stderr, "mc lock: unknown subcommand %q\n", args[0])
		usageLock(stderr)
		return errPrinted
	}
	return cmd.run(args[1:], stdout, stderr)
}

func usageLock(w io.Writer) {
	fmt.Fprintln(w, `Usage:
  mc lock acquire --name editor|commandlet --holder ID [--item ID] [--text S] [--ttl D] [--no-renew] [--token S] [--repo DIR] [--events PATH]
  mc lock beat    --name N --holder ID [--token S] [--text S] [--repo DIR]
  mc lock release --name N --holder ID [--token S] [--repo DIR] [--events PATH]
  mc lock status  [--name N] [--json] [--repo DIR]

The locks are in ~/.orca-mission-control/locks, the same for every checkout on the
machine; MC_LOCK_DIR overrides the folder, for tests. Every command works from
any directory. --repo only says which checkout's event log gets the events, and
which checkout to search for locks of an mc before 0.3.1; without a project the
lock changes all the same and no event is written.

acquire is refused while an mc before 0.3.1 holds the lock in that checkout's
old folder, mission-control/data/locks. Without a project that folder is not
known: acquire says so on stderr and goes on.

Exit codes: 0 success; 2 usage error; 3 acquire refused, the lock is held;
4 beat or release by somebody who is not the holder; 1 any other error.`)
}

// parseLockFlags parses one subcommand's flags. When the flag package
// fails it has already written the error and the usage to the set output;
// the caller then exits with the usage code without printing anything more.
func parseLockFlags(fs *flag.FlagSet, args []string) error {
	err := fs.Parse(args)
	if err == nil {
		if err := noTrailingArgs(fs); err != nil {
			return usageError{err}
		}
		return nil
	}
	if errors.Is(err, flag.ErrHelp) {
		return err
	}
	return errPrinted
}

// lockEventLog is where a lock command writes its events, or why it cannot.
type lockEventLog struct {
	path string
	err  error
}

// resolveLockEvents finds the event log exactly as `mc event` does: --events,
// else <repo>/mission-control/data/events.jsonl of the checkout, which is
// --repo, else MC_REPO, else the search upward for a project. The locks
// themselves do not depend on the checkout (editorlock.DefaultDir), so not
// finding one is no reason to refuse the command.
func resolveLockEvents(repoFlag, eventsFlag string) lockEventLog {
	if eventsFlag != "" {
		return lockEventLog{path: eventsFlag}
	}
	repoDir, err := resolveRepo(repoFlag)
	if err != nil {
		return lockEventLog{err: err}
	}
	return lockEventLog{path: defaultEventsPath(repoDir)}
}

// oldLocks are the locks an mc before 0.3.1 left in the checkout the command
// works on. Without a checkout there is no place to look: err says so.
func oldLocks(repoFlag, dir string) (folder string, locks []editorlock.OldLock, err error) {
	repoDir, err := resolveRepo(repoFlag)
	if err != nil {
		return "", nil, err
	}
	folder, locks = editorlock.Old(repoDir, dir)
	return folder, locks, nil
}

// oldHeldError refuses an acquire: an mc before 0.3.1 holds the lock.
type oldHeldError struct{ lock editorlock.OldLock }

func (e *oldHeldError) Error() string {
	st := e.lock.State
	return fmt.Sprintf("%s\nThis lock was taken with an mc before 0.3.1 and is in the old file %s. Release it with that mc "+
		"(mc lock release --name %s --holder %s), or delete the file once you know that %s is gone",
		heldLine(*st), e.lock.Path, e.lock.Name, st.AgentID, st.AgentID)
}

// refuseOldLock returns why the lock called name cannot be taken because of the
// old folder: it is held there, or its file is damaged and nobody can tell. An
// expired one is no reason.
func refuseOldLock(locks []editorlock.OldLock, name string, now time.Time) error {
	for _, l := range locks {
		switch {
		case l.Name != name:
		case l.Err != nil:
			return fmt.Errorf("the lock file of an mc before 0.3.1 cannot be read, so the lock may be held; "+
				"make sure that nobody uses it, then delete the file: %w", l.Err)
		case !l.State.Expired(now):
			return &oldHeldError{l}
		}
	}
	return nil
}

// oldLocksWarning is the one line that says that a checkout still has locks in
// the old folder; empty when it has none.
func oldLocksWarning(folder string, locks []editorlock.OldLock, dir string, now time.Time) string {
	if len(locks) == 0 {
		return ""
	}
	parts := make([]string, 0, len(locks))
	for _, l := range locks {
		switch {
		case l.Err != nil:
			parts = append(parts, l.Name+" (not readable)")
		case l.State.Expired(now):
			parts = append(parts, l.Name+" (expired, was held by "+l.State.AgentID+")")
		default:
			parts = append(parts, l.Name+" (HELD by "+l.State.AgentID+" until "+l.State.Expires().Format(time.RFC3339)+")")
		}
	}
	return fmt.Sprintf("warning: the locks are now in %s, but the old folder %s still has: %s. "+
		"A lock held there cannot be taken with this mc until it is released with the old one or expires. "+
		"Update every copy of mc, then delete the .json files in the old folder",
		dir, folder, strings.Join(parts, ", "))
}

// warnOldLocks prints that line for a lock command.
func warnOldLocks(folder string, locks []editorlock.OldLock, dir string, stderr io.Writer) {
	if msg := oldLocksWarning(folder, locks, dir, time.Now()); msg != "" {
		fmt.Fprintln(stderr, "mc lock:", msg)
	}
}

// ---- mc lock acquire ----------------------------------------------------------

func lockAcquire(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("lock acquire", flag.ContinueOnError)
	fs.SetOutput(stderr)
	name := fs.String("name", "", "lock name: editor or commandlet (required)")
	holder := fs.String("holder", "", "the agent taking the lock (required)")
	item := fs.String("item", "", "tracker item the holder works on")
	text := fs.String("text", "", "what the holder is doing")
	ttl := fs.Duration("ttl", 0, "time-to-live (default: 10m for editor, 45m for commandlet)")
	noRenew := fs.Bool("no-renew", false, "refuse to renew: a held lock is refused with exit 3 even when this same agent id holds it")
	token := fs.String("token", "", "marks this run: beat and release with the same token fail on a lock another run took under the same holder")
	repo := fs.String("repo", "", "project checkout whose event log gets the events")
	eventsPath := fs.String("events", "", "event log path")
	if err := parseLockFlags(fs, args); err != nil {
		return err
	}
	if *name == "" {
		return usageError{errors.New("--name is required: editor or commandlet")}
	}
	if !editorlock.ValidName(*name) {
		return usageError{fmt.Errorf("--name must be editor or commandlet, not %q", *name)}
	}
	if *holder == "" {
		return usageError{errors.New("--holder is required")}
	}
	// Only a --ttl that was left out gets the default: "--ttl 0" is refused
	// below like any other value outside the limits.
	ttlGiven := false
	fs.Visit(func(f *flag.Flag) { ttlGiven = ttlGiven || f.Name == "ttl" })
	if !ttlGiven {
		*ttl = lockDefaultTTL[*name]
	}
	if *ttl < editorlock.MinTTL || *ttl > editorlock.MaxTTL {
		return usageError{fmt.Errorf("--ttl must be between %s and %s, not %s", editorlock.MinTTL, editorlock.MaxTTL, *ttl)}
	}

	dir, err := editorlock.DefaultDir()
	if err != nil {
		return err
	}

	now := time.Now().UTC()
	oldFolder, old, noProject := oldLocks(*repo, dir)
	if noProject != nil {
		fmt.Fprintln(stderr, "mc lock: warning: no project here, so it is not known whether an mc before 0.3.1 holds this lock in a project's old folder; run this in the project or pass --repo")
	}
	if err := refuseOldLock(old, *name, now); err != nil {
		return err
	}
	warnOldLocks(oldFolder, old, dir, stderr)
	res, err := editorlock.Acquire(dir, editorlock.Request{
		Name: *name, AgentID: *holder, Item: *item, Text: *text, TTL: *ttl, NoRenew: *noRenew, Token: *token,
	}, now)
	if err != nil {
		return err // ErrHeld exits 3; a corrupt file exits 1
	}
	out, err := json.Marshal(res.State)
	if err != nil {
		return err
	}
	fmt.Fprintln(stdout, string(out))
	postAcquireEvents(*name, *holder, *item, *text, res, now, resolveLockEvents(*repo, *eventsPath), stderr)
	return nil
}

// postAcquireEvents writes the events a take or a take-over posted: for the
// editor lock, editor.free first (a take-over only, level warn) and then
// editor.lock; for the commandlet lock, note events. A renewal posts
// nothing. A failure to write is a warning on stderr: the lock operation
// stands and the exit code does not change.
func postAcquireEvents(name, holder, item, text string, res editorlock.Result, now time.Time, events lockEventLog, stderr io.Writer) {
	var evs []model.Event
	switch name {
	case model.LockEditor:
		if res.TookOver != nil {
			evs = append(evs, model.Event{
				Type:  model.EvEditorFree,
				Level: model.LevelWarn,
				Agent: &model.AgentRef{ID: res.TookOver.AgentID},
				Text:  "expired: " + res.TookOver.AgentID + " silent for " + humanDurS(now.Sub(res.TookOver.Heartbeat)),
			})
		}
		if !res.Renewed {
			evs = append(evs, model.Event{
				Type:  model.EvEditorLock,
				Agent: &model.AgentRef{ID: holder, Item: item},
				Text:  text,
			})
		}
	case model.LockCommandlet:
		if res.TookOver != nil {
			evs = append(evs, model.Event{
				Type:  model.EvNote,
				Level: model.LevelWarn,
				Agent: &model.AgentRef{ID: res.TookOver.AgentID},
				Text:  "commandlet lock expired: " + res.TookOver.AgentID + " silent for " + humanDurS(now.Sub(res.TookOver.Heartbeat)),
			})
		}
		if !res.Renewed {
			note := "commandlet lock taken by " + holder
			if text != "" {
				note += ": " + text
			}
			evs = append(evs, model.Event{Type: model.EvNote, Agent: &model.AgentRef{ID: holder}, Text: note})
		}
	}
	appendLockEvents(events, evs, stderr)
}

// ---- mc lock beat ----------------------------------------------------------------

func lockBeat(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("lock beat", flag.ContinueOnError)
	fs.SetOutput(stderr)
	name := fs.String("name", "", "lock name: editor or commandlet (required)")
	holder := fs.String("holder", "", "the agent holding the lock (required)")
	token := fs.String("token", "", "the token the lock was taken with, if any")
	text := fs.String("text", "", "what the holder is doing; replaces the old text when given")
	repo := fs.String("repo", "", "project checkout to search for locks of an older mc")
	if err := parseLockFlags(fs, args); err != nil {
		return err
	}
	if err := checkLockNameHolder(name, holder); err != nil {
		return err
	}
	dir, err := editorlock.DefaultDir()
	if err != nil {
		return err
	}
	oldFolder, old, _ := oldLocks(*repo, dir)
	warnOldLocks(oldFolder, old, dir, stderr)
	now := time.Now().UTC()
	if _, err := editorlock.Beat(dir, *name, *holder, *token, *text, now); err != nil {
		if errors.Is(err, editorlock.ErrNotHolder) {
			return notHolderError(dir, *name, *holder, "beat", now)
		}
		return err
	}
	// A beat posts nothing and prints nothing: the refreshed lock file is
	// the answer.
	return nil
}

// ---- mc lock release ---------------------------------------------------------------

func lockRelease(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("lock release", flag.ContinueOnError)
	fs.SetOutput(stderr)
	name := fs.String("name", "", "lock name: editor or commandlet (required)")
	holder := fs.String("holder", "", "the agent holding the lock (required)")
	token := fs.String("token", "", "the token the lock was taken with, if any")
	repo := fs.String("repo", "", "project checkout whose event log gets the events")
	eventsPath := fs.String("events", "", "event log path")
	if err := parseLockFlags(fs, args); err != nil {
		return err
	}
	if err := checkLockNameHolder(name, holder); err != nil {
		return err
	}
	dir, err := editorlock.DefaultDir()
	if err != nil {
		return err
	}
	oldFolder, old, _ := oldLocks(*repo, dir)
	warnOldLocks(oldFolder, old, dir, stderr)
	now := time.Now().UTC()
	if _, err := editorlock.Release(dir, *name, *holder, *token, now); err != nil {
		if errors.Is(err, editorlock.ErrNotHolder) {
			return notHolderError(dir, *name, *holder, "release", now)
		}
		return err
	}

	var evs []model.Event
	switch *name {
	case model.LockEditor:
		evs = append(evs, model.Event{Type: model.EvEditorFree, Agent: &model.AgentRef{ID: *holder}})
	case model.LockCommandlet:
		evs = append(evs, model.Event{
			Type:  model.EvNote,
			Agent: &model.AgentRef{ID: *holder},
			Text:  "commandlet lock released by " + *holder,
		})
	}
	appendLockEvents(resolveLockEvents(*repo, *eventsPath), evs, stderr)
	return nil
}

// checkLockNameHolder validates the --name and --holder flags shared by
// every subcommand.
func checkLockNameHolder(name, holder *string) error {
	if *name == "" {
		return usageError{errors.New("--name is required: editor or commandlet")}
	}
	if !editorlock.ValidName(*name) {
		return usageError{fmt.Errorf("--name must be editor or commandlet, not %q", *name)}
	}
	if *holder == "" {
		return usageError{errors.New("--holder is required")}
	}
	return nil
}

// notHolderError builds the ErrNotHolder of one failed beat or release,
// saying who holds the lock — or that it is free or expired, or that the
// lock file could not be re-read — so the caller knows what happened.
func notHolderError(dir, name, agentID, action string, now time.Time) error {
	var detail string
	st, err := editorlock.ReadRaw(dir, name)
	switch {
	case err != nil:
		// The re-read failed: say so. Claiming the lock is free would
		// be a guess the error does not support.
		detail = fmt.Sprintf("the lock file could not be re-read: %v", err)
	case st == nil:
		detail = "the lock is free"
	case st.Expired(now):
		detail = fmt.Sprintf("the lock expired: %s silent since %s", st.AgentID, st.Heartbeat.Format(time.RFC3339))
	case st.AgentID == agentID:
		detail = fmt.Sprintf("another run of %s took it at %s", agentID, st.Since.Format(time.RFC3339))
	default:
		detail = fmt.Sprintf("held by %s since %s", st.AgentID, st.Since.Format(time.RFC3339))
	}
	return fmt.Errorf("%s: %s is not held by %s (%s): %w", action, name, agentID, detail, editorlock.ErrNotHolder)
}

// ---- mc lock status -----------------------------------------------------------------

func lockStatus(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("lock status", flag.ContinueOnError)
	fs.SetOutput(stderr)
	only := fs.String("name", "", "show one lock only (editor or commandlet)")
	asJSON := fs.Bool("json", false, "print JSON instead of lines")
	repo := fs.String("repo", "", "project checkout to search for locks of an older mc")
	if err := parseLockFlags(fs, args); err != nil {
		return err
	}
	if *only != "" && !editorlock.ValidName(*only) {
		return usageError{fmt.Errorf("--name must be editor or commandlet, not %q", *only)}
	}
	dir, err := editorlock.DefaultDir()
	if err != nil {
		return err
	}
	oldFolder, found, noProject := oldLocks(*repo, dir)
	if noProject != nil {
		fmt.Fprintln(stderr, "mc lock: no project here, so locks that an mc before 0.3.1 holds in a project's old folder are not shown; run this in the project or pass --repo")
	}
	warnOldLocks(oldFolder, found, dir, stderr)
	now := time.Now().UTC()

	names := []string{model.LockEditor, model.LockCommandlet}
	if *only != "" {
		names = []string{*only}
	}

	// Read the locks as they are. An expired lock is free: the text form
	// notes who went silent, the JSON form says null. status exits 0 unless
	// a file is corrupt.
	raw := make(map[string]*editorlock.State, len(names))
	for _, n := range names {
		st, err := editorlock.ReadRaw(dir, n)
		if err != nil {
			return err
		}
		raw[n] = st
	}
	var old []editorlock.OldLock
	for _, l := range found {
		if *only == "" || *only == l.Name {
			old = append(old, l)
		}
	}

	if *asJSON {
		parts := make([]string, 0, len(names))
		for _, n := range names {
			// The same shape as in the dashboard's snapshot; null when free.
			var view *model.EditorLock
			if st := raw[n]; st != nil && !st.Expired(now) {
				view = st.View()
			}
			value, err := json.Marshal(view)
			if err != nil {
				return err
			}
			key, err := json.Marshal(n)
			if err != nil {
				return err
			}
			parts = append(parts, string(key)+":"+string(value))
		}
		// Only there when the old folder has a lock file, held or not, so the
		// usual answer keeps its two keys.
		if len(old) > 0 {
			views := map[string]oldLockView{}
			for _, l := range old {
				if l.Err != nil {
					views[l.Name] = oldLockView{Error: l.Err.Error()}
					continue
				}
				views[l.Name] = oldLockView{EditorLock: l.State.View(), Expired: l.State.Expired(now)}
			}
			value, err := json.Marshal(views)
			if err != nil {
				return err
			}
			parts = append(parts, `"oldLocation":`+string(value))
		}
		fmt.Fprintln(stdout, "{"+strings.Join(parts, ",")+"}")
		return nil
	}
	for _, n := range names {
		fmt.Fprintln(stdout, lockStatusLine(n, raw[n], now))
	}
	// Not on stdout: a script reads one line per lock there.
	for _, l := range old {
		if l.Err != nil {
			fmt.Fprintf(stderr, "%s (old location): not readable: %v\n", l.Name, l.Err)
			continue
		}
		fmt.Fprintln(stderr, lockStatusLine(l.Name+" (old location)", l.State, now))
	}
	return nil
}

// oldLockView is a lock of the old folder in `mc lock status --json`: the usual
// fields and whether it has expired, or only why its file cannot be read.
type oldLockView struct {
	*model.EditorLock
	Expired bool   `json:"expired,omitempty"`
	Error   string `json:"error,omitempty"`
}

// lockStatusLine is one lock's line of the text status.
func lockStatusLine(name string, st *editorlock.State, now time.Time) string {
	if st == nil {
		return name + ": free"
	}
	if st.Expired(now) {
		return fmt.Sprintf("%s: free (expired: %s silent since %s)", name, st.AgentID, st.Heartbeat.Format(time.RFC3339))
	}
	line := name + ": " + st.AgentID
	if st.Item != "" {
		line += ", item " + st.Item
	}
	line += ", held " + humanDurS(now.Sub(st.Since))
	line += ", expires in " + humanDurS(st.Expires().Sub(now))
	if st.Text != "" {
		line += " — " + st.Text
	}
	return line
}

// heldLine is the stderr line of a refused acquire: who holds the lock,
// since when, until when, and what they are doing.
func heldLine(st editorlock.State) string {
	line := fmt.Sprintf("held by %s since %s, expires %s",
		st.AgentID, st.Since.Format(time.RFC3339), st.Expires().Format(time.RFC3339))
	if st.Text != "" {
		line += ": " + st.Text
	}
	return line
}

// appendLockEvents appends the events one lock operation posted. A failure
// to write, or no project to write to, is a warning: the lock operation stands
// and the exit code does not change.
func appendLockEvents(events lockEventLog, evs []model.Event, stderr io.Writer) {
	if len(evs) == 0 {
		return
	}
	if events.err != nil {
		fmt.Fprintf(stderr, "mc lock: warning: the lock changed but no event was written: %v\n", events.err)
		return
	}
	for _, ev := range evs {
		if _, err := eventlog.Append(events.path, ev); err != nil {
			fmt.Fprintf(stderr, "mc lock: warning: the lock changed but its event was not written: %v\n", err)
		}
	}
}

// humanDurS formats a duration with seconds: "37s", "4m10s", "1h 5m",
// "1d 3h". It is used in the status lines and in the expiry event texts:
// a silence of half a minute must not read as "0m".
func humanDurS(d time.Duration) string {
	s := int64(d.Seconds())
	if s < 0 {
		s = 0
	}
	switch {
	case s < 60:
		return strconv.FormatInt(s, 10) + "s"
	case s < 3600:
		return strconv.FormatInt(s/60, 10) + "m" + strconv.FormatInt(s%60, 10) + "s"
	case s < 86400:
		return strconv.FormatInt(s/3600, 10) + "h " + strconv.FormatInt((s%3600)/60, 10) + "m"
	default:
		return strconv.FormatInt(s/86400, 10) + "d " + strconv.FormatInt((s%86400)/3600, 10) + "h"
	}
}
