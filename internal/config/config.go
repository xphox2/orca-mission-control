// Package config loads per-project Mission Control settings and locates the
// active Orca project root so one installed `mc` binary works cleanly across
// Unreal Game, Reverse Engineering, App Dev, and DevOps/Infra repositories.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/xphox2/orca-mission-control/defaults"
	"github.com/xphox2/orca-mission-control/internal/model"
)

// Config file locations checked inside a project root, in priority order.
var configCandidates = []string{
	filepath.Join("mission-control", "config.json"),
	".mission-control.json",
}

// ComputeConfig describes the optional local compute rack of a project.
//
// Command is a program that prints the rack's mode and model (the format is at
// collect.Compute); it has no default, and Enabled set to false switches it off.
// Slots and ContextBudget are what the rack can take at once. They have no
// default either: 0 means that the pages show what is in use without a total.
type ComputeConfig struct {
	Enabled       *bool    `json:"enabled,omitempty"`
	Name          string   `json:"name,omitempty"`
	Command       string   `json:"command,omitempty"`
	Slots         int      `json:"slots,omitempty"`
	ContextBudget int      `json:"contextBudget,omitempty"`
	ModelPrefixes []string `json:"modelPrefixes,omitempty"`
}

// ProjectConfig describes one Orca project for Mission Control.
// All fields are optional; missing fields fall back to sensible theme defaults.
type ProjectConfig struct {
	Name             string        `json:"name,omitempty"`
	Theme            string        `json:"theme,omitempty"`
	EditorHost       string        `json:"editorHost,omitempty"`
	Addr             string        `json:"addr,omitempty"`
	OrcaRun          string        `json:"orcaRun,omitempty"`
	RolesFile        string        `json:"rolesFile,omitempty"`
	EventsFile       string        `json:"eventsFile,omitempty"`
	DefaultLeadAgent string        `json:"defaultLeadAgent,omitempty"`
	DefaultLeadRole  string        `json:"defaultLeadRole,omitempty"`
	DefaultLeadModel string        `json:"defaultLeadModel,omitempty"`
	Compute          ComputeConfig `json:"compute,omitempty"`
}

// DefaultConfig returns a starter ProjectConfig for a given theme, project name,
// and optional workstation host label.
func DefaultConfig(themeID, name, editorHost string) ProjectConfig {
	spec, ok := defaults.Theme(themeID)
	if !ok {
		spec, _ = defaults.Theme(defaults.ThemeUnrealGame)
	}
	enabled := false
	if strings.TrimSpace(name) == "" {
		name = "My Project"
	}
	if strings.TrimSpace(editorHost) == "" {
		editorHost = spec.DefaultWorkstation
	}
	return ProjectConfig{
		Name:             name,
		Theme:            spec.ID,
		EditorHost:       editorHost,
		Addr:             "127.0.0.1:7777",
		DefaultLeadAgent: "lead",
		DefaultLeadRole:  spec.DefaultLeadRole,
		DefaultLeadModel: "claude",
		Compute: ComputeConfig{
			Enabled:       &enabled,
			Name:          spec.DefaultCompute,
			ModelPrefixes: []string{"local/", "ollama/", "vllm/"},
		},
	}
}

// ComputeEnabled reports whether a configured status command may run. When
// config.json does not say, it may. `mc init` writes "enabled": false, so in a
// project it set up a command runs only once that is changed to true.
func (c ProjectConfig) ComputeEnabled() bool {
	if c.Compute.Enabled == nil {
		return true
	}
	return *c.Compute.Enabled
}

// ComputeStatus says where the mode and the model of the compute rack come
// from: one of the model.ComputeStatus values. The status command runs only
// with model.ComputeStatusOn.
func (c ProjectConfig) ComputeStatus() string {
	switch {
	case strings.TrimSpace(c.Compute.Command) == "":
		return model.ComputeStatusNone
	case !c.ComputeEnabled():
		return model.ComputeStatusOff
	}
	return model.ComputeStatusOn
}

// ToProjectInfo returns the browser-facing project metadata for Snapshot.
func (c ProjectConfig) ToProjectInfo() model.ProjectInfo {
	prefixes := make([]string, len(c.Compute.ModelPrefixes))
	copy(prefixes, c.Compute.ModelPrefixes)
	return model.ProjectInfo{
		Name:                 c.Name,
		Theme:                c.Theme,
		EditorHost:           c.EditorHost,
		ComputeName:          c.Compute.Name,
		ComputeSlots:         c.Compute.Slots,
		ComputeBudget:        c.Compute.ContextBudget,
		ComputeStatus:        c.ComputeStatus(),
		ComputeModelPrefixes: prefixes,
	}
}

// Load reads the project's config file if one exists, and fills every unset
// field with sensible theme-aware defaults derived from repoDir.
func Load(repoDir string) (ProjectConfig, string, error) {
	var cfg ProjectConfig
	var found string

	for _, rel := range configCandidates {
		p := filepath.Join(repoDir, rel)
		raw, err := os.ReadFile(p)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			return cfg, p, err
		}
		if err := json.Unmarshal(raw, &cfg); err != nil {
			return cfg, p, fmt.Errorf("%s: %w", p, err)
		}
		found = p
		break
	}

	applyDefaults(&cfg, repoDir)
	return cfg, found, nil
}

