package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/xphox2/orca-mission-control/defaults"
	"github.com/xphox2/orca-mission-control/internal/config"
	"github.com/xphox2/orca-mission-control/internal/tracker"
	"github.com/xphox2/orca-mission-control/skills"
)

// runInit scaffolds portable Mission Control files in any Orca project
// directory without overwriting existing files unless --force is set.
func runInit(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	dir := fs.String("dir", ".", "project root directory to initialize")
	themeFlag := fs.String("theme", defaults.ThemeUnrealGame, "studio theme: unreal-game, reverse-engineering, app-dev, devops-infra")
	name := fs.String("name", "", "project display name (default: inferred from *.uproject or folder name)")
	editorHost := fs.String("editor-host", "", "exclusive workstation label (default: theme workstation name)")
	computeName := fs.String("compute-name", "", "local compute rack label (default: theme compute name)")
	enableCompute := fs.Bool("enable-compute", false, "write compute.enabled = true to config.json, so that a status command may run; it names none, add compute.command yourself")
	noCompute := fs.Bool("no-compute", false, "write compute.enabled = false to config.json, so that no status command runs (the default)")
	withTracker := fs.Bool("with-tracker", false, "also initialize a starter tracking/tracker.json")
	withSkill := fs.Bool("with-skill", true, "install matching SKILL.md files into .agents/skills/")
	force := fs.Bool("force", false, "overwrite existing files")
	if err := fs.Parse(args); err != nil {
		return err
	}

	spec, ok := defaults.Theme(*themeFlag)
	if !ok {
		return fmt.Errorf("unknown theme %q (run `mc themes` to see built-in themes)", *themeFlag)
	}

	root, err := filepath.Abs(*dir)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(root, "mission-control", "data"), 0o755); err != nil {
		return err
	}

	inferred, _, _ := config.Load(root)
	projName := *name
	if projName == "" {
		projName = inferred.Name
	}

	cfg := config.DefaultConfig(spec.ID, projName, *editorHost)
	if *computeName != "" {
		cfg.Compute.Name = *computeName
	}
	if *enableCompute {
		en := true
		cfg.Compute.Enabled = &en
	}
	if *noCompute {
		dis := false
		cfg.Compute.Enabled = &dis
	}

	cfgBytes, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	cfgBytes = append(cfgBytes, '\n')

	created := []string{}
	skipped := []string{}

	writeOne := func(rel string, data []byte) error {
		dst := filepath.Join(root, rel)
		if !*force {
			if _, err := os.Stat(dst); err == nil {
				skipped = append(skipped, rel)
				return nil
			}
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(dst, data, 0o644); err != nil {
			return err
		}
		created = append(created, rel)
		return nil
	}

	if err := writeOne(filepath.Join("mission-control", "config.json"), cfgBytes); err != nil {
		return err
	}
	if err := writeOne(filepath.Join("mission-control", "roles.json"), spec.RolesJSON); err != nil {
		return err
	}
	if err := writeOne(filepath.Join("mission-control", "data", ".gitignore"), []byte("*\n!.gitignore\n")); err != nil {
		return err
	}

	if *withSkill {
		w, k, err := installSkillsToRoot(filepath.Join(root, ".agents", "skills"), skills.ForTheme(spec.ID), *force)
		if err != nil {
			return err
		}
		for _, p := range w {
			if rel, rerr := filepath.Rel(root, p); rerr == nil {
				created = append(created, rel)
			} else {
				created = append(created, p)
			}
		}
		for _, p := range k {
			if rel, rerr := filepath.Rel(root, p); rerr == nil {
				skipped = append(skipped, rel)
			} else {
				skipped = append(skipped, p)
			}
		}
	}

	if *withTracker {
		starter := &tracker.Tracker{
			Version: tracker.Version,
			Items: []*tracker.Item{
				{ID: "P0", Title: "Project setup & foundation", Acceptance: "Core project and pipeline ready"},
				{ID: "P0.1", Title: "Initialize Mission Control & Orca workflow", Status: tracker.Done, Owner: "Lead"},
			},
		}
		trPath := filepath.Join(root, "tracking", "tracker.json")
		if _, err := os.Stat(trPath); err == nil && !*force {
			skipped = append(skipped, filepath.Join("tracking", "tracker.json"))
		} else {
			if err := os.MkdirAll(filepath.Dir(trPath), 0o755); err != nil {
				return err
			}
			if err := starter.Save(trPath); err != nil {
				return err
			}
			created = append(created, filepath.Join("tracking", "tracker.json"))
		}
	}

	fmt.Fprintf(stdout, "Initialized Mission Control for %q (theme: %s) in %s\n", cfg.Name, spec.ID, root)
	for _, p := range created {
		fmt.Fprintf(stdout, "  created: %s\n", p)
	}
	for _, p := range skipped {
		fmt.Fprintf(stdout, "  kept:    %s (use --force to overwrite)\n", p)
	}
	fmt.Fprintf(stdout, "\nNext steps:\n")
	fmt.Fprintf(stdout, "  1. Start dashboard:  mc serve --repo %q\n", root)
	fmt.Fprintf(stdout, "  2. Dispatch workers: mc dispatch --role %s --model <model> --title \"Task\" --spec-file <spec>\n", spec.DefaultLeadRole)
	fmt.Fprintf(stdout, "  3. Claude hooks (.claude/settings.local.json):\n")
	fmt.Fprintf(stdout, "     UserPromptSubmit -> mc presence --repo %q working\n", root)
	fmt.Fprintf(stdout, "     Stop             -> mc presence --repo %q waiting\n", root)
	return nil
}
