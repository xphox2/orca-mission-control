package collect

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/xphox2/orca-mission-control/internal/model"
)

// ghPRFields is the field selection `gh pr view` is asked for.
const ghPRFields = "number,title,url,state,statusCheckRollup"

// The four values checks can take.
const (
	gitChecksPass    = "pass"
	gitChecksFail    = "fail"
	gitChecksPending = "pending"
	gitChecksNone    = "none"
)

// Git reads the branch, head commit, working-tree state and pull request.
type Git struct{ cfg Config }

func NewGit(cfg Config) *Git         { return &Git{cfg} }
func (*Git) Name() string            { return "git" }
func (*Git) Interval() time.Duration { return 15 * time.Second }

// Collect fills the branch and pull-request fields of the pipeline view. It
// only lists: git status, rev-parse and log read the repository, and gh is
// asked for one pull request. Nothing is written anywhere.
func (g *Git) Collect(ctx context.Context) (model.Patch, error) {
	p := model.Patch{Source: g.Name()}
	if err := ctx.Err(); err != nil {
		return p, err
	}
	repo := g.repoDir()

	branch, err := g.git(ctx, repo, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return p, fmt.Errorf("git branch: %w", err)
	}
	head, err := g.git(ctx, repo, "rev-parse", "--short", "HEAD")
	if err != nil {
		return p, fmt.Errorf("git head: %w", err)
	}
	subject, err := g.git(ctx, repo, "log", "-1", "--pretty=format:%s")
	if err != nil {
		return p, fmt.Errorf("git subject: %w", err)
	}
	status, err := g.git(ctx, repo, "status", "--porcelain")
	if err != nil {
		return p, fmt.Errorf("git status: %w", err)
	}

	view := model.PipelineView{
		Branch:  strings.TrimSpace(string(branch)),
		Head:    strings.TrimSpace(string(head)),
		Subject: strings.TrimRight(string(subject), "\r\n"),
		Dirty:   gitChangedCount(status),
		Checks:  gitChecksNone,
	}
	pr, err := g.pullRequest(ctx)
	if err != nil {
		p.Pipeline = &view // the branch is still worth showing
		return p, err
	}
	if pr != nil {
		view.PRNumber = pr.Number
		view.PRTitle = pr.Title
		view.PRURL = pr.URL
		view.PRState = pr.State
		view.Checks = gitChecksRollup(pr.StatusCheckRollup)
	}
	p.Pipeline = &view
	return p, nil
}

// git runs one read-only git command inside the repository.
func (g *Git) git(ctx context.Context, repo string, args ...string) ([]byte, error) {
	return g.run(ctx, "git", append([]string{"-C", repo}, args...)...)
}

// run uses the configured Runner, falling back to the real one.
func (g *Git) run(ctx context.Context, name string, args ...string) ([]byte, error) {
	if g.cfg.Run != nil {
		return g.cfg.Run(ctx, name, args...)
	}
	return ExecRunner(ctx, name, args...)
}

// runIn runs a command in a directory: `gh` has to run inside the checkout it
// is asked about, so it cannot be told with an argument the way `git -C` can.
// The configured RunDir is used when there is one; otherwise the command goes
// through the plain Runner, which runs in the server's working directory.
func (g *Git) runIn(ctx context.Context, dir string, name string, args ...string) ([]byte, error) {
	if g.cfg.RunDir != nil {
		return g.cfg.RunDir(ctx, dir, name, args...)
	}
	return g.run(ctx, name, args...)
}

// repoDir is the checkout this collector works on.
func (g *Git) repoDir() string {
	if g.cfg.RepoDir == "" {
		return "."
	}
	return g.cfg.RepoDir
}

// ghPullRequest is the part of `gh pr view --json` this collector reads.
type ghPullRequest struct {
	Number            int       `json:"number"`
	Title             string    `json:"title"`
	URL               string    `json:"url"`
	State             string    `json:"state"`
	StatusCheckRollup []ghCheck `json:"statusCheckRollup"`
}

// ghCheck is one entry of statusCheckRollup: either a CheckRun (status plus
// conclusion) or a commit StatusContext (state).
type ghCheck struct {
	Type       string `json:"__typename"`
	Name       string `json:"name"`       // CheckRun
	Status     string `json:"status"`     // CheckRun: QUEUED, IN_PROGRESS, COMPLETED
	Conclusion string `json:"conclusion"` // CheckRun: SUCCESS, FAILURE, CANCELLED ...
	Context    string `json:"context"`    // StatusContext
	State      string `json:"state"`      // StatusContext: SUCCESS, PENDING, FAILURE, ERROR, EXPECTED
}