func applyDefaults(cfg *ProjectConfig, repoDir string) {
	norm := defaults.NormalizeTheme(cfg.Theme)
	if norm == "" {
		norm = defaults.ThemeUnrealGame
	}
	cfg.Theme = norm
	spec, _ := defaults.Theme(norm)

	if strings.TrimSpace(cfg.Name) == "" {
		cfg.Name = inferProjectName(repoDir)
	}
	if strings.TrimSpace(cfg.EditorHost) == "" {
		cfg.EditorHost = spec.DefaultWorkstation
	}
	if strings.TrimSpace(cfg.Addr) == "" {
		cfg.Addr = "127.0.0.1:7777"
	}
	if strings.TrimSpace(cfg.DefaultLeadAgent) == "" {
		cfg.DefaultLeadAgent = "lead"
	}
	if strings.TrimSpace(cfg.DefaultLeadRole) == "" {
		cfg.DefaultLeadRole = spec.DefaultLeadRole
	}
	if strings.TrimSpace(cfg.DefaultLeadModel) == "" {
		cfg.DefaultLeadModel = "claude"
	}
	if strings.TrimSpace(cfg.Compute.Name) == "" {
		cfg.Compute.Name = spec.DefaultCompute
	}
	cfg.Compute.Slots = max(cfg.Compute.Slots, 0)
	cfg.Compute.ContextBudget = max(cfg.Compute.ContextBudget, 0)
}

// inferProjectName checks for a *.uproject file in repoDir (or one level down)
// and falls back to the directory basename.
func inferProjectName(repoDir string) string {
	if repoDir == "" {
		return "Mission Control"
	}
	if stem := findUProjectStem(repoDir); stem != "" {
		return stem
	}
	if entries, err := os.ReadDir(repoDir); err == nil {
		for _, e := range entries {
			if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
				continue
			}
			if stem := findUProjectStem(filepath.Join(repoDir, e.Name())); stem != "" {
				return stem
			}
		}
	}
	base := filepath.Base(filepath.Clean(repoDir))
	if base == "" || base == "." || base == string(filepath.Separator) {
		return "Mission Control"
	}
	return base
}

func findUProjectStem(dir string) string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if strings.EqualFold(filepath.Ext(e.Name()), ".uproject") {
			return strings.TrimSuffix(e.Name(), filepath.Ext(e.Name()))
		}
	}
	return ""
}

// ResolveRepo locates the project checkout:
//  1. explicit --repo flag
//  2. MC_REPO environment variable
//  3. nearest ancestor directory holding mission-control/config.json,
//     .mission-control.json, mission-control/roles.json, tracking/tracker.json,
//     a *.uproject file, or a .git directory.
func ResolveRepo(flagValue string) (string, error) {
	if strings.TrimSpace(flagValue) != "" {
		return filepath.Clean(flagValue), nil
	}
	if env := strings.TrimSpace(os.Getenv("MC_REPO")); env != "" {
		return filepath.Clean(env), nil
	}
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	return FindRepoFrom(dir)
}

// FindRepoFrom walks upward from startDir looking for a Mission Control,
// Unreal Engine, tracker, or git project root.
func FindRepoFrom(startDir string) (string, error) {
	dir := filepath.Clean(startDir)
	for cur := dir; ; {
		if hasMarker(cur, filepath.Join("mission-control", "config.json")) ||
			hasMarker(cur, ".mission-control.json") ||
			hasMarker(cur, filepath.Join("mission-control", "roles.json")) ||
			hasMarker(cur, filepath.Join("tracking", "tracker.json")) {
			return cur, nil
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	for cur := dir; ; {
		if findUProjectStem(cur) != "" || hasAny(cur, ".git") {
			return cur, nil
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	return "", errors.New("no Mission Control, Unreal (.uproject), tracker, or git project found here or in any parent directory (use --repo)")
}

func hasMarker(dir, rel string) bool {
	fi, err := os.Stat(filepath.Join(dir, rel))
	return err == nil && !fi.IsDir()
}

func hasAny(dir, rel string) bool {
	_, err := os.Stat(filepath.Join(dir, rel))
	return err == nil
}

// ResolvePath resolves path relative to repoDir when it is not absolute.
func ResolvePath(repoDir, p string) string {
	if filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(repoDir, p)
}

// LoadRoles reads roles from explicitPath (must exist when required=true), else
// from cfg.RolesFile, else <repo>/mission-control/roles.json, else falls back
// to the embedded default roster for cfg.Theme.
func LoadRoles(repoDir string, cfg ProjectConfig, explicitPath string, required bool) ([]model.Department, string, error) {
	path := explicitPath
	if path == "" && strings.TrimSpace(cfg.RolesFile) != "" {
		path = ResolvePath(repoDir, cfg.RolesFile)
		required = true
	}
	if path == "" {
		path = filepath.Join(repoDir, "mission-control", "roles.json")
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		if !required && errors.Is(err, fs.ErrNotExist) {
			depts, derr := defaults.RolesForTheme(cfg.Theme)
			return depts, "embedded " + cfg.Theme + " roster", derr
		}
		return nil, path, err
	}
	var f struct {
		Departments []model.Department `json:"departments"`
	}
	if err := json.Unmarshal(raw, &f); err != nil {
		return nil, path, fmt.Errorf("%s: %w", path, err)
	}
	return f.Departments, path, nil
}
