// Package fake produces believable Mission Control data without any live
// agents, for demos and tests.
package fake

import (
	"math/rand"
	"time"

	"github.com/xphox2/orca-mission-control/internal/model"
)

// Events returns a scripted sequence of events that exercises every view:
// agents starting in each department, output lines, a QA loop with a failed
// build and a fix, a question for the owner, an editor lock, reviews and spend.
// Times are spread backwards from now and the same seed gives the same result.
//
// The script tells one story: a batch starts, workers across all four
// departments pick up tracker items, one worker's QA loop fails a build and
// fixes it, one worker fails, one blocks on the owner, a question waits for
// the owner, the Unreal editor is locked by the executive, and spend
// estimates accrue per model. Event IDs are left empty so eventlog.Append
// fills them; times are anchored to now and are always in the past.
func Events(now time.Time, seed int64) []model.Event {
	rng := rand.New(rand.NewSource(seed))
	pick := func(alts ...string) string { return alts[rng.Intn(len(alts))] }
	at := func(d time.Duration) time.Time { return now.UTC().Add(-d) }

	// The cast. IDs are stable so demos and tests can look agents up; roles
	// are Role.IDs from roles.json; items are made up.
	type actor struct {
		id, role, modelID, item, title string
	}
	ref := func(a actor) *model.AgentRef {
		return &model.AgentRef{ID: a.id, Role: a.role, Model: a.modelID, Item: a.item, Title: a.title}
	}

	const (
		localModel = "local/coder-32b"
		qaModel    = "qa/reviewer-flash"
		leadModel  = "lead/architect"
	)

	leadA := actor{id: "fx-lead", role: "executive", modelID: leadModel, item: "T-0", title: "First level batch - specs and final review"}
	pmA := actor{id: "fx-pm", role: "pm", modelID: leadModel, item: "T-0", title: "Batch sequencing and event feed"}
	eng1 := actor{id: "fx-eng1", role: "eng-tools", modelID: localModel, item: "T-1", title: "Sound volume slider"}
	eng2 := actor{id: "fx-eng2", role: "eng-gameplay", modelID: localModel, item: "T-4", title: "Double jump"}
	eng3 := actor{id: "fx-eng3", role: "eng-world", modelID: localModel, item: "T-6", title: "Moving platforms"}
	badA := actor{id: "fx-bad", role: "eng-data", modelID: localModel, item: "T-5", title: "Level table import"}
	blkA := actor{id: "fx-blk", role: "eng-ui", modelID: localModel, item: "T-3", title: "Score display"}
	qa1A := actor{id: "fx-qa1", role: "qa-lead", modelID: qaModel, item: "T-1", title: "Reviewing the volume slider"}
	qa2A := actor{id: "fx-qa2", role: "qa-build", modelID: qaModel, item: "T-8", title: "Build and test runner"}
	gfx1A := actor{id: "fx-gfx1", role: "gfx-scout", modelID: localModel, item: "T-7", title: "Candidate sky packs"}

	const prURL = "https://github.com/example/game-project/pull/42"

	return []model.Event{
		// The batch starts.
		{Time: at(46 * time.Minute), Type: model.EvNote, Agent: ref(pmA), Level: model.LevelInfo,
			Text: "Batch 1 started: first level, items T-1 through T-8"},
		{Time: at(45 * time.Minute), Type: model.EvAgentStart, Agent: ref(leadA), State: model.StateWorking},
		{Time: at(44 * time.Minute), Type: model.EvAgentStart, Agent: ref(pmA), State: model.StateWorking},

		// Workers pick up items in every department.
		{Time: at(40 * time.Minute), Type: model.EvAgentStart, Agent: ref(eng1), State: model.StateWorking},
		{Time: at(39 * time.Minute), Type: model.EvAgentStart, Agent: ref(eng2), State: model.StateWorking},
		{Time: at(38 * time.Minute), Type: model.EvAgentStart, Agent: ref(qa1A), State: model.StateWorking},
		{Time: at(37 * time.Minute), Type: model.EvAgentStart, Agent: ref(qa2A), State: model.StateWorking},
		{Time: at(36 * time.Minute), Type: model.EvAgentStart, Agent: ref(gfx1A), State: model.StateWorking},
		{Time: at(35 * time.Minute), Type: model.EvAgentStart, Agent: ref(eng3), State: model.StateWorking},

		// Early output lines.
		{Time: at(33 * time.Minute), Type: model.EvAgentOutput, Agent: ref(eng1),
			Text: pick("settings file written and read back",
				"settings survive a restart",
				"settings saved, defaults restored on request")},
		{Time: at(31 * time.Minute), Type: model.EvAgentOutput, Agent: ref(eng2),
			Text: pick("jump height matches the design value",
				"second jump works, landing checked",
				"jump input buffered, landing checked")},
		{Time: at(30 * time.Minute), Type: model.EvAgentStart, Agent: ref(badA), State: model.StateWorking},

		// The QA loop: a failed build, a fix, a passed build.
		{Time: at(28 * time.Minute), Type: model.EvAgentOutput, Agent: ref(eng1),
			Text: pick("build clean; writing settings tests",
				"no warnings locally; drafting the settings tests",
				"build clean; settings tests in progress")},
		{Time: at(27 * time.Minute), Type: model.EvBuild, Agent: ref(qa2A), Level: model.LevelFail, Ref: "T-1",
			Text: "build T-1: failed - unused variable (2 warnings as errors)"},
		{Time: at(25 * time.Minute), Type: model.EvAgentOutput, Agent: ref(badA),
			Text: "reading the level table, one row per level"},
		{Time: at(24 * time.Minute), Type: model.EvAgentOutput, Agent: ref(eng1),
			Text: "fixed the warnings; re-running the build and the tests"},
		{Time: at(22 * time.Minute), Type: model.EvBuild, Agent: ref(qa2A), Level: model.LevelPass, Ref: "T-1",
			Text: "build T-1: no warnings, all tests pass"},
		{Time: at(21 * time.Minute), Type: model.EvAgentStart, Agent: ref(blkA), State: model.StateWorking},

		// One worker fails; the failure must surface in attention within 30 min.
		{Time: at(20 * time.Minute), Type: model.EvAgentDone, Agent: ref(badA), State: model.StateFailed,
			Text: "import failed: duplicate row name - giving up"},

		// The review side of the loop: changes required, then approval.
		{Time: at(18 * time.Minute), Type: model.EvAgentState, Agent: ref(qa1A), State: model.StateReviewing,
			Text: "re-reviewing T-1 after the fix"},
		{Time: at(16 * time.Minute), Type: model.EvReview, Agent: ref(qa1A), Level: model.LevelWarn, Ref: prURL,
			Text: pick("Reviewer: CHANGES REQUIRED - a damaged settings file is not reported",
				"Reviewer: CHANGES REQUIRED - a damaged settings file stops the start")},
		{Time: at(15 * time.Minute), Type: model.EvAgentOutput, Agent: ref(eng1),
			Text: "a damaged settings file now falls back to the defaults; test added"},
		{Time: at(14 * time.Minute), Type: model.EvReview, Agent: ref(qa1A), Level: model.LevelPass, Ref: prURL,
			Text: pick("Both reviewers: APPROVE - no issues",
				"Both reviewers: APPROVE - fixes verified")},

		// The loop closes; spend accrues.
		{Time: at(13 * time.Minute), Type: model.EvSpend, Agent: ref(eng1), Tokens: 184_000,
			Text: pick("session estimate", "estimated session cost", "spend check")},
		{Time: at(12 * time.Minute), Type: model.EvAgentDone, Agent: ref(eng1), State: model.StateDone,
			Text: "T-1 complete: the volume slider works and keeps its value"},

		// The editor lock and a question for the owner.
		{Time: at(11 * time.Minute), Type: model.EvEditorLock, Agent: ref(leadA),
			Text: "Unreal editor: lighting pass on the first level"},
		{Time: at(10 * time.Minute), Type: model.EvSpend, Agent: ref(qa1A), Tokens: 96_000,
			Text: pick("session estimate", "estimated session cost", "spend check")},
		{Time: at(9 * time.Minute), Type: model.EvQuestion, Agent: ref(pmA), Level: model.LevelWarn,
			Text: "Which of the two sky packs should we use?"},

		// One worker blocks on the owner.
		{Time: at(8 * time.Minute), Type: model.EvAgentState, Agent: ref(blkA), State: model.StateBlocked,
			Text: "blocked on owner: a timer next to the score"},

		// Steady state: more spend, output, and a closing note.
		{Time: at(7 * time.Minute), Type: model.EvSpend, Agent: ref(eng2), Tokens: 152_000,
			Text: pick("session estimate", "estimated session cost", "spend check")},
		{Time: at(6 * time.Minute), Type: model.EvAgentOutput, Agent: ref(eng3),
			Text: "platforms follow their path and loop"},
		{Time: at(5 * time.Minute), Type: model.EvAgentOutput, Agent: ref(qa2A),
			Text: "test run: 0 failures"},
		{Time: at(4 * time.Minute), Type: model.EvSpend, Agent: ref(gfx1A), Tokens: 128_000,
			Text: pick("session estimate", "estimated session cost", "spend check")},
		{Time: at(3 * time.Minute), Type: model.EvNote, Agent: ref(leadA), Level: model.LevelInfo,
			Text: "QA loop on T-1 closed: fail, fix, pass, approve"},
		{Time: at(2 * time.Minute), Type: model.EvSpend, Agent: ref(eng3), Tokens: 141_000,
			Text: pick("session estimate", "estimated session cost", "spend check")},
		{Time: at(90 * time.Second), Type: model.EvAgentOutput, Agent: ref(gfx1A),
			Text: "compared 3 packs; sizes noted"},
		{Time: at(60 * time.Second), Type: model.EvNote, Agent: ref(leadA), Level: model.LevelInfo,
			Text: pick("Batch on track; one question waits on the owner",
				"Batch on track: QA loop closed, one question open")},
	}
}
