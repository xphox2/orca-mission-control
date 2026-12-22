package fake

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/xphox2/orca-mission-control/internal/model"
)

// rolesDoc is the shape of roles.json, used to check that every role the fake
// data uses is a real seat on the org chart.
type rolesDoc struct {
	Departments []model.Department `json:"departments"`
}

func loadRoles(t *testing.T) rolesDoc {
	t.Helper()
	raw, err := os.ReadFile("../../defaults/roles.unreal.json")
	if err != nil {
		t.Fatalf("reading roles.unreal.json: %v", err)
	}
	var doc rolesDoc
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("parsing roles.unreal.json: %v", err)
	}
	return doc
}

func knownTypes() map[string]bool {
	return map[string]bool{
		model.EvAgentStart: true, model.EvAgentState: true, model.EvAgentOutput: true,
		model.EvAgentDone: true, model.EvQuestion: true, model.EvAnswered: true,
		model.EvNote: true, model.EvBuild: true, model.EvReview: true,
		model.EvEditorLock: true, model.EvEditorFree: true, model.EvSpend: true,
	}
}

func knownStates() map[string]bool {
	return map[string]bool{
		model.StateIdle: true, model.StateWorking: true, model.StateWaiting: true,
		model.StateBlocked: true, model.StateReviewing: true, model.StateDone: true,
		model.StateFailed: true,
	}
}

func knownLevels() map[string]bool {
	return map[string]bool{
		model.LevelInfo: true, model.LevelPass: true, model.LevelWarn: true, model.LevelFail: true,
	}
}

func TestEventsDeterministic(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	a := Events(now, 1)
	b := Events(now, 1)
	if !reflect.DeepEqual(a, b) {
		t.Fatal("Events is not deterministic for the same now and seed")
	}
	if len(a) == 0 {
		t.Fatal("Events returned no events")
	}

	// Times are anchored to now: moving now by a delta moves every event by
	// the same delta, which proves they are spread backwards from now.
	shifted := Events(now.Add(2*time.Hour), 1)
	if len(shifted) != len(a) {
		t.Fatalf("event count changed with now: %d vs %d", len(shifted), len(a))
	}
	for i := range a {
		if !shifted[i].Time.Equal(a[i].Time.Add(2 * time.Hour)) {
			t.Errorf("event %d: time does not follow now: %s vs %s", i, shifted[i].Time, a[i].Time)
		}
	}
}

func TestEventsValid(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	types, states, levels := knownTypes(), knownStates(), knownLevels()
	doc := loadRoles(t)

	roleKnown := map[string]bool{}
	for _, d := range doc.Departments {
		for _, r := range d.Roles {
			roleKnown[r.ID] = true
		}
	}

	for _, seed := range []int64{0, 1, 2, 3, -5, 42, 999} {
		events := Events(now, seed)
		if len(events) == 0 {
			t.Fatalf("seed %d: no events", seed)
		}
		if len(events) > model.FeedLimit {
			t.Errorf("seed %d: %d events exceed FeedLimit %d", seed, len(events), model.FeedLimit)
		}

		started := map[string]bool{}
		for i, e := range events {
			if i > 0 && e.Time.Before(events[i-1].Time) {
				t.Errorf("seed %d: event %d (%s) is out of time order", seed, i, e.Type)
			}
			if e.Time.After(now) {
				t.Errorf("seed %d: event %d (%s) is in the future", seed, i, e.Type)
			}
			if e.Time.Before(now.Add(-48 * time.Minute)) {
				t.Errorf("seed %d: event %d (%s) is older than 48 minutes", seed, i, e.Type)
			}
			if !types[e.Type] {
				t.Errorf("seed %d: event %d has unknown type %q", seed, i, e.Type)
			}
			if e.State != "" && !states[e.State] {
				t.Errorf("seed %d: event %d has unknown state %q", seed, i, e.State)
			}
			if e.Level != "" && !levels[e.Level] {
				t.Errorf("seed %d: event %d has unknown level %q", seed, i, e.Level)
			}
			if e.Agent != nil && e.Agent.ID == "" {
				t.Errorf("seed %d: event %d (%s) has an agent without an ID", seed, i, e.Type)
			}
			switch e.Type {
			case model.EvAgentStart:
				if e.Agent == nil {
					t.Errorf("seed %d: event %d: agent.start without an agent", seed, i)
					continue
				}
				if e.Agent.ID == "" || e.Agent.Role == "" || e.Agent.Model == "" || e.Agent.Title == "" {
					t.Errorf("seed %d: event %d: agent.start needs id, role, model and title: %+v", seed, i, e.Agent)
				}
				if !roleKnown[e.Agent.Role] {
					t.Errorf("seed %d: event %d: role %q is not in roles.json", seed, i, e.Agent.Role)
				}
				if started[e.Agent.ID] {
					t.Errorf("seed %d: agent %q starts twice", seed, e.Agent.ID)
				}
				started[e.Agent.ID] = true
			case model.EvSpend:
				if e.Tokens <= 0 {
					t.Errorf("seed %d: event %d: spend without tokens", seed, i)
				}
			case model.EvAgentDone:
				if e.State != model.StateDone && e.State != model.StateFailed {
					t.Errorf("seed %d: event %d: agent.done must be done or failed, got %q", seed, i, e.State)
				}
			}
		}
	}
}

