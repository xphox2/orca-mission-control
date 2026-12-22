package store

import (
	"fmt"
	"testing"
	"time"

	"github.com/xphox2/orca-mission-control/internal/model"
)

// A long-running server must not grow without limit. The events it keeps, the
// keys it remembers to reject a re-delivered log and the questions it waits
// for are all bounded.
func TestStoreMemoryIsBounded(t *testing.T) {
	s := testStore()
	const total = maxRetainedEvents + 500

	// Deliver the events in batches, the way the events collector does.
	for batch := 0; batch < total/100; batch++ {
		var events []model.Event
		for i := 0; i < 100; i++ {
			n := batch*100 + i
			events = append(events, model.Event{
				ID: fmt.Sprintf("e%06d", n), Time: t0.Add(time.Duration(n) * time.Second),
				Type: model.EvNote, Text: fmt.Sprintf("line %d", n),
			})
		}
		s.Apply(model.Patch{Source: "events", Events: events}, nil, time.Second, t0)
	}

	if len(s.events) > maxRetainedEvents {
		t.Fatalf("retained %d events, want at most %d", len(s.events), maxRetainedEvents)
	}
	if s.seen.len() > maxSeenIDs {
		t.Fatalf("remembered %d event keys, want at most %d", s.seen.len(), maxSeenIDs)
	}
	if len(s.questions) > maxQuestions {
		t.Fatalf("kept %d questions, want at most %d", len(s.questions), maxQuestions)
	}

	// The feed is still full and still newest first.
	snap := s.Snapshot(t0)
	if len(snap.Feed) != model.FeedLimit {
		t.Fatalf("feed = %d events, want %d", len(snap.Feed), model.FeedLimit)
	}
	if snap.Feed[0].ID != fmt.Sprintf("e%06d", total-1) {
		t.Fatalf("feed head = %s, want the newest event", snap.Feed[0].ID)
	}
}

// The reviews and the build line are kept apart from the event window, so
// they survive a long run.
func TestStoreKeepsReviewsAndBuildBeyondTheEventWindow(t *testing.T) {
	s := testStore()
	s.Apply(model.Patch{Source: "events", Events: []model.Event{
		{ID: "r1", Time: t0, Type: model.EvReview, Text: "first review"},
		{ID: "b1", Time: t0, Type: model.EvBuild, Level: model.LevelFail, Text: "build broke"},
	}}, nil, time.Second, t0)

	for batch := 0; batch < (maxRetainedEvents+100)/100; batch++ {
		var events []model.Event
		for i := 0; i < 100; i++ {
			n := batch*100 + i
			events = append(events, model.Event{
				ID: fmt.Sprintf("e%06d", n), Time: t0.Add(time.Duration(n+1) * time.Second),
				Type: model.EvNote, Text: fmt.Sprintf("line %d", n),
			})
		}
		s.Apply(model.Patch{Source: "events", Events: events}, nil, time.Second, t0)
	}

	snap := s.Snapshot(t0)
	if len(snap.Pipeline.Reviews) != 1 || snap.Pipeline.Reviews[0] != "first review" {
		t.Fatalf("reviews = %v, want the one review", snap.Pipeline.Reviews)
	}
	if snap.Pipeline.LastBuild != "build broke" || snap.Pipeline.BuildLevel != model.LevelFail {
		t.Fatalf("build = %q/%q, want the one build", snap.Pipeline.LastBuild, snap.Pipeline.BuildLevel)
	}
	if len(attentionOf(snap.Attention, "build")) != 1 {
		t.Fatalf("the failed build no longer raises attention: %+v", snap.Attention)
	}
}

// An event without an ID — a line written by hand — must not be applied twice
// when the log is delivered again.
func TestEventWithoutIDIsNotAppliedTwice(t *testing.T) {
	s := testStore()
	ev := model.Event{Time: t0, Type: model.EvNote, Text: "written by hand"}
	if !s.Apply(model.Patch{Source: "events", Events: []model.Event{ev}}, nil, time.Second, t0) {
		t.Fatal("the first delivery must change the snapshot")
	}
	if s.Apply(model.Patch{Source: "events", Events: []model.Event{ev}}, nil, time.Second, t0) {
		t.Fatal("the re-delivered event must not change the snapshot")
	}
	snap := s.Snapshot(t0)
	if len(snap.Feed) != 1 {
		t.Fatalf("feed = %d events, want 1", len(snap.Feed))
	}

	// A different event with the same text is still a new event.
	other := model.Event{Time: t0.Add(time.Second), Type: model.EvNote, Text: "written by hand"}
	if !s.Apply(model.Patch{Source: "events", Events: []model.Event{other}}, nil, time.Second, t0) {
		t.Fatal("a different event must change the snapshot")
	}
	snap = s.Snapshot(t0)
	if len(snap.Feed) != 2 {
		t.Fatalf("feed = %d events, want 2", len(snap.Feed))
	}
}

