// Package model defines the data contract of Mission Control: the events
// agents write, and the Snapshot the server sends to the browser.
//
// This file is the contract between the collectors, the store and the pages:
// a change here is a change of what GET /api/state answers.
package model

import "time"

// ---- Events (one JSON object per line in the event log) --------------------

// Event types written to the event log.
const (
	EvAgentStart  = "agent.start"  // an agent was dispatched; Agent is filled in
	EvAgentState  = "agent.state"  // an agent changed state; Agent.ID and State set
	EvAgentOutput = "agent.output" // one line of an agent's output, in Text
	EvAgentDone   = "agent.done"   // an agent finished; State is done or failed
	EvQuestion    = "question"     // something is waiting on the owner
	EvAnswered    = "answered"     // a question (Ref = its event ID) was answered
	EvNote        = "note"         // free-form status line from the PM or the lead
	EvBuild       = "build"        // a build or test run; Level says pass or fail
	EvReview      = "review"       // a review verdict
	EvEditorLock  = "editor.lock"  // Agent.ID took the Unreal editor lock
	EvEditorFree  = "editor.free"  // the editor lock was released
	EvSpend       = "spend"        // estimated usage; Tokens set
)

// Agent states shown on the org chart.
const (
	StateIdle      = "idle"
	StateWorking   = "working"
	StateWaiting   = "waiting"
	StateBlocked   = "blocked"
	StateReviewing = "reviewing"
	StateDone      = "done"
	StateFailed    = "failed"
)

// Levels for events.
const (
	LevelInfo = "info"
	LevelPass = "pass"
	LevelWarn = "warn"
	LevelFail = "fail"
)

// Event is one line of the event log.
type Event struct {
	ID     string    `json:"id"`              // unique; set by eventlog.Append when empty
	Time   time.Time `json:"time"`            // set by eventlog.Append when zero
	Type   string    `json:"type"`            // one of the Ev* constants
	Agent  *AgentRef `json:"agent,omitempty"` // who this is about
	State  string    `json:"state,omitempty"` // one of the State* constants
	Level  string    `json:"level,omitempty"` // one of the Level* constants
	Text   string    `json:"text,omitempty"`  // human-readable line
	Ref    string    `json:"ref,omitempty"`   // related event ID, PR URL or tracker item
	Tokens int       `json:"tokens,omitempty"`
}

// AgentRef identifies an agent in an event. ID is the Orca dispatch ID for a
// worker, or a stable name such as "lead" for the main session.
type AgentRef struct {
	ID    string `json:"id"`
	Role  string `json:"role,omitempty"`  // a Role.ID from roles.json
	Model string `json:"model,omitempty"` // e.g. local/coder-32b
	Item  string `json:"item,omitempty"`  // tracker item ID, e.g. P0.1.2
	Title string `json:"title,omitempty"` // short task title
}

// ---- Snapshot (what GET /api/state and the SSE stream deliver) -------------

// ProjectInfo describes the active project so the browser UI adapts its title,
// visual theme, workstation label, and compute rack label cleanly across repos.
type ProjectInfo struct {
	Name                 string   `json:"name,omitempty"`
	Theme                string   `json:"theme,omitempty"`
	EditorHost           string   `json:"editorHost,omitempty"`
	ComputeName          string   `json:"computeName,omitempty"`
	ComputeSlots         int      `json:"computeSlots,omitempty"`
	ComputeBudget        int      `json:"computeBudget,omitempty"`
	ComputeStatus        string   `json:"computeStatus,omitempty"` // ComputeStatusOn, ComputeStatusOff or ComputeStatusNone
	ComputeModelPrefixes []string `json:"computeModelPrefixes"`
}

// Where the mode and the model of the compute rack come from.
const (
	ComputeStatusOn   = "on"   // the status command of the project
	ComputeStatusOff  = "off"  // nowhere: the command is switched off
	ComputeStatusNone = "none" // nowhere: no command is configured
)