func TestEventsCoverage(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	events := Events(now, 1)
	doc := loadRoles(t)

	deptOfRole := map[string]string{}
	for _, d := range doc.Departments {
		for _, r := range d.Roles {
			deptOfRole[r.ID] = d.ID
		}
	}

	counts := map[string]int{}
	var failBuild, passBuild *model.Event
	var question, lock *model.Event
	doneItem := ""
	startedAgents := map[string]*model.AgentRef{}
	finalState := map[string]string{}
	finalTokens := map[string]int{}
	finalModel := map[string]string{}

	for _, e := range events {
		counts[e.Type]++
		if e.Agent == nil {
			continue
		}
		switch e.Type {
		case model.EvAgentStart:
			startedAgents[e.Agent.ID] = e.Agent
		case model.EvBuild:
			if e.Level == model.LevelFail && failBuild == nil {
				failBuild = &e
			}
			if e.Level == model.LevelPass && passBuild == nil {
				passBuild = &e
			}
		case model.EvQuestion:
			question = &e
		case model.EvEditorLock:
			lock = &e
		case model.EvAgentDone:
			if e.State == model.StateDone {
				doneItem = e.Agent.Item
			}
		}
		// Track the agent's journey for the final-state checks.
		switch e.Type {
		case model.EvAgentStart:
			finalState[e.Agent.ID] = model.StateWorking
			finalModel[e.Agent.ID] = e.Agent.Model
		case model.EvAgentState:
			finalState[e.Agent.ID] = e.State
		case model.EvAgentDone:
			finalState[e.Agent.ID] = e.State
		case model.EvSpend:
			finalTokens[e.Agent.ID] += e.Tokens
		}
	}

	// Every department must have at least one agent starting.
	deptSeen := map[string]bool{}
	for _, a := range startedAgents {
		if d, ok := deptOfRole[a.Role]; ok {
			deptSeen[d] = true
		}
	}
	for _, d := range doc.Departments {
		if !deptSeen[d.ID] {
			t.Errorf("no agent starts for department %q", d.ID)
		}
	}

	if counts[model.EvAgentOutput] < 5 {
		t.Errorf("only %d output lines, want at least 5", counts[model.EvAgentOutput])
	}
	if failBuild == nil || passBuild == nil {
		t.Fatal("the QA loop needs a failed build and a passed build")
	}
	if passBuild.Time.Before(failBuild.Time) {
		t.Error("the passed build must come after the failed one")
	}
	if doneItem == "" || doneItem != failBuild.Ref {
		t.Errorf("the done agent's item %q does not match the failed build's ref %q", doneItem, failBuild.Ref)
	}
	if question == nil {
		t.Error("no question for the owner")
	}
	if counts[model.EvAnswered] != 0 {
		t.Error("the scripted question must stay unanswered so attention shows it")
	}
	if lock == nil {
		t.Error("no editor lock")
	}
	if counts[model.EvReview] < 2 {
		t.Errorf("only %d reviews, want at least 2", counts[model.EvReview])
	}
	if counts[model.EvSpend] == 0 {
		t.Error("no spend events")
	}

	// The compute panel needs a working agent on a local/* model with tokens.
	slots := 0
	for id, state := range finalState {
		if state != model.StateWorking || finalTokens[id] == 0 {
			continue
		}
		if len(finalModel[id]) >= len("local/") && finalModel[id][:len("local/")] == "local/" {
			slots++
		}
	}
	if slots == 0 {
		t.Error("no working local/* agent carries spend tokens (the compute slots and context meters would be empty)")
	}

	// Attention needs a recent failure and a blocked agent.
	failed := 0
	blocked := 0
	for _, state := range finalState {
		if state == model.StateFailed {
			failed++
		}
		if state == model.StateBlocked {
			blocked++
		}
	}
	if failed == 0 {
		t.Error("no failed agent for the attention strip")
	}
	if blocked == 0 {
		t.Error("no blocked agent for the attention strip")
	}
}

func TestEventsAgentRefsAreConsistent(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	events := Events(now, 2)

	started := map[string]bool{}
	for _, e := range events {
		if e.Type == model.EvAgentStart && e.Agent != nil {
			started[e.Agent.ID] = true
		}
	}
	for i, e := range events {
		if e.Agent == nil {
			continue
		}
		if e.Type == model.EvAgentStart {
			continue
		}
		if !started[e.Agent.ID] {
			t.Errorf("event %d (%s) refers to agent %q before it started", i, e.Type, e.Agent.ID)
		}
	}
}
