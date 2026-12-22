package collect

import (
	"context"
	"os"
	"path/filepath"
	"time"

	"github.com/xphox2/orca-mission-control/internal/model"
	"github.com/xphox2/orca-mission-control/internal/tracker"
)

// Where the plan lives inside the repository.
const (
	trackerDirName        = "tracking"
	trackerFileName       = "tracker.json"
	trackerLedgerFileName = "ledger.jsonl"
)

// trackerLedgerLimit is how many ledger lines the view carries.
const trackerLedgerLimit = 200

// Tracker reads tracking/tracker.json and tracking/ledger.jsonl.
type Tracker struct {
	cfg Config

	// The ledger is only read when it changed: the file grows for ever and
	// the collector runs every two seconds.
	ledgerSize  int64
	ledgerMod   time.Time
	ledgerView  []model.LedgerLine
	ledgerKnown bool
}

func NewTracker(cfg Config) *Tracker     { return &Tracker{cfg: cfg} }
func (*Tracker) Name() string            { return "tracker" }
func (*Tracker) Interval() time.Duration { return 2 * time.Second }

// Collect builds the whole tracker view: the phase tree with computed
// roll-ups, the leaf count per status and the newest ledger lines. It only
// reads files; nothing outside the process is changed.
func (t *Tracker) Collect(ctx context.Context) (model.Patch, error) {
	p := model.Patch{Source: t.Name()}
	if err := ctx.Err(); err != nil {
		return p, err
	}
	dir := filepath.Join(t.cfg.RepoDir, trackerDirName)
	tr, err := tracker.Load(filepath.Join(dir, trackerFileName))
	if err != nil {
		if t.cfg.TrackerOptional && os.IsNotExist(err) {
			view := buildTrackerView(nil)
			p.Tracker = &view
			return p, nil
		}
		return p, err
	}
	view := buildTrackerView(tr)
	lines, err := t.readLedger(filepath.Join(dir, trackerLedgerFileName))
	if err != nil {
		// The plan itself is still worth showing; the source reports the error.
		p.Tracker = &view
		return p, err
	}
	view.Ledger = lines
	p.Tracker = &view
	return p, nil
}

// readLedger returns the newest ledger lines. The file is read only when it
// changed since the last time; until then the lines from then are reused.
// Only the tail of the file is read: the ledger grows for ever and the
// dashboard shows the newest lines only.
func (t *Tracker) readLedger(path string) ([]model.LedgerLine, error) {
	info, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			t.ledgerKnown = true
			t.ledgerSize = 0
			t.ledgerView = []model.LedgerLine{}
			return t.ledgerView, nil
		}
		return nil, err
	}
	if t.ledgerKnown && info.Size() == t.ledgerSize && info.ModTime().Equal(t.ledgerMod) {
		return t.ledgerView, nil
	}
	entries, err := tracker.ReadLedgerTail(path, trackerLedgerLimit)
	if err != nil {
		return nil, err
	}
	t.ledgerSize = info.Size()
	t.ledgerMod = info.ModTime()
	t.ledgerKnown = true
	t.ledgerView = trackerLedgerLines(entries)
	return t.ledgerView, nil
}

// trackerCounts is the roll-up of one node.
type trackerCounts struct{ done, total, cancelled int }

func (c trackerCounts) add(o trackerCounts) trackerCounts {
	return trackerCounts{c.done + o.done, c.total + o.total, c.cancelled + o.cancelled}
}

// trackerLeafCounts scores one leaf. A cancelled leaf counts in neither done
// nor total, exactly as tracker.Progress does, so the dashboard agrees with
// `go run ./cmd/track summary`.
func trackerLeafCounts(status string) trackerCounts {
	switch status {
	case tracker.Cancelled:
		return trackerCounts{cancelled: 1}
	case tracker.Done:
		return trackerCounts{done: 1, total: 1}
	default:
		return trackerCounts{total: 1}
	}
}

