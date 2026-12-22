// Package tracker holds the single source of truth for project plan
// progress: a tree of items identified by stable dotted IDs (P0.1.2), where
// only leaves carry a status and every group's progress is computed.
package tracker

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Statuses a leaf item can hold. They mirror the work pipeline:
// spec (lead) -> building (worker) -> qa (review-and-fix loop) -> review (lead) -> done.
const (
	Todo      = "todo"
	Spec      = "spec"
	Building  = "building"
	QA        = "qa"
	Review    = "review"
	Done      = "done"
	Blocked   = "blocked"
	Cancelled = "cancelled"
)

// Statuses lists every valid status in pipeline order.
var Statuses = []string{Todo, Spec, Building, QA, Review, Done, Blocked, Cancelled}

// Roles that may change an item's status.
const (
	RoleWorker = "worker"
	RoleQA     = "qa"
	RolePM     = "pm"
	RoleLead   = "lead"
	RoleOwner  = "owner"
)

// Roles lists every valid role.
var Roles = []string{RoleWorker, RoleQA, RolePM, RoleLead, RoleOwner}

// Version is the tracker file format this code reads and writes.
const Version = 1

// IDs have at most three levels: phase, subphase, item.
var idPattern = regexp.MustCompile(`^[A-Z][A-Z0-9]*(\.[0-9]+){0,2}$`)

// Item is one node of the plan tree. Status fields are used on leaves only.
type Item struct {
	ID         string   `json:"id"`
	Title      string   `json:"title"`
	Section    string   `json:"plan_section,omitempty"`
	Acceptance string   `json:"acceptance,omitempty"`
	Status     string   `json:"status,omitempty"`
	PrevStatus string   `json:"prev_status,omitempty"`
	Owner      string   `json:"owner,omitempty"`
	Model      string   `json:"model,omitempty"`
	QARound    int      `json:"qa_round,omitempty"`
	Evidence   []string `json:"evidence,omitempty"`
	BlockedBy  []string `json:"blocked_by,omitempty"`
	Note       string   `json:"note,omitempty"`
	Started    string   `json:"started,omitempty"`
	Finished   string   `json:"finished,omitempty"`
	Updated    string   `json:"updated,omitempty"` // time of the last status change
}

// Tracker is the whole plan tree, in document order.
type Tracker struct {
	Version int     `json:"version"`
	Items   []*Item `json:"items"`
}

// LedgerEntry records one change to an item. Entries are append-only.
//
// Kind says what the entry is: "change" for a status change (the default,
// and what entries written before the field existed are read as), "note" for
// a progress note that leaves the status alone, "add" for a new item. The
// field is optional on purpose: an old ledger file stays readable and its
// lines keep their meaning.
type LedgerEntry struct {
	Time      string   `json:"time"`
	ID        string   `json:"id"`
	From      string   `json:"from"`
	To        string   `json:"to"`
	By        string   `json:"by"`
	Kind      string   `json:"kind,omitempty"`
	Owner     string   `json:"owner,omitempty"`
	Model     string   `json:"model,omitempty"`
	QARound   int      `json:"qa_round,omitempty"`
	Evidence  []string `json:"evidence,omitempty"`
	BlockedBy []string `json:"blocked_by,omitempty"`
	Note      string   `json:"note,omitempty"`
}

// The kinds a ledger entry can have.
const (
	// KindChange is a status change: the default for entries without a kind.
	KindChange = "change"
	// KindNote is a progress note; the status does not change.
	KindNote = "note"
	// KindAdd is a new item.
	KindAdd = "add"
)

// IsNote reports whether the entry is a note rather than a status change.
// An entry written before the kind field existed is read by its shape: a
// note leaves the status alone, so from and to are the same.
func (e LedgerEntry) IsNote() bool {
	if e.Kind != "" {
		return e.Kind == KindNote
	}
	return e.From != "" && e.From == e.To
}

// Change describes a requested status change.
type Change struct {
	By        string
	Owner     string
	Model     string
	Note      string
	Evidence  []string
	BlockedBy []string
}

// ParentID returns the ID one level up, or "" for a top-level phase.
func ParentID(id string) string {
	i := strings.LastIndex(id, ".")
	if i < 0 {
		return ""
	}
	return id[:i]
}

