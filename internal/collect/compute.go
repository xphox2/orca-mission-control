package collect

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/xphox2/orca-mission-control/internal/model"
)

// Compute reads what the local compute rack runs: its mode and its model.
//
// It runs the status command of the project (compute.command in config.json)
// without a shell and without arguments, and reads two lines of its output:
//
//	mode: <text>
//	model: <text>
//
// The text is anything up to the end of the line. Letter case of the two names
// and spaces around them do not matter, the first line of each counts even when
// it has no text, and every other line is ignored. One of the two may be missing
// or empty; the page then shows it as unknown.
//
// There is no default command. The server starts this collector only when a
// project has configured one.
type Compute struct{ cfg Config }

func NewCompute(cfg Config) *Compute { return &Compute{cfg} }
func (*Compute) Name() string        { return "compute" }

// Interval is how often the status command runs. What a rack serves changes
// rarely and the command may have to reach another machine, so the dashboard
// asks every three minutes only.
func (*Compute) Interval() time.Duration { return 3 * time.Minute }

// Collect returns the mode and the model. A command that is missing or fails,
// and output with neither of the two lines, are errors: the source then shows
// stale. The patch carries mode and model only; slots and context come from the
// store.
func (c *Compute) Collect(ctx context.Context) (model.Patch, error) {
	patch := model.Patch{Source: c.Name()}
	cmd := strings.TrimSpace(c.cfg.ComputeCommand)
	if cmd == "" {
		return patch, nil // nothing to ask is not a failure
	}
	if c.cfg.Run == nil {
		return patch, errors.New("compute: no runner configured")
	}
	out, err := c.cfg.Run(ctx, cmd)
	if err != nil {
		return patch, fmt.Errorf("%s: %w", cmd, withCommandStderr(err))
	}
	mode, modelName := parseComputeStatus(string(out))
	if mode == "" && modelName == "" {
		return patch, fmt.Errorf(`%s: no "mode: <text>" or "model: <text>" line in the output`, cmd)
	}
	patch.Compute = &model.ComputeView{Mode: mode, Model: modelName}
	return patch, nil
}

// parseComputeStatus reads the two lines of a status command: the first one of
// each name, also when it has no text. What is missing or has no text is "".
func parseComputeStatus(out string) (mode, modelName string) {
	var haveMode, haveModel bool
	for _, line := range strings.Split(out, "\n") {
		key, value, found := strings.Cut(line, ":")
		if !found {
			continue
		}
		value = strings.TrimSpace(value)
		switch strings.ToLower(strings.TrimSpace(key)) {
		case "mode":
			if !haveMode {
				mode, haveMode = value, true
			}
		case "model":
			if !haveModel {
				modelName, haveModel = value, true
			}
		}
	}
	return mode, modelName
}
