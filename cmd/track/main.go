// Command track is the CLI for updating plan status in tracking/tracker.json.
// It validates each move against the pipeline rules, updates
// tracking/tracker.json, appends to tracking/ledger.jsonl and regenerates the
// Markdown checklists.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/xphox2/orca-mission-control/internal/tracker"
)

const usage = `track — Orca Mission Control plan tracker

Usage:
  track summary                         overall and per-phase progress
  track list [--status S] [ID]          leaf items, optionally under ID
  track show ID                         one item in full
  track validate                        check tracker.json
  track gen [--check]                   write (or verify) the Markdown checklists

  track stage ID STATUS --by ROLE [--owner O] [--model M] [--note N] [--evidence E]...
  track done ID --by ROLE --evidence E [--evidence E]... [--note N]
  track block ID --by ROLE [--blocked-by ID]... [--note N]
  track unblock ID --by ROLE
  track cancel ID --by ROLE --note REASON
  track add ID --by ROLE --title T [--acceptance A] [--section S]
  track note ID --by ROLE --note TEXT   progress note, status unchanged

Statuses: todo, spec, building, qa, review, done, blocked, cancelled
Roles:    worker, qa, pm, lead, owner

Rules: workers may not mark work done; done needs evidence; groups are computed.
TRACK_ROLE in the environment pins the role for a session (and replaces --by).
Global flag: --dir PATH (the tracking directory; found automatically by default).
`

// lockWait is how long a writing command waits for other track commands.
const lockWait = 60 * time.Second

func cancelledNote(n int) string {
	if n == 0 {
		return ""
	}
	return fmt.Sprintf("  (%d cancelled)", n)
}

type multi []string

func (m *multi) String() string     { return strings.Join(*m, ",") }
func (m *multi) Set(s string) error { *m = append(*m, s); return nil }

func main() {
	if err := run(os.Args[1:], os.Stdout, time.Now()); err != nil {
		fmt.Fprintln(os.Stderr, "track:", err)
		os.Exit(1)
	}
}

// findDir walks up from the working directory to the tracking directory.
func findDir() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		candidate := filepath.Join(dir, "tracking")
		if _, err := os.Stat(filepath.Join(candidate, "tracker.json")); err == nil {
			return candidate, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", errors.New("tracking/tracker.json not found here or in any parent directory (use --dir)")
		}
		dir = parent
	}
}

