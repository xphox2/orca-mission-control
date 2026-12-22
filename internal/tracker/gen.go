package tracker

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const generatedNote = "<!-- Generated from tracking/tracker.json by `go run ./cmd/track gen`. Do not edit by hand. -->\n"

func percent(done, total int) int {
	if total == 0 {
		return 0
	}
	return done * 100 / total
}

// state summarises a group for the overview table.
func (t *Tracker) state(id string) string {
	done, total := t.Progress(id)
	switch {
	case total == 0:
		return "cancelled"
	case done == total:
		return "complete"
	}
	active, blocked := 0, 0
	for _, it := range t.Leaves(id) {
		switch it.Status {
		case Blocked:
			blocked++
		case Spec, Building, QA, Review:
			active++
		}
	}
	switch {
	case blocked > 0:
		return "blocked"
	case active > 0 || done > 0:
		return "in progress"
	}
	return "not started"
}

// mdText renders text as one safe Markdown line.
//
// Everything the tracker holds is written by an agent or by a person, and a
// note may well contain a newline, a pipe or a pair of asterisks. Written
// raw, those break the structure of the generated page: a newline ends the
// list item and starts a new paragraph, a pipe ends a table cell, and `**`
// starts emphasis. So every piece of free text is rendered through this
// function: newlines become spaces, and the characters that would start
// inline formatting are escaped.
func mdText(s string) string {
	s = strings.ReplaceAll(s, "\r\n", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "\r", " ")
	// One pass: the replacement text is never scanned again, so the escaped
	// pipe and the escaped backslash do not fight each other.
	return strings.NewReplacer(
		"\\", "\\\\",
		"|", "\\|",
		"`", "\\`",
		"*", "\\*",
		"_", "\\_",
		"[", "\\[",
		"]", "\\]",
	).Replace(s)
}

// cell makes text safe inside a Markdown table cell.
func cell(s string) string { return mdText(s) }

// stageCounts counts the leaves at or below id by status.
func (t *Tracker) stageCounts(id string) map[string]int {
	c := map[string]int{}
	for _, it := range t.Leaves(id) {
		c[it.Status]++
	}
	return c
}

