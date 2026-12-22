package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xphox2/orca-mission-control/internal/model"
)

func loadConfig(t *testing.T, content string) ProjectConfig {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".mission-control.json"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, _, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

// The status command runs when a project names one and has not switched it off.
func TestComputeStatus(t *testing.T) {
	for _, tt := range []struct{ compute, want string }{
		{`{}`, model.ComputeStatusNone},
		{`{"enabled": true}`, model.ComputeStatusNone},
		{`{"enabled": true, "command": "  "}`, model.ComputeStatusNone},
		{`{"enabled": false}`, model.ComputeStatusNone},
		{`{"command": "rack-status"}`, model.ComputeStatusOn},
		{`{"enabled": true, "command": "rack-status"}`, model.ComputeStatusOn},
		{`{"enabled": false, "command": "rack-status"}`, model.ComputeStatusOff},
	} {
		cfg := loadConfig(t, `{"compute": `+tt.compute+`}`)
		if got := cfg.ToProjectInfo().ComputeStatus; got != tt.want {
			t.Errorf("compute %s: status %q, want %q", tt.compute, got, tt.want)
		}
	}
}

// Neither a command nor a capacity is made up, in a loaded config or in the one
// that `mc init` writes.
func TestComputeHasNoInventedDefaults(t *testing.T) {
	loaded := loadConfig(t, `{"compute": {"slots": -1, "contextBudget": -1}}`)
	for name, c := range map[string]ComputeConfig{
		"loaded":  loaded.Compute,
		"starter": DefaultConfig("app-dev", "Demo", "").Compute,
	} {
		if c.Command != "" || c.Slots != 0 || c.ContextBudget != 0 {
			t.Errorf("%s config: %+v, want no command, slots or contextBudget", name, c)
		}
		if c.Name == "" {
			t.Errorf("%s config: the rack has no name", name)
		}
	}
	raw, err := json.Marshal(DefaultConfig("app-dev", "Demo", ""))
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{`"command"`, `"slots"`, `"contextBudget"`} {
		if strings.Contains(string(raw), key) {
			t.Errorf("the starter config has %s: %s", key, raw)
		}
	}
}

func TestComputeCapacityIsKept(t *testing.T) {
	info := loadConfig(t, `{"compute": {"slots": 3, "contextBudget": 500000}}`).ToProjectInfo()
	if info.ComputeSlots != 3 || info.ComputeBudget != 500000 {
		t.Errorf("project info = %+v, want 3 slots and 500000 tokens", info)
	}
}