// buildTrackerView turns the loaded plan into the tree the browser renders.
// Parents come from the IDs (P0.1.2 -> P0.1 -> P0); groups carry computed
// Done/Total/Cancelled, leaves carry the item's own fields.
func buildTrackerView(tr *tracker.Tracker) model.TrackerView {
	view := model.TrackerView{
		Phases: []model.TrackerNode{},
		Stages: map[string]int{},
		Ledger: []model.LedgerLine{},
	}
	// Every known status is present, even at zero, so the browser never reads
	// a null map and every column header has a number.
	for _, s := range tracker.Statuses {
		view.Stages[s] = 0
	}
	if tr == nil {
		return view
	}

	byID := make(map[string]*tracker.Item, len(tr.Items))
	group := make(map[string]bool, len(tr.Items))
	for _, it := range tr.Items {
		if it == nil {
			continue // a null entry in the file must never crash the dashboard
		}
		byID[it.ID] = it
		if p := tracker.ParentID(it.ID); p != "" {
			group[p] = true
		}
	}

	// Roll every leaf up into itself and into each ancestor that exists.
	counts := make(map[string]trackerCounts, len(byID))
	var root trackerCounts
	for _, it := range tr.Items {
		if it == nil || group[it.ID] {
			continue
		}
		c := trackerLeafCounts(it.Status)
		root = root.add(c)
		view.Stages[it.Status]++
		counts[it.ID] = counts[it.ID].add(c)
		for id := tracker.ParentID(it.ID); id != ""; id = tracker.ParentID(id) {
			if _, ok := byID[id]; ok {
				counts[id] = counts[id].add(c)
			}
		}
	}
	view.Done, view.Total, view.Cancelled = root.done, root.total, root.cancelled

	// Children in document order. An item whose parent is missing from the
	// file hangs off the nearest ancestor that does exist, so nothing silently
	// disappears from the tree.
	children := make(map[string][]*tracker.Item, len(byID))
	for _, it := range tr.Items {
		if it == nil {
			continue
		}
		parent := tracker.ParentID(it.ID)
		for parent != "" && byID[parent] == nil {
			parent = tracker.ParentID(parent)
		}
		children[parent] = append(children[parent], it)
	}
	for _, it := range children[""] {
		view.Phases = append(view.Phases, trackerNode(it, children, group, counts))
	}
	return view
}

// trackerNode converts one item; a group recurses into its children.
func trackerNode(it *tracker.Item, children map[string][]*tracker.Item, group map[string]bool, counts map[string]trackerCounts) model.TrackerNode {
	c := counts[it.ID]
	n := model.TrackerNode{
		ID:         it.ID,
		Title:      it.Title,
		Acceptance: it.Acceptance,
		Done:       c.done,
		Total:      c.total,
		Cancelled:  c.cancelled,
	}
	if !group[it.ID] {
		n.Status = it.Status
		n.Owner = it.Owner
		n.Model = it.Model
		n.QARound = it.QARound
		n.Evidence = it.Evidence
		n.BlockedBy = it.BlockedBy
		n.Note = it.Note
		n.Updated = it.Updated
		return n
	}
	for _, kid := range children[it.ID] {
		n.Children = append(n.Children, trackerNode(kid, children, group, counts))
	}
	return n
}

// trackerLedgerLines returns the newest ledger lines first, capped at
// trackerLedgerLimit. The result is never nil, so the browser reads [] not null.
func trackerLedgerLines(entries []tracker.LedgerEntry) []model.LedgerLine {
	out := make([]model.LedgerLine, 0, min(len(entries), trackerLedgerLimit))
	for i := len(entries) - 1; i >= 0 && len(out) < trackerLedgerLimit; i-- {
		e := entries[i]
		out = append(out, model.LedgerLine{
			Time: trackerLedgerTime(e.Time),
			ID:   e.ID,
			From: e.From,
			To:   e.To,
			By:   e.By,
			Kind: e.Kind,
			Note: e.Note,
		})
	}
	return out
}

// trackerLedgerTime parses an RFC 3339 stamp as UTC. Anything unparsable is
// the zero time, which the browser shows as "never".
func trackerLedgerTime(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}
	}
	return t.UTC()
}