// Load reads a tracker file.
func Load(path string) (*Tracker, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var t Tracker
	dec := json.NewDecoder(strings.NewReader(string(data)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&t); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if dec.More() {
		return nil, fmt.Errorf("%s: unexpected data after the tracker object", path)
	}
	if t.Version != Version {
		return nil, fmt.Errorf("%s: version %d is not supported (want %d)", path, t.Version, Version)
	}
	return &t, nil
}

// Save writes the tracker atomically (temp file, then rename).
func (t *Tracker) Save(path string) error {
	data, err := json.MarshalIndent(t, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(path, append(data, '\n'))
}

// writeAtomic replaces path with data through a temp file and rename, so a
// reader never sees a half-written file.
func writeAtomic(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// Find returns the item with the given ID, or nil.
func (t *Tracker) Find(id string) *Item {
	for _, it := range t.Items {
		if it.ID == id {
			return it
		}
	}
	return nil
}

// Children returns the direct children of id in document order.
// An empty id returns the top-level phases.
func (t *Tracker) Children(id string) []*Item {
	var out []*Item
	for _, it := range t.Items {
		if ParentID(it.ID) == id {
			out = append(out, it)
		}
	}
	return out
}

// IsLeaf reports whether the item has no children.
func (t *Tracker) IsLeaf(id string) bool {
	for _, it := range t.Items {
		if ParentID(it.ID) == id {
			return false
		}
	}
	return true
}

// Leaves returns every leaf at or below id (all leaves when id is "").
func (t *Tracker) Leaves(id string) []*Item {
	var out []*Item
	for _, it := range t.Items {
		if id != "" && it.ID != id && !strings.HasPrefix(it.ID, id+".") {
			continue
		}
		if t.IsLeaf(it.ID) {
			out = append(out, it)
		}
	}
	return out
}

// Progress counts done and total leaves at or below id. Cancelled leaves are
// excluded from both, so cancelling work never looks like finishing it.
func (t *Tracker) Progress(id string) (done, total int) {
	for _, it := range t.Leaves(id) {
		if it.Status == Cancelled {
			continue
		}
		total++
		if it.Status == Done {
			done++
		}
	}
	return done, total
}

// CancelledCount counts cancelled leaves at or below id, so reports can show
// them beside the done/total figures.
func (t *Tracker) CancelledCount(id string) int {
	n := 0
	for _, it := range t.Leaves(id) {
		if it.Status == Cancelled {
			n++
		}
	}
	return n
}

// Validate checks the whole tree and returns every problem found.
func (t *Tracker) Validate() error {
	var errs []error
	bad := func(format string, a ...any) { errs = append(errs, fmt.Errorf(format, a...)) }

	for i, it := range t.Items {
		if it == nil {
			return fmt.Errorf("item %d is null", i)
		}
	}
	seen := map[string]bool{}
	for _, it := range t.Items {
		if !idPattern.MatchString(it.ID) {
			bad("%q: invalid ID", it.ID)
			continue
		}
		if seen[it.ID] {
			bad("%s: duplicate ID", it.ID)
		}
		seen[it.ID] = true
		if strings.TrimSpace(it.Title) == "" {
			bad("%s: missing title", it.ID)
		}
	}
	for _, it := range t.Items {
		if p := ParentID(it.ID); p != "" && !seen[p] {
			bad("%s: parent %s does not exist", it.ID, p)
		}
		if !t.IsLeaf(it.ID) {
			if it.Status != "" {
				bad("%s: a group must not carry a status (it is computed from its items)", it.ID)
			}
			if it.PrevStatus != "" || it.Owner != "" || it.Model != "" || it.QARound != 0 || it.Updated != "" ||
				len(it.Evidence) > 0 || len(it.BlockedBy) > 0 || it.Note != "" || it.Started != "" || it.Finished != "" {
				bad("%s: a group must not carry item fields (owner, evidence and so on belong to its items)", it.ID)
			}
			continue
		}
		for _, e := range append(slices.Clone(it.Evidence), it.BlockedBy...) {
			if strings.TrimSpace(e) == "" {
				bad("%s: empty evidence or blocked_by entry", it.ID)
			}
		}
		if it.Status != Blocked && it.PrevStatus != "" {
			bad("%s: prev_status is only for blocked items", it.ID)
		}
		if !slices.Contains(Statuses, it.Status) {
			bad("%s: invalid status %q", it.ID, it.Status)
			continue
		}
		switch it.Status {
		case Done:
			if len(it.Evidence) == 0 {
				bad("%s: done without evidence", it.ID)
			}
			if it.Finished == "" {
				bad("%s: done without a finished time", it.ID)
			}
		case Blocked:
			if len(it.BlockedBy) == 0 && it.Note == "" {
				bad("%s: blocked without blocked_by or a note", it.ID)
			}
			if !slices.Contains([]string{Todo, Spec, Building, QA, Review}, it.PrevStatus) {
				bad("%s: blocked with invalid prev_status %q", it.ID, it.PrevStatus)
			}
		case Cancelled:
			if strings.TrimSpace(it.Note) == "" {
				bad("%s: cancelled without a note giving the reason", it.ID)
			}
		}
	}
	return errors.Join(errs...)
}

// allowed lists the legal moves from each status, besides block and cancel.
var allowed = map[string][]string{
	Todo:     {Spec, Building},
	Spec:     {Building},
	Building: {QA},
	QA:       {Building, Review},
	Review:   {Done, Building, QA},
	Done:     {Building}, // reopen
}

// whoMay lists the roles allowed to move an item into each status.
var whoMay = map[string][]string{
	Spec:      {RoleLead, RolePM, RoleOwner},
	Building:  {RoleWorker, RoleQA, RolePM, RoleLead, RoleOwner},
	QA:        {RoleWorker, RolePM, RoleLead, RoleOwner},
	Review:    {RoleQA, RoleLead, RoleOwner},
	Done:      {RoleLead, RolePM, RoleOwner},
	Blocked:   {RoleWorker, RoleQA, RolePM, RoleLead, RoleOwner},
	Cancelled: {RoleLead, RolePM, RoleOwner},
}

// Apply moves a leaf item to a new status, enforcing the pipeline rules, and
// returns the ledger entry describing the change. The tracker is modified only
// when the change is valid.
func (t *Tracker) Apply(id, to string, c Change, now time.Time) (LedgerEntry, error) {
	var none LedgerEntry
	c.Note = strings.TrimSpace(c.Note)
	c.Evidence = clean(c.Evidence)
	c.BlockedBy = clean(c.BlockedBy)
	it := t.Find(id)
	if it == nil {
		return none, fmt.Errorf("%s: no such item", id)
	}
	if !t.IsLeaf(id) {
		return none, fmt.Errorf("%s: is a group; its status is computed from its items", id)
	}
	if !slices.Contains(Roles, c.By) {
		return none, fmt.Errorf("--by must be one of %s", strings.Join(Roles, ", "))
	}
	from := it.Status
	// Nothing moves back to todo, except an item that was blocked before it started.
	unblockToTodo := from == Blocked && it.PrevStatus == Todo && to == Todo
	if !slices.Contains(Statuses, to) || (to == Todo && !unblockToTodo) {
		return none, fmt.Errorf("cannot move an item to %q", to)
	}
	if from == to {
		return none, fmt.Errorf("%s: already %s", id, to)
	}
	if from == Cancelled {
		return none, fmt.Errorf("%s: is cancelled; add a new item instead", id)
	}

	switch {
	case to == Blocked:
		if from == Done {
			return none, fmt.Errorf("%s: is done; reopen it to building first", id)
		}
		if len(c.BlockedBy) == 0 && c.Note == "" {
			return none, errors.New("blocking needs --blocked-by or --note")
		}
	case to == Cancelled:
		if from == Done {
			return none, fmt.Errorf("%s: is done; finished work cannot be cancelled (reopen it to building first)", id)
		}
		if c.Note == "" {
			return none, errors.New("cancelling needs --note with the reason")
		}
	case from == Blocked:
		if to != it.PrevStatus {
			return none, fmt.Errorf("%s: was %s before it was blocked; unblock returns it there", id, it.PrevStatus)
		}
	default:
		if !slices.Contains(allowed[from], to) {
			return none, fmt.Errorf("%s: cannot go from %s to %s (allowed: %s)", id, from, to, strings.Join(allowed[from], ", "))
		}
	}
	if to != Todo && !slices.Contains(whoMay[to], c.By) {
		return none, fmt.Errorf("%s: role %q may not move an item to %s (allowed: %s)", id, c.By, to, strings.Join(whoMay[to], ", "))
	}
	if from == Done && c.By != RoleLead && c.By != RoleOwner {
		return none, fmt.Errorf("%s: only lead or owner may reopen a done item", id)
	}
	if from == Done && c.Note == "" {
		return none, errors.New("reopening needs --note with the reason")
	}
	evidence := append(slices.Clone(it.Evidence), c.Evidence...)
	if to == Done && len(c.Evidence) == 0 {
		return none, fmt.Errorf("%s: done needs --evidence (a PR or commit link, test output, or a file path)", id)
	}

	stamp := now.UTC().Format(time.RFC3339)
	if c.Owner != "" {
		it.Owner = c.Owner
	}
	if c.Model != "" {
		it.Model = c.Model
	}
	it.Evidence = evidence
	if it.Started == "" && to != Blocked && to != Cancelled && to != Todo {
		it.Started = stamp // blocking or cancelling unstarted work does not start it
	}
	it.Note = c.Note
	it.BlockedBy = nil
	it.PrevStatus = ""
	it.Finished = ""
	switch to {
	case Blocked:
		it.PrevStatus = from
		it.BlockedBy = c.BlockedBy
	case QA:
		if from != Blocked { // returning from a block is not a new QA round
			it.QARound++
		}
	case Done:
		it.Finished = stamp
	}
	it.Status = to
	it.Updated = stamp

	return LedgerEntry{
		Time: stamp, ID: id, From: from, To: to, By: c.By, Kind: KindChange,
		Owner: it.Owner, Model: it.Model, QARound: it.QARound,
		Evidence: c.Evidence, BlockedBy: c.BlockedBy, Note: c.Note,
	}, nil
}

// clean trims entries and drops empty ones, so "" or " " never counts as
// evidence, a blocker or a reason.
func clean(in []string) []string {
	var out []string
	for _, s := range in {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// Note records a progress note on a leaf without changing its status, so a
// long stage (a QA round, a build) can report what is happening inside it.
func (t *Tracker) Note(id, by, note string, now time.Time) (LedgerEntry, error) {
	var none LedgerEntry
	note = strings.TrimSpace(note)
	it := t.Find(id)
	switch {
	case it == nil:
		return none, fmt.Errorf("%s: no such item", id)
	case !t.IsLeaf(id):
		return none, fmt.Errorf("%s: is a group; put the note on one of its items", id)
	case !slices.Contains(Roles, by):
		return none, fmt.Errorf("--by must be one of %s", strings.Join(Roles, ", "))
	case note == "":
		return none, errors.New("a note needs --note with text")
	case it.Status == Done || it.Status == Cancelled:
		return none, fmt.Errorf("%s: is %s; notes are for work in progress", id, it.Status)
	}
	stamp := now.UTC().Format(time.RFC3339)
	if it.Status == Blocked && it.Note != "" {
		// The note of a blocked item may be the only record of why it is
		// blocked. Keep it and add the new text to it.
		note = it.Note + "\n" + note
	}
	it.Note = note
	it.Updated = stamp
	return LedgerEntry{
		Time: stamp, ID: id, From: it.Status, To: it.Status, By: by, Kind: KindNote,
		Owner: it.Owner, Model: it.Model, QARound: it.QARound, Note: note,
	}, nil
}

// Add appends a new leaf item. IDs are never reused or renumbered.
func (t *Tracker) Add(it *Item) error {
	if !idPattern.MatchString(it.ID) {
		return fmt.Errorf("%q: invalid ID", it.ID)
	}
	if t.Find(it.ID) != nil {
		return fmt.Errorf("%s: already exists", it.ID)
	}
	if strings.TrimSpace(it.Title) == "" {
		return errors.New("a title is required")
	}
	if p := ParentID(it.ID); p != "" {
		parent := t.Find(p)
		if parent == nil {
			return fmt.Errorf("parent %s does not exist", p)
		}
		next := 1
		for _, sib := range t.Children(p) {
			if n, err := strconv.Atoi(sib.ID[len(p)+1:]); err == nil && n >= next {
				next = n + 1
			}
		}
		if want := fmt.Sprintf("%s.%d", p, next); it.ID != want {
			return fmt.Errorf("%s: the next free ID under %s is %s", it.ID, p, want)
		}
		if parent.Status != "" && parent.Status != Todo {
			return fmt.Errorf("parent %s already has status %s; it cannot become a group", p, parent.Status)
		}
		// The parent becomes a group. It keeps its acceptance as the goal its
		// items must add up to; nothing else was set on an untouched todo item.
		*parent = Item{ID: parent.ID, Title: parent.Title, Section: parent.Section, Acceptance: parent.Acceptance}
	}
	it.Status = Todo
	// Insert after the last existing descendant of the parent to keep document order.
	pos := len(t.Items)
	if p := ParentID(it.ID); p != "" {
		for i, other := range t.Items {
			if other.ID == p || strings.HasPrefix(other.ID, p+".") {
				pos = i + 1
			}
		}
	}
	t.Items = slices.Insert(t.Items, pos, it)
	return nil
}

// Ledger is the append-only history file, opened for appending.
type Ledger struct{ f *os.File }

// OpenLedger opens (creating if needed) the JSON-lines ledger. Opening it
// before the tracker is saved means an unwritable ledger stops the change
// before anything is modified.
func OpenLedger(path string) (*Ledger, error) {
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, err
	}
	return &Ledger{f}, nil
}

// Append writes one entry and flushes it to disk.
func (l *Ledger) Append(e LedgerEntry) error {
	line, err := json.Marshal(e)
	if err != nil {
		return err
	}
	if _, err := l.f.Write(append(line, '\n')); err != nil {
		return err
	}
	return l.f.Sync()
}

// Close closes the ledger file.
func (l *Ledger) Close() error { return l.f.Close() }

// AppendLedger opens the ledger, appends one entry and closes it.
func AppendLedger(path string, e LedgerEntry) error {
	l, err := OpenLedger(path)
	if err != nil {
		return err
	}
	if err := l.Append(e); err != nil {
		l.Close()
		return err
	}
	return l.Close()
}

// ReadLedger returns every ledger entry in order. A missing file is empty.
func ReadLedger(path string) ([]LedgerEntry, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	entries, err := parseLedger(string(data))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return entries, nil
}

// ReadLedgerTail returns the newest max entries of the ledger, oldest first.
//
// The ledger grows for ever and the dashboard only shows the newest lines,
// so the file is read from the end: the tail is enough and the whole file
// is never held in memory. A missing file is empty.
func ReadLedgerTail(path string, max int) ([]LedgerEntry, error) {
	if max <= 0 {
		return nil, nil
	}
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	// Read at most the last ledgerTailBytes, and always a bit more than a
	// line needs so the first line of the tail is complete.
	const ledgerTailBytes = 1 << 20 // 1 MB
	const ledgerLineBytes = 4096
	size := info.Size()
	start := int64(0)
	if size > ledgerTailBytes {
		start = size - ledgerTailBytes
	}
	// The ledger can be shortened between the stat and the read. A short
	// read is not an error: the bytes that were read are the tail of the
	// file as it is now, and the zero bytes behind them would only be
	// malformed lines.
	tail, err := readTail(f, start, size)
	if err != nil {
		return nil, err
	}
	text := string(tail)
	if start > 0 {
		// The first line of the tail is probably cut in half: drop it.
		if i := strings.IndexByte(text, '\n'); i >= 0 {
			text = text[i+1:]
		} else {
			text = ""
		}
	}
	entries, err := parseLedger(text)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if len(entries) > max {
		entries = entries[len(entries)-max:]
	}
	return entries, nil
}

// readTail reads the bytes of the ledger from start, at most size of them.
//
// The ledger can be shortened between the moment it was measured and the
// moment it is read. That is a short read and not an error: the bytes that
// were read are the file as it is now. The zero bytes behind them would
// only be malformed lines, so they are cut off.
func readTail(f *os.File, start, size int64) ([]byte, error) {
	if size < start {
		return nil, nil
	}
	buf := make([]byte, size-start)
	n, err := f.ReadAt(buf, start)
	if err != nil && !(errors.Is(err, io.EOF) && n > 0) {
		return nil, err
	}
	return buf[:n], nil
}

// parseLedger reads the JSON lines of a ledger.
func parseLedger(text string) ([]LedgerEntry, error) {
	var out []LedgerEntry
	for n, line := range strings.Split(text, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var e LedgerEntry
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			return nil, fmt.Errorf("ledger line %d: %w", n+1, err)
		}
		out = append(out, e)
	}
	return out, nil
}

// CheckLedger verifies that the tracker agrees with its history: every leaf's
// status must be the last status the ledger recorded for it, and a leaf the
// ledger never mentions must still be todo. This catches hand edits to
// tracker.json and changes lost between the two files.
//
// Notes are not status changes: they leave the status alone, so they are
// skipped when the last status per item is worked out. An entry without a
// kind is read by its shape (from == to means a note), so a ledger written
// before the kind field existed still checks out.
func (t *Tracker) CheckLedger(entries []LedgerEntry) error {
	last := map[string]string{}
	for _, e := range entries {
		if e.IsNote() {
			continue
		}
		last[e.ID] = e.To
	}
	var errs []error
	for _, it := range t.Leaves("") {
		want, logged := last[it.ID]
		if !logged {
			want = Todo
		}
		if it.Status != want {
			errs = append(errs, fmt.Errorf("%s: tracker says %s but the ledger says %s (status must be changed with the track command)", it.ID, it.Status, want))
		}
		delete(last, it.ID)
	}
	for id, to := range last {
		if to != "" && t.Find(id) == nil {
			errs = append(errs, fmt.Errorf("%s: is in the ledger but not in the tracker (items are never deleted)", id))
		}
	}
	return errors.Join(errs...)
}