// A question stays in the attention list until it is answered, however many
// events come in between.
func TestQuestionStaysAskedAcrossManyEvents(t *testing.T) {
	s := testStore()
	s.Apply(model.Patch{Source: "events", Events: []model.Event{
		{ID: "q1", Time: t0, Type: model.EvQuestion, Text: "Which database?"},
	}}, nil, time.Second, t0)

	for batch := 0; batch < (maxRetainedEvents+100)/100; batch++ {
		var events []model.Event
		for i := 0; i < 100; i++ {
			n := batch*100 + i
			events = append(events, model.Event{
				ID: fmt.Sprintf("e%06d", n), Time: t0.Add(time.Duration(n+1) * time.Second),
				Type: model.EvNote, Text: fmt.Sprintf("line %d", n),
			})
		}
		s.Apply(model.Patch{Source: "events", Events: events}, nil, time.Second, t0)
	}

	snap := s.Snapshot(t0)
	q := attentionOf(snap.Attention, "question")
	if len(q) != 1 || q[0].Text != "Which database?" {
		t.Fatalf("question attention = %+v, want the one question", q)
	}

	// Answering it clears the attention entry.
	s.Apply(model.Patch{Source: "events", Events: []model.Event{
		{ID: "a1", Time: t0.Add(time.Hour), Type: model.EvAnswered, Ref: "q1"},
	}}, nil, time.Second, t0)
	snap = s.Snapshot(t0)
	if len(attentionOf(snap.Attention, "question")) != 0 {
		t.Fatalf("the answered question still needs attention: %+v", snap.Attention)
	}
}

// The idSet forgets the oldest entries when it is full, so it cannot grow
// without limit.
func TestListedScopesAreBounded(t *testing.T) {
	s := testStore()
	list := func(i int, p model.Patch) {
		p.Source, p.Orca = "orca", []model.OrcaWorker{}
		s.Apply(p, nil, 5*time.Second, t0.Add(time.Duration(i)*time.Second))
	}
	run := func(name string) model.Patch { return model.Patch{OrcaScope: "bound", OrcaScopeRun: name} }
	for i := 0; i < 3*maxScopes; i++ {
		list(i, run("kept")) // in use all along: never the oldest
		list(i, run(fmt.Sprint("r", i)))
	}
	if n := s.listed.len(); n > maxScopes {
		t.Errorf("%d scopes are remembered, want at most %d", n, maxScopes)
	}
	if !s.listed.has(scopeKey(run("kept"))) || s.listed.has(scopeKey(run("r0"))) {
		t.Error("the scope in use was forgotten, or the oldest was kept")
	}
	// A listing of every run covers every other one, so it is never forgotten.
	list(0, model.Patch{OrcaAll: true, OrcaScope: "all"})
	for i := 0; i < 3*maxScopes; i++ {
		list(i, run(fmt.Sprint("s", i)))
	}
	if !s.listed.has(scopeAll) || s.listed.len() > maxScopes {
		t.Errorf("after a listing of every run: %d scopes, all = %v", s.listed.len(), s.listed.has(scopeAll))
	}
}

func TestIDSetIsBounded(t *testing.T) {
	set := newIDSet(3)
	for _, id := range []string{"a", "b", "c"} {
		set.add(id)
	}
	if set.len() != 3 {
		t.Fatalf("len = %d, want 3", set.len())
	}
	set.add("d")
	if set.len() != 3 {
		t.Fatalf("len = %d, want 3", set.len())
	}
	if set.has("a") {
		t.Fatal("the oldest entry was not forgotten")
	}
	for _, id := range []string{"b", "c", "d"} {
		if !set.has(id) {
			t.Errorf("%s was forgotten too early", id)
		}
	}
	set.add("b") // already there: the set must not grow
	if set.len() != 3 {
		t.Fatalf("len = %d, want 3", set.len())
	}
}
