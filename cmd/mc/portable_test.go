package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xphox2/orca-mission-control/defaults"
	"github.com/xphox2/orca-mission-control/internal/collect"
	"github.com/xphox2/orca-mission-control/internal/config"
	"github.com/xphox2/orca-mission-control/internal/eventlog"
	"github.com/xphox2/orca-mission-control/internal/model"
	"github.com/xphox2/orca-mission-control/skills"
)

func TestFindRepoAndInferUnrealProject(t *testing.T) {
	root := t.TempDir()
	uproj := filepath.Join(root, "Starforge.uproject")
	if err := os.WriteFile(uproj, []byte(`{"FileVersion":3}`), 0o644); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(root, "Source", "Starforge")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}

	got, err := config.FindRepoFrom(sub)
	if err != nil {
		t.Fatalf("FindRepoFrom: %v", err)
	}
	if got != root {
		t.Fatalf("FindRepoFrom = %q, want %q", got, root)
	}

	cfg, cfgPath, err := config.Load(root)
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	if cfgPath != "" {
		t.Errorf("cfgPath = %q, want empty when using defaults", cfgPath)
	}
	if cfg.Name != "Starforge" {
		t.Errorf("cfg.Name = %q, want Starforge (inferred from .uproject)", cfg.Name)
	}
	if cfg.Theme != defaults.ThemeUnrealGame {
		t.Errorf("cfg.Theme = %q, want %q", cfg.Theme, defaults.ThemeUnrealGame)
	}
	if cfg.EditorHost != "Unreal Editor" {
		t.Errorf("cfg.EditorHost = %q, want Unreal Editor", cfg.EditorHost)
	}

	depts, src, err := config.LoadRoles(root, cfg, "", false)
	if err != nil {
		t.Fatalf("LoadRoles fallback: %v", err)
	}
	if len(depts) == 0 {
		t.Fatal("LoadRoles fallback returned 0 departments")
	}
	if !strings.Contains(src, "embedded") {
		t.Errorf("roles source = %q, want embedded fallback", src)
	}
}

func TestAllThemesAndSkillsAreValid(t *testing.T) {
	themes := defaults.Themes()
	if len(themes) < 4 {
		t.Fatalf("themes = %d, want at least 4", len(themes))
	}
	for _, th := range themes {
		depts, err := defaults.RolesForTheme(th.ID)
		if err != nil {
			t.Errorf("theme %q roles invalid: %v", th.ID, err)
		}
		if len(depts) != 4 {
			t.Errorf("theme %q has %d departments, want 4", th.ID, len(depts))
		}
		if _, ok := skills.Find(th.SkillName); !ok {
			t.Errorf("theme %q references missing skill %q", th.ID, th.SkillName)
		}
	}
	for _, s := range skills.All() {
		raw, err := skills.Read(s)
		if err != nil {
			t.Errorf("skill %q unreadable: %v", s.Name, err)
			continue
		}
		text := string(raw)
		if !strings.HasPrefix(text, "---\nname: "+s.Name+"\n") {
			t.Errorf("skill %q missing valid YAML frontmatter name", s.Name)
		}
	}
}

func TestRunInitCreatesPortableFilesAndSkills(t *testing.T) {
	root := t.TempDir()
	var out bytes.Buffer
	err := runInit([]string{
		"--dir", root,
		"--theme", "reverse-engineering",
		"--name", "FirmwareLab",
		"--editor-host", "LabRig",
		"--with-tracker",
		"--no-compute",
	}, &out)
	if err != nil {
		t.Fatalf("runInit: %v", err)
	}

	cfg, cfgPath, err := config.Load(root)
	if err != nil {
		t.Fatalf("config.Load after init: %v", err)
	}
	if cfgPath == "" {
		t.Fatal("config.json was not written")
	}
	if cfg.Name != "FirmwareLab" || cfg.Theme != defaults.ThemeReverseEngineering || cfg.EditorHost != "LabRig" {
		t.Errorf("loaded config = %+v", cfg)
	}
	if cfg.ComputeEnabled() {
		t.Error("expected ComputeEnabled=false with --no-compute")
	}
	for _, rel := range []string{
		filepath.Join("mission-control", "config.json"),
		filepath.Join("mission-control", "roles.json"),
		filepath.Join("mission-control", "data", ".gitignore"),
		filepath.Join("tracking", "tracker.json"),
		filepath.Join(".agents", "skills", "orca-mission-control", "SKILL.md"),
		filepath.Join(".agents", "skills", "orca-reverse-engineering", "SKILL.md"),
	} {
		if _, err := os.Stat(filepath.Join(root, rel)); err != nil {
			t.Errorf("expected %s to exist: %v", rel, err)
		}
	}

	// Second init without --force must preserve existing config.
	out.Reset()
	if err := runInit([]string{"--dir", root, "--name", "OtherName"}, &out); err != nil {
		t.Fatalf("second runInit: %v", err)
	}
	cfg2, _, err := config.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if cfg2.Name != "FirmwareLab" {
		t.Errorf("second init without --force overwrote Name to %q", cfg2.Name)
	}
}