// Snapshot is the complete state shown by the dashboard. The server rebuilds
// and sends the whole snapshot whenever anything changes; the browser renders
// from it and keeps no state of its own.
type Snapshot struct {
	GeneratedAt time.Time      `json:"generatedAt"`
	Project     ProjectInfo    `json:"project"`
	Sources     []SourceStatus `json:"sources"`
	Departments []Department   `json:"departments"`
	Agents      []Agent        `json:"agents"`
	Tracker     TrackerView    `json:"tracker"`
	Feed        []Event        `json:"feed"` // newest first, at most FeedLimit
	Pipeline    PipelineView   `json:"pipeline"`
	Compute     ComputeView    `json:"compute"`
	EditorLock  *EditorLock    `json:"editorLock"` // null when free
	// CommandletLock is the holder of the lock for headless runs (builds,
	// tests, bakes); null when free.
	CommandletLock *EditorLock `json:"commandletLock"`
	Attention      []Attention `json:"attention"`
	// Finished counts the jobs that ended in the last hour. The feed carries
	// only its newest lines, so the browser cannot count them itself.
	Finished FinishedCount `json:"finishedLastHour"`
	Spend    []SpendRow    `json:"spend"`
}

// FinishedCount is a number of jobs that ended, by how they ended.
type FinishedCount struct {
	Done   int `json:"done"`
	Failed int `json:"failed"`
}

// FeedLimit is the most feed events a snapshot carries.
const FeedLimit = 300

// SourceStatus says how fresh one data source is.
type SourceStatus struct {
	Name     string    `json:"name"` // orca, compute, events, tracker, git
	LastOK   time.Time `json:"lastOk"`
	Stale    bool      `json:"stale"`              // no success within 3x its interval
	Error    string    `json:"error,omitempty"`    // last error, if the latest run failed
	Interval string    `json:"interval,omitempty"` // e.g. "5s"
	Note     string    `json:"note,omitempty"`     // what the source leaves out, e.g. "one run only"
}

// Department groups roles on the org chart.
type Department struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Roles []Role `json:"roles"`
}

// Role is one seat in the roster (roles.json). Agents lists the IDs of live or
// recently finished agents filling it.
type Role struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Lead     bool     `json:"lead,omitempty"`
	RunsOn   string   `json:"runsOn"` // the model the plan assigns
	Duty     string   `json:"duty"`
	AgentIDs []string `json:"agentIds"`
}

// Agent is one worker or session, merged from the event log and Orca.
type Agent struct {
	ID           string    `json:"id"`
	Role         string    `json:"role"` // Role.ID, or "" if unmapped
	Model        string    `json:"model"`
	ActualModel  string    `json:"actualModel,omitempty"` // model Orca reports is really running
	Item         string    `json:"item"`                  // tracker item ID
	Title        string    `json:"title"`                 // task title
	State        string    `json:"state"`
	Started      time.Time `json:"started"`
	Updated      time.Time `json:"updated"`
	LastActivity time.Time `json:"lastActivity,omitempty"` // newer of the agent's last step known to Orca and its last event
	ActivityOld  bool      `json:"activityOld,omitempty"`  // Orca could not be asked: LastActivity is the last known one
	Starting     bool      `json:"starting,omitempty"`     // on this job, but not seen at work yet
	LastOutput   string    `json:"lastOutput"`
	OrcaState    string    `json:"orcaState,omitempty"`   // Orca's own state, e.g. succeeded
	Liveness     string    `json:"liveness,omitempty"`    // Orca's liveness, e.g. exited
	Tokens       int       `json:"tokens,omitempty"`      // estimated
	Stuck        bool      `json:"stuck,omitempty"`       // not finished and not progressing
	StuckReason  string    `json:"stuckReason,omitempty"` // short reason when Stuck is true
}

