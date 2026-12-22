package missioncontrol_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/xphox2/orca-mission-control/internal/fake"
	"github.com/xphox2/orca-mission-control/internal/model"
	"github.com/xphox2/orca-mission-control/internal/store"
)

// TestViewsRenderInADOM runs the real browser code — app.js and every view —
// against a small DOM shim in node. It checks that every view renders with
// the demo data and with empty data, that no view prints "undefined" (which
// is what a view reading a field the model does not have looks like) and that
// no view builds markup from data.
//
// The test skips itself when node is not installed.
func TestViewsRenderInADOM(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed: the browser views are not checked here")
	}

	// The demo snapshot: the real model, filled with the scripted events.
	now := time.Now().UTC()
	st := store.New(loadRoles(t))
	st.Apply(model.Patch{Source: "events", Events: fake.Events(now, 7)}, nil, 5*time.Second, now)
	st.Apply(model.Patch{Source: "compute", Compute: &model.ComputeView{Mode: "day", Model: "coder-32b"}}, nil, time.Minute, now)
	snap := st.Snapshot(now)
	data, err := json.Marshal(snap)
	if err != nil {
		t.Fatalf("encoding the snapshot: %v", err)
	}
	snapPath := filepath.Join(t.TempDir(), "snapshot.json")
	if err := os.WriteFile(snapPath, data, 0o644); err != nil {
		t.Fatalf("writing the snapshot: %v", err)
	}

	cmd := exec.Command(node, filepath.Join("testdata", "views_dom.js"), "web", snapPath)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("the view harness failed: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "OK") {
		t.Fatalf("the view harness said nothing conclusive:\n%s", out)
	}
}