func run(args []string, out io.Writer, now time.Time) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		fmt.Fprint(out, usage)
		return nil
	}
	// --dir may also come before the command.
	var dirFirst string
	if len(args) >= 3 && args[0] == "--dir" {
		dirFirst, args = args[1], args[2:]
	}
	cmd, rest := args[0], args[1:]

	fs := flag.NewFlagSet("track "+cmd, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var (
		dir        = fs.String("dir", "", "tracking directory")
		by         = fs.String("by", "", "role making the change")
		owner      = fs.String("owner", "", "role or agent holding the item")
		model      = fs.String("model", "", "model doing the work")
		note       = fs.String("note", "", "note or reason")
		status     = fs.String("status", "", "filter by status")
		title      = fs.String("title", "", "title of a new item")
		acceptance = fs.String("acceptance", "", "check that proves the item is done")
		section    = fs.String("section", "", "plan section")
		check      = fs.Bool("check", false, "verify instead of writing")
		evidence   multi
		blockedBy  multi
	)
	fs.Var(&evidence, "evidence", "evidence for the change (repeatable)")
	fs.Var(&blockedBy, "blocked-by", "item or decision blocking this one (repeatable)")
	// Positional arguments (ID, status) may come before, between or after flags.
	var pos []string
	for {
		if err := fs.Parse(rest); err != nil {
			return err
		}
		if fs.NArg() == 0 {
			break
		}
		pos = append(pos, fs.Arg(0))
		rest = fs.Args()[1:]
	}

	// TRACK_ROLE pins the role for a session. Worker specs set it, so a worker
	// cannot pass --by lead by mistake. The owner role is a person: it is
	// accepted only when the environment says so.
	if envRole := os.Getenv("TRACK_ROLE"); envRole != "" {
		if *by == "" {
			*by = envRole
		} else if *by != envRole {
			return fmt.Errorf("--by %s does not match TRACK_ROLE=%s set for this session", *by, envRole)
		}
	} else if *by == tracker.RoleOwner {
		return errors.New("--by owner is for the owner only: set TRACK_ROLE=owner in the owner's own shell")
	}

	if *dir == "" {
		*dir = dirFirst
	}
	if *dir == "" {
		d, err := findDir()
		if err != nil {
			return err
		}
		*dir = d
	}
	file := filepath.Join(*dir, "tracker.json")
	ledgerFile := filepath.Join(*dir, "ledger.jsonl")

	// Commands that write hold the lock from before the tracker is read until
	// everything is written, so overlapping runs queue up instead of
	// overwriting each other.
	switch cmd {
	case "stage", "done", "block", "unblock", "cancel", "add", "note":
		unlock, err := tracker.Lock(*dir, lockWait)
		if err != nil {
			return err
		}
		defer unlock()

	case "gen":
		// The check takes the lock too, so it never reads a tracker whose
		// checklists are still being rewritten by another command.
		unlock, err := tracker.Lock(*dir, lockWait)
		if err != nil {
			return err
		}
		defer unlock()
	}

	t, err := tracker.Load(file)
	if err != nil {
		return err
	}

	// commit writes one accepted change: the ledger is opened first so that an
	// unwritable ledger stops the change before the tracker is touched.
	commit := func(entry tracker.LedgerEntry) error {
		if err := t.Validate(); err != nil {
			return err
		}
		ledger, err := tracker.OpenLedger(ledgerFile)
		if err != nil {
			return fmt.Errorf("cannot open the ledger, nothing was changed: %w", err)
		}
		defer ledger.Close()
		if err := ledger.Append(entry); err != nil {
			return fmt.Errorf("cannot write the ledger, nothing was changed: %w", err)
		}
		if err := t.Save(file); err != nil {
			revert := tracker.LedgerEntry{
				Time: entry.Time, ID: entry.ID, From: entry.To, To: entry.From, By: entry.By,
				Note: "reverted: tracker.json could not be saved",
			}
			if rerr := ledger.Append(revert); rerr != nil {
				return fmt.Errorf("tracker.json could not be saved (%w) and the ledger could not record that (%v); remove the last line of ledger.jsonl", err, rerr)
			}
			return fmt.Errorf("tracker.json could not be saved, the change was not made: %w", err)
		}
		return t.WriteGenerated(*dir)
	}

	need := func(n int, what string) error {
		if len(pos) != n {
			return fmt.Errorf("usage: track %s %s", cmd, what)
		}
		return nil
	}

	// change applies one status move, then saves, logs and regenerates.
	change := func(id, to string) error {
		if err := t.Validate(); err != nil {
			return fmt.Errorf("tracker.json is invalid; fix it first:\n%w", err)
		}
		entry, err := t.Apply(id, to, tracker.Change{
			By: *by, Owner: *owner, Model: *model, Note: *note,
			Evidence: evidence, BlockedBy: blockedBy,
		}, now)
		if err != nil {
			return err
		}
		if err := commit(entry); err != nil {
			return err
		}
		fmt.Fprintf(out, "%s: %s -> %s (by %s)\n", id, entry.From, entry.To, entry.By)
		return nil
	}

	switch cmd {
	case "validate":
		if err := t.Validate(); err != nil {
			return err
		}
		entries, err := tracker.ReadLedger(ledgerFile)
		if err != nil {
			return err
		}
		if err := t.CheckLedger(entries); err != nil {
			return err
		}
		done, total := t.Progress("")
		fmt.Fprintf(out, "tracker.json is valid and agrees with the ledger: %d items, %d leaves, %d done, %d cancelled\n", len(t.Items), total, done, t.CancelledCount(""))
		return nil

	case "gen":
		if err := t.Validate(); err != nil {
			return err
		}
		if *check {
			drift, err := t.CheckGenerated(*dir)
			if err != nil {
				return err
			}
			if len(drift) > 0 {
				return fmt.Errorf("generated checklists are out of date (run `go run ./cmd/track gen`):\n  %s", strings.Join(drift, "\n  "))
			}
			fmt.Fprintln(out, "generated checklists are current")
			return nil
		}
		if err := t.WriteGenerated(*dir); err != nil {
			return err
		}
		fmt.Fprintf(out, "wrote %d checklist files\n", len(t.Generate()))
		return nil

	case "summary":
		done, total := t.Progress("")
		fmt.Fprintf(out, "Overall: %d/%d done\n", done, total)
		for _, p := range t.Children("") {
			d, n := t.Progress(p.ID)
			fmt.Fprintf(out, "  %-5s %3d/%-3d  %s%s\n", p.ID, d, n, p.Title, cancelledNote(t.CancelledCount(p.ID)))
		}
		return nil

	case "list":
		root := ""
		if len(pos) == 1 {
			root = pos[0]
			if t.Find(root) == nil {
				return fmt.Errorf("%s: no such item", root)
			}
		} else if len(pos) > 1 {
			return errors.New("usage: track list [--status S] [ID]")
		}
		for _, it := range t.Leaves(root) {
			if *status != "" && it.Status != *status {
				continue
			}
			fmt.Fprintf(out, "%-10s %-9s %s\n", it.ID, it.Status, it.Title)
		}
		return nil

	case "show":
		if err := need(1, "ID"); err != nil {
			return err
		}
		it := t.Find(pos[0])
		if it == nil {
			return fmt.Errorf("%s: no such item", pos[0])
		}
		fmt.Fprintf(out, "%s  %s\n", it.ID, it.Title)
		if !t.IsLeaf(it.ID) {
			d, n := t.Progress(it.ID)
			fmt.Fprintf(out, "  group: %d/%d done\n", d, n)
			return nil
		}
		for _, row := range [][2]string{
			{"status", it.Status}, {"owner", it.Owner}, {"model", it.Model},
			{"acceptance", it.Acceptance}, {"evidence", strings.Join(it.Evidence, ", ")},
			{"blocked by", strings.Join(it.BlockedBy, ", ")}, {"note", it.Note},
			{"started", it.Started}, {"finished", it.Finished}, {"plan section", it.Section},
		} {
			if row[1] != "" {
				fmt.Fprintf(out, "  %-12s %s\n", row[0]+":", row[1])
			}
		}
		if it.QARound > 0 {
			fmt.Fprintf(out, "  %-12s %d\n", "qa round:", it.QARound)
		}
		return nil

	case "stage":
		if err := need(2, "ID STATUS --by ROLE"); err != nil {
			return err
		}
		return change(pos[0], pos[1])

	case "done":
		if err := need(1, "ID --by ROLE --evidence E"); err != nil {
			return err
		}
		return change(pos[0], tracker.Done)

	case "block":
		if err := need(1, "ID --by ROLE [--blocked-by ID] [--note N]"); err != nil {
			return err
		}
		return change(pos[0], tracker.Blocked)

	case "unblock":
		if err := need(1, "ID --by ROLE"); err != nil {
			return err
		}
		it := t.Find(pos[0])
		if it == nil {
			return fmt.Errorf("%s: no such item", pos[0])
		}
		if it.Status != tracker.Blocked {
			return fmt.Errorf("%s: is not blocked", pos[0])
		}
		return change(pos[0], it.PrevStatus)

	case "note":
		if err := need(1, "ID --by ROLE --note TEXT"); err != nil {
			return err
		}
		entry, err := t.Note(pos[0], *by, *note, now)
		if err != nil {
			return err
		}
		if err := commit(entry); err != nil {
			return err
		}
		fmt.Fprintf(out, "%s: noted (%s)\n", pos[0], entry.To)
		return nil

	case "cancel":
		if err := need(1, "ID --by ROLE --note REASON"); err != nil {
			return err
		}
		return change(pos[0], tracker.Cancelled)

	case "add":
		if err := need(1, "ID --by ROLE --title T [--acceptance A] [--section S]"); err != nil {
			return err
		}
		if *by != tracker.RoleLead && *by != tracker.RolePM && *by != tracker.RoleOwner {
			return errors.New("adding an item needs --by lead, pm or owner")
		}
		if err := t.Add(&tracker.Item{ID: pos[0], Title: *title, Acceptance: *acceptance, Section: *section}); err != nil {
			return err
		}
		entry := tracker.LedgerEntry{
			Time: now.UTC().Format(time.RFC3339), ID: pos[0], From: "", To: tracker.Todo,
			By: *by, Kind: tracker.KindAdd, Note: "added: " + *title,
		}
		if err := commit(entry); err != nil {
			return err
		}
		fmt.Fprintf(out, "%s: added\n", pos[0])
		return nil
	}
	return fmt.Errorf("unknown command %q (run `track help`)", cmd)
}