// TrackerView mirrors tracking/tracker.json with computed roll-ups.
type TrackerView struct {
	Done      int            `json:"done"`
	Total     int            `json:"total"`
	Cancelled int            `json:"cancelled"`
	Phases    []TrackerNode  `json:"phases"`
	Stages    map[string]int `json:"stages"` // leaf count per status
	Ledger    []LedgerLine   `json:"ledger"` // newest first, at most 200
}

// TrackerNode is a phase, subphase or item. Leaves have Status; groups have
// Children and computed Done/Total.
type TrackerNode struct {
	ID         string        `json:"id"`
	Title      string        `json:"title"`
	Status     string        `json:"status,omitempty"`
	Owner      string        `json:"owner,omitempty"`
	Model      string        `json:"model,omitempty"`
	QARound    int           `json:"qaRound,omitempty"`
	Acceptance string        `json:"acceptance,omitempty"`
	Evidence   []string      `json:"evidence"`
	BlockedBy  []string      `json:"blockedBy"`
	Note       string        `json:"note,omitempty"`
	Updated    string        `json:"updated,omitempty"` // RFC 3339, time of the last change
	Done       int           `json:"done"`
	Total      int           `json:"total"`
	Cancelled  int           `json:"cancelled"`
	Children   []TrackerNode `json:"children"`
}

// LedgerLine is one entry of tracking/ledger.jsonl.
type LedgerLine struct {
	Time time.Time `json:"time"`
	ID   string    `json:"id"`
	From string    `json:"from"`
	To   string    `json:"to"`
	By   string    `json:"by"`
	Kind string    `json:"kind,omitempty"` // change, note or add
	Note string    `json:"note,omitempty"`
}

// PipelineView is the state of the batch branch and its pull request.
type PipelineView struct {
	Branch     string   `json:"branch"`
	Head       string   `json:"head"`    // short commit hash
	Subject    string   `json:"subject"` // last commit subject
	Dirty      int      `json:"dirty"`   // changed files in the working tree
	PRNumber   int      `json:"prNumber,omitempty"`
	PRTitle    string   `json:"prTitle,omitempty"`
	PRURL      string   `json:"prUrl,omitempty"`
	PRState    string   `json:"prState,omitempty"` // OPEN, MERGED, CLOSED
	Checks     string   `json:"checks,omitempty"`  // pass, fail, pending, none
	Reviews    []string `json:"reviews"`           // review events' text, newest first
	LastBuild  string   `json:"lastBuild,omitempty"`
	BuildLevel string   `json:"buildLevel,omitempty"`
}

// ComputeView is the state of the local compute rack that serves the local
// models. Mode and model come from the project's status command; the rest is
// counted from the workers. A project that sets no capacity has 0 as its total.
type ComputeView struct {
	Mode          string `json:"mode"`          // what the status command calls it, or "" if unknown
	Model         string `json:"model"`         // live model name
	SlotsUsed     int    `json:"slotsUsed"`     // working agents on a local model
	SlotsTotal    int    `json:"slotsTotal"`    // compute.slots of the project; 0 when not set
	ContextUsed   int    `json:"contextUsed"`   // estimated tokens, from spend events
	ContextBudget int    `json:"contextBudget"` // compute.contextBudget of the project; 0 when not set
}

// Lock names. There are two locks: one for the interactive Unreal editor and
// one for headless commandlet runs (builds, bakes, tests), which must not
// overlap each other but may run while somebody else holds the editor.
const (
	LockEditor     = "editor"
	LockCommandlet = "commandlet"
)

// EditorLock says who holds one of the locks. The lock files written by
// `mc lock` (internal/editorlock) are the source of truth; the locks
// collector reads them. A lock whose Expires has passed is free: readers
// report it as nil and the next `mc lock acquire` takes it over.
type EditorLock struct {
	Name      string    `json:"name,omitempty"`      // LockEditor or LockCommandlet
	AgentID   string    `json:"agentId"`             // the holder
	Item      string    `json:"item,omitempty"`      // tracker item the holder works on
	Since     time.Time `json:"since"`               // when it was acquired
	Heartbeat time.Time `json:"heartbeat,omitempty"` // last `mc lock beat`
	Expires   time.Time `json:"expires,omitempty"`   // Heartbeat + time-to-live
	Text      string    `json:"text,omitempty"`      // what the holder is doing
}