// stageSummary lists the non-zero in-flight stages under id, for example
// " · 3 building, 5 qa". It is empty when nothing is in flight.
func (t *Tracker) stageSummary(id string) string {
	c := t.stageCounts(id)
	var parts []string
	for _, s := range []string{Spec, Building, QA, Review, Blocked} {
		if c[s] > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", c[s], s))
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return " · " + strings.Join(parts, ", ")
}

// lastChanged returns the most recently changed leaf, or nil if none has a
// recorded change time.
func (t *Tracker) lastChanged() *Item { return t.lastChangedIn("") }

func (t *Tracker) lastChangedIn(id string) *Item {
	var last *Item
	for _, it := range t.Leaves(id) {
		if it.Updated != "" && (last == nil || it.Updated > last.Updated) {
			last = it
		}
	}
	return last
}

func cancelledNote(n int) string {
	if n == 0 {
		return ""
	}
	return fmt.Sprintf(", %d cancelled", n)
}

func leafLine(it *Item) string {
	box := " "
	if it.Status == Done {
		box = "x"
	}
	title := mdText(it.Title)
	if it.Status == Cancelled {
		title = "~~" + title + "~~"
	}
	var parts []string
	parts = append(parts, it.Status)
	if it.Owner != "" || it.Model != "" {
		who := mdText(it.Owner)
		if it.Model != "" {
			who = strings.TrimSpace(who + " (" + mdText(it.Model) + ")")
		}
		parts = append(parts, who)
	}
	if it.QARound > 0 {
		parts = append(parts, fmt.Sprintf("QA round %d", it.QARound))
	}
	if it.Updated != "" && it.Status != Done {
		parts = append(parts, "updated "+it.Updated)
	}
	if len(it.BlockedBy) > 0 {
		parts = append(parts, "blocked by "+mdText(strings.Join(it.BlockedBy, ", ")))
	}
	if len(it.Evidence) > 0 {
		parts = append(parts, "evidence: "+mdText(strings.Join(it.Evidence, ", ")))
	}
	if it.Note != "" {
		parts = append(parts, "note: "+mdText(it.Note))
	}
	line := fmt.Sprintf("- [%s] **%s** %s — %s", box, it.ID, title, strings.Join(parts, " · "))
	if it.Acceptance != "" && it.Status != Done && it.Status != Cancelled {
		line += fmt.Sprintf("\n  - _Done when:_ %s", mdText(it.Acceptance))
	}
	return line
}

func (t *Tracker) writeNode(b *strings.Builder, it *Item, depth int) {
	indent := strings.Repeat("  ", depth)
	if t.IsLeaf(it.ID) {
		for _, l := range strings.Split(leafLine(it), "\n") {
			b.WriteString(indent + l + "\n")
		}
		return
	}
	done, total := t.Progress(it.ID)
	box := " "
	if total > 0 && done == total {
		box = "x"
	}
	fmt.Fprintf(b, "%s- [%s] **%s %s** — %d/%d (%d%%)%s%s\n", indent, box, it.ID, mdText(it.Title), done, total, percent(done, total), cancelledNote(t.CancelledCount(it.ID)), t.stageSummary(it.ID))
	if it.Acceptance != "" {
		fmt.Fprintf(b, "%s  - _Goal:_ %s\n", indent, mdText(it.Acceptance))
	}
	for _, c := range t.Children(it.ID) {
		t.writeNode(b, c, depth+1)
	}
}

// Generate renders every checklist file, keyed by path relative to the
// tracking directory. Output depends only on the tracker, so it is stable.
func (t *Tracker) Generate() map[string]string {
	files := map[string]string{}

	var b strings.Builder
	b.WriteString("# Project progress\n\n" + generatedNote + "\n")
	done, total := t.Progress("")
	fmt.Fprintf(&b, "**Overall: %d of %d items done (%d%%).**\n\n", done, total, percent(done, total))
	b.WriteString("Status is changed only with the `track` command; see `tracking/README.md`.\n\n")
	if last := t.lastChanged(); last != nil {
		fmt.Fprintf(&b, "Last change: %s — **%s** %s is `%s`", last.Updated, last.ID, mdText(last.Title), last.Status)
		if last.Note != "" {
			fmt.Fprintf(&b, " — %s", mdText(last.Note))
		}
		b.WriteString("\n\n")
	}

	// Where every item is in the pipeline. Done alone hides work in flight.
	b.WriteString("## Phases\n\n")
	b.WriteString("Each column counts items at that pipeline stage. Cancelled items are not counted in Total.\n\n")
	b.WriteString("| Phase | Title | Todo | Spec | Building | QA | Review | Done | Blocked | Total | % done | Cancelled | State |\n")
	b.WriteString("|---|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---|\n")
	for _, p := range t.Children("") {
		d, n := t.Progress(p.ID)
		c := t.stageCounts(p.ID)
		fmt.Fprintf(&b, "| [%s](phases/%s.md) | %s | %d | %d | %d | %d | %d | %d | %d | %d | %d%% | %d | %s |\n",
			p.ID, p.ID, mdText(p.Title), c[Todo], c[Spec], c[Building], c[QA], c[Review], c[Done], c[Blocked],
			n, percent(d, n), c[Cancelled], t.state(p.ID))
	}
	all := t.stageCounts("")
	fmt.Fprintf(&b, "| | **All** | %d | %d | %d | %d | %d | %d | %d | %d | %d%% | %d | |\n",
		all[Todo], all[Spec], all[Building], all[QA], all[Review], all[Done], all[Blocked], total, percent(done, total), all[Cancelled])

	// Everything that has started and is not finished, so the page shows what
	// the swarm is doing right now.
	b.WriteString("\n## In flight\n\n")
	inFlight := 0
	for _, stage := range []string{Blocked, Review, QA, Building, Spec} {
		for _, it := range t.Leaves("") {
			if it.Status != stage {
				continue
			}
			if inFlight == 0 {
				b.WriteString("| Item | Title | Stage | Owner | Model | QA round | Since | Note |\n|---|---|---|---|---|---:|---|---|\n")
			}
			inFlight++
			note := it.Note
			if len(it.BlockedBy) > 0 {
				note = strings.TrimSpace("blocked by " + strings.Join(it.BlockedBy, ", ") + ". " + note)
			}
			fmt.Fprintf(&b, "| **%s** | %s | %s | %s | %s | %d | %s | %s |\n",
				it.ID, cell(it.Title), it.Status, cell(it.Owner), cell(it.Model), it.QARound, it.Updated, cell(note))
		}
	}
	if inFlight == 0 {
		b.WriteString("Nothing is in flight.\n")
	}
	files["TRACKING.md"] = b.String()

	for _, p := range t.Children("") {
		var pb strings.Builder
		d, n := t.Progress(p.ID)
		fmt.Fprintf(&pb, "# %s — %s\n\n%s\n", p.ID, mdText(p.Title), generatedNote)
		fmt.Fprintf(&pb, "**%d of %d items done (%d%%)%s — %s.**", d, n, percent(d, n), cancelledNote(t.CancelledCount(p.ID)), t.state(p.ID))
		if p.Section != "" {
			fmt.Fprintf(&pb, " Plan section: %s.", mdText(p.Section))
		}
		pb.WriteString("\n\n")
		c := t.stageCounts(p.ID)
		pb.WriteString("| Todo | Spec | Building | QA | Review | Done | Blocked |\n|---:|---:|---:|---:|---:|---:|---:|\n")
		fmt.Fprintf(&pb, "| %d | %d | %d | %d | %d | %d | %d |\n\n", c[Todo], c[Spec], c[Building], c[QA], c[Review], c[Done], c[Blocked])
		if last := t.lastChangedIn(p.ID); last != nil {
			fmt.Fprintf(&pb, "Last change: %s — **%s** is `%s`", last.Updated, last.ID, last.Status)
			if last.Note != "" {
				fmt.Fprintf(&pb, " — %s", mdText(last.Note))
			}
			pb.WriteString("\n\n")
		}
		if t.IsLeaf(p.ID) {
			pb.WriteString(leafLine(p) + "\n")
		} else {
			for _, c := range t.Children(p.ID) {
				t.writeNode(&pb, c, 0)
			}
		}
		files[filepath.Join("phases", p.ID+".md")] = pb.String()
	}
	return files
}

// WriteGenerated writes the checklist files and removes phase files that no
// longer correspond to a phase.
func (t *Tracker) WriteGenerated(dir string) error {
	files := t.Generate()
	if err := os.MkdirAll(filepath.Join(dir, "phases"), 0o755); err != nil {
		return err
	}
	for rel, content := range files {
		if err := writeAtomic(filepath.Join(dir, rel), []byte(content)); err != nil {
			return err
		}
	}
	stale, err := stalePhaseFiles(dir, files)
	if err != nil {
		return err
	}
	for _, rel := range stale {
		if err := os.Remove(filepath.Join(dir, rel)); err != nil {
			return err
		}
	}
	return nil
}

// CheckGenerated returns the relative paths of checklist files that are
// missing, out of date or left over. An empty result means all are current.
func (t *Tracker) CheckGenerated(dir string) ([]string, error) {
	files := t.Generate()
	var drift []string
	for rel, want := range files {
		got, err := os.ReadFile(filepath.Join(dir, rel))
		if err != nil && !os.IsNotExist(err) {
			return nil, err
		}
		if string(got) != want {
			drift = append(drift, rel)
		}
	}
	stale, err := stalePhaseFiles(dir, files)
	if err != nil {
		return nil, err
	}
	drift = append(drift, stale...)
	sort.Strings(drift)
	return drift, nil
}

func stalePhaseFiles(dir string, files map[string]string) ([]string, error) {
	entries, err := os.ReadDir(filepath.Join(dir, "phases"))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var stale []string
	for _, e := range entries {
		rel := filepath.Join("phases", e.Name())
		if _, ok := files[rel]; !ok && strings.HasSuffix(e.Name(), ".md") {
			stale = append(stale, rel)
		}
	}
	return stale, nil
}