func TestRunDispatchAndPresence(t *testing.T) {
	root := t.TempDir()
	var initOut bytes.Buffer
	if err := runInit([]string{"--dir", root, "--theme", "app-dev", "--name", "WebApp"}, &initOut); err != nil {
		t.Fatal(err)
	}

	fakeOrca := filepath.Join(t.TempDir(), "fake-orca")
	script := "#!/bin/sh\necho 'worker started dispatchId=disp_abc123 taskId=task_1'\n"
	if err := os.WriteFile(fakeOrca, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ORCA_CLI_COMMAND", fakeOrca)

	// Unknown role must fail before calling Orca.
	var stdout, stderr bytes.Buffer
	err := runDispatch([]string{
		"--repo", root,
		"--role", "not-a-role",
		"--model", "local/coder-32b",
		"--title", "Bad role",
		"--spec", "do stuff",
	}, &stdout, &stderr)
	if err == nil || !strings.Contains(err.Error(), "unknown role") {
		t.Fatalf("expected unknown role error, got %v", err)
	}

	// Valid dispatch using an app-dev theme role writes agent.start.
	stdout.Reset()
	stderr.Reset()
	err = runDispatch([]string{
		"--repo", root,
		"--role", "be-api",
		"--model", "local/coder-32b",
		"--title", "Build webhooks",
		"--item", "APP-1",
		"--spec", "implement webhooks",
	}, &stdout, &stderr)
	if err != nil {
		t.Fatalf("runDispatch: %v\nstdout=%s\nstderr=%s", err, stdout.String(), stderr.String())
	}

	// Presence posts agent.state using app-dev's default lead role (prod-lead).
	if err := runPresence([]string{"--repo", root, "--verbose", "working", "Reviewing webhooks", "APP-1"}, &stderr); err != nil {
		t.Fatalf("runPresence: %v", err)
	}

	evPath := filepath.Join(root, "mission-control", "data", "events.jsonl")
	evs, _, _, err := eventlog.ReadFrom(evPath, 0)
	if err != nil {
		t.Fatalf("ReadFrom: %v", err)
	}
	if len(evs) != 2 {
		raw, _ := json.Marshal(evs)
		t.Fatalf("events = %d, want 2: %s", len(evs), raw)
	}
	if evs[0].Type != "agent.start" || evs[0].Agent == nil || evs[0].Agent.ID != "disp_abc123" || evs[0].Agent.Role != "be-api" {
		t.Errorf("first event = %+v", evs[0])
	}
	if evs[1].Type != "agent.state" || evs[1].State != "working" || evs[1].Agent == nil || evs[1].Agent.Role != "prod-lead" {
		t.Errorf("second event = %+v", evs[1])
	}
}

func TestTrackerOptionalWhenMissing(t *testing.T) {
	c := collect.NewTracker(collect.Config{
		RepoDir:         t.TempDir(),
		TrackerOptional: true,
	})
	patch, err := c.Collect(context.Background())
	if err != nil {
		t.Fatalf("TrackerOptional returned error on missing tracker.json: %v", err)
	}
	if patch.Tracker == nil || patch.Tracker.Total != 0 {
		t.Errorf("expected empty tracker view, got %+v", patch.Tracker)
	}
}

func TestSkillsInstallGlobalSimulation(t *testing.T) {
	fakeHome := t.TempDir()
	// Create .claude and .gemini/config to test symlink creation.
	if err := os.MkdirAll(filepath.Join(fakeHome, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(fakeHome, ".gemini", "config"), 0o755); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := installSkillsGlobal(fakeHome, skills.All(), true, &out); err != nil {
		t.Fatalf("installSkillsGlobal: %v", err)
	}
	for _, s := range skills.All() {
		for _, p := range []string{
			filepath.Join(fakeHome, ".agents", "skills", s.Name, "SKILL.md"),
			filepath.Join(fakeHome, ".claude", "skills", s.Name, "SKILL.md"),
			filepath.Join(fakeHome, ".gemini", "config", "skills", s.Name, "SKILL.md"),
		} {
			if _, err := os.Stat(p); err != nil {
				t.Errorf("expected %s to be reachable: %v", p, err)
			}
		}
	}
}

// --enable-compute lets a command run and names none, so by itself it changes
// nothing; the help says that.
func TestInitEnableCompute(t *testing.T) {
	root := t.TempDir()
	if err := runInit([]string{"--dir", root, "--theme", "app-dev", "--with-skill=false", "--enable-compute"}, io.Discard); err != nil {
		t.Fatal(err)
	}
	cfg, _, err := config.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.ComputeEnabled() || cfg.ComputeStatus() != model.ComputeStatusNone {
		t.Errorf("enabled %t, status %q; want true and %q", cfg.ComputeEnabled(), cfg.ComputeStatus(), model.ComputeStatusNone)
	}
	help := captureStderr(t, func() { _ = runInit([]string{"--help"}, io.Discard) })
	if !strings.Contains(help, "it names none, add compute.command yourself") {
		t.Errorf("the help of --enable-compute does not say that a command is still needed:\n%s", help)
	}
}