// pullRequest asks gh for the pull request of the current branch.
//
// gh runs inside the checkout (cfg.RepoDir), so it reads the branch and the
// remote of that repository and not of whatever directory the server was
// started in.
//
// A branch with no pull request is not an error: the PR fields are simply
// left empty. Every other failure — gh missing, not authenticated, unable to
// reach GitHub — is a real error, so the source goes stale and says why.
//
// Output that is not JSON at all is a real problem and is reported.
func (g *Git) pullRequest(ctx context.Context) (*ghPullRequest, error) {
	out, err := g.runIn(ctx, g.repoDir(), "gh", "pr", "view", "--json", ghPRFields)
	if err != nil {
		if isNoPullRequest(commandMessage(err)) {
			return nil, nil
		}
		return nil, fmt.Errorf("gh pr view: %w", err)
	}
	if len(bytes.TrimSpace(out)) == 0 {
		return nil, nil
	}
	var pr ghPullRequest
	if err := json.Unmarshal(out, &pr); err != nil {
		// gh reports "no pull requests found" as JSON in some versions.
		if isNoPullRequest(string(out)) {
			return nil, nil
		}
		return nil, fmt.Errorf("gh pr view: %w", err)
	}
	if pr.Number == 0 && isNoPullRequest(string(out)) {
		return nil, nil
	}
	return &pr, nil
}

// commandMessage is everything a failed command said: its standard error when
// there is one, and the error itself in every case.
func commandMessage(err error) string {
	if err == nil {
		return ""
	}
	return withCommandStderr(err).Error()
}

// isNoPullRequest reports whether a message from gh means "this branch has no
// pull request", which is a normal state and not a failure.
//
// Only the exact forms gh uses for that answer count. A message that also
// says something went wrong — an authentication problem, a network error, a
// denied request — is a real failure and is not swallowed here: hiding it
// would leave the source fresh with empty pull-request fields while the
// dashboard showed nothing wrong.
func isNoPullRequest(msg string) bool {
	m := strings.ToLower(strings.TrimSpace(msg))
	if m == "" {
		return false
	}
	// Something went wrong as well: this is not the "no pull request" answer.
	for _, marker := range []string{
		"authentication", "not logged in", "gh auth", "gh_token",
		"could not resolve host", "connection refused", "no such host",
		"i/o timeout", "timeout", "tls handshake", "proxy",
		"permission denied", "403 forbidden", "401 unauthorized",
		"bad credentials",
	} {
		if strings.Contains(m, marker) {
			return false
		}
	}
	switch {
	case strings.Contains(m, "no open pull requests found for branch"),
		strings.Contains(m, "no pull requests found for branch"),
		strings.Contains(m, "no pull request found for branch"),
		strings.Contains(m, "could not find any pull requests for branch"):
		return true
	}
	return false
}

// gitChecksRollup reduces every check to one word: fail beats pending, and
// pass needs every check to have passed.
func gitChecksRollup(checks []ghCheck) string {
	if len(checks) == 0 {
		return gitChecksNone
	}
	failed, running := false, false
	for _, c := range checks {
		switch gitCheckResult(c) {
		case gitChecksFail:
			failed = true
		case gitChecksPending:
			running = true
		}
	}
	switch {
	case failed:
		return gitChecksFail
	case running:
		return gitChecksPending
	default:
		return gitChecksPass
	}
}

// gitCheckResult classifies one check. Anything this code does not recognise
// counts as pending rather than pass, so an unknown check never looks green.
func gitCheckResult(c ghCheck) string {
	if c.Type == "StatusContext" || (c.Status == "" && c.State != "") {
		switch strings.ToUpper(c.State) {
		case "SUCCESS":
			return gitChecksPass
		case "FAILURE", "ERROR":
			return gitChecksFail
		default: // PENDING, EXPECTED and anything unknown
			return gitChecksPending
		}
	}
	if strings.ToUpper(c.Status) != "COMPLETED" {
		return gitChecksPending // QUEUED, IN_PROGRESS, WAITING, REQUESTED, unknown
	}
	switch strings.ToUpper(c.Conclusion) {
	case "SUCCESS", "NEUTRAL", "SKIPPED":
		return gitChecksPass
	case "FAILURE", "TIMED_OUT", "CANCELLED", "ACTION_REQUIRED", "STARTUP_FAILURE":
		return gitChecksFail
	default:
		return gitChecksPending
	}
}

// gitChangedCount counts the changed files in `git status --porcelain` output:
// one line per file, including untracked ones.
func gitChangedCount(out []byte) int {
	n := 0
	for _, line := range strings.Split(string(out), "\n") {
		if strings.TrimSpace(line) != "" {
			n++
		}
	}
	return n
}