// LocksView is what the locks collector reports: the current holder of each
// lock, nil when free or expired.
type LocksView struct {
	Editor     *EditorLock
	Commandlet *EditorLock
}

// Attention is one thing the owner should look at.
type Attention struct {
	Level string    `json:"level"` // warn or fail
	Kind  string    `json:"kind"`  // question, blocked, build, stale, lock, agent
	Text  string    `json:"text"`
	Ref   string    `json:"ref,omitempty"`
	Since time.Time `json:"since"`
}

// SpendRow is estimated usage for one model.
type SpendRow struct {
	Model    string `json:"model"`
	Sessions int    `json:"sessions"`
	Tokens   int    `json:"tokens"`
}

// ---- Collector contract -----------------------------------------------------

// OrcaScopeMixed is the scope of a worker list whose pages name different ones.
// Such a list does not show that a worker is missing.
const OrcaScopeMixed = "mixed"

// Patch is what one collector run produces. A collector fills only the
// fields it owns and leaves the rest nil or zero; the store merges patches.
type Patch struct {
	Source  string       // collector name; must match Collector.Name
	Events  []Event      // new events since the last run (events collector)
	Orca    []OrcaWorker // full current list (orca collector)
	OrcaAll bool         // the list covers every run, so a worker missing from it is gone
	// OrcaScope is the scope Orca names for the list: "all", or "flag" or
	// "bound" for one run only; empty when it names none, so that nobody knows
	// what the list covers, and OrcaScopeMixed when its pages do not agree.
	// OrcaScopeRun is that one run, if named.
	OrcaScope    string
	OrcaScopeRun string
	// OrcaActivityError says why the terminal activity could not be read;
	// the rows have ActivityRead false then.
	OrcaActivityError string
	Compute           *ComputeView  // mode and model only (compute collector)
	Tracker           *TrackerView  // full view (tracker collector)
	Pipeline          *PipelineView // branch and PR fields (git collector)
	Locks             *LocksView    // holders of the editor and commandlet locks (locks collector)
}

// OrcaWorker is one row of `orca orchestration worker-list --json`, enriched
// with task titles from `task-list` and per-terminal activity from `worktree ps`.
type OrcaWorker struct {
	DispatchID string `json:"dispatchId"`
	TaskID     string `json:"taskId"`
	State      string `json:"state"`
	Liveness   string `json:"liveness"`
	Agent      string `json:"agent,omitempty"`    // provider/model from worker-list, e.g. "claude/claude-opus-5-6"
	Terminal   string `json:"terminal,omitempty"` // terminal handle, e.g. "term_..."
	Title      string `json:"title,omitempty"`    // joined from task-list by TaskID
	// Attention is what Orca says the worker needs, e.g. "input" (a question
	// it asked is unanswered) or "approval" (a decision gate is pending).
	Attention []string `json:"attention,omitempty"`
	// Per-terminal activity joined from `orca worktree ps --agent-wait --json`
	// by matching Terminal against worktrees[].agents[].address.
	ActivityRead         bool      `json:"-"`                              // false: not known, the fields below say nothing
	TerminalListed       bool      `json:"-"`                              // the terminal is in the activity listing, whatever that says about it
	TurnSeen             bool      `json:"-"`                              // the session has ended a turn, so it has been at work
	LastActivity         time.Time `json:"lastActivity,omitempty"`         // agents[].updatedAt: the agent's last reported step
	AgentState           string    `json:"agentState,omitempty"`           // "working" or "idle" (Orca's "done")
	AgentStateSince      time.Time `json:"agentStateSince,omitempty"`      // agents[].stateStartedAt
	WaitingForPermission bool      `json:"waitingForPermission,omitempty"` // agents[].agentWait != null
}
