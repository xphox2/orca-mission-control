package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/xphox2/orca-mission-control/defaults"
	"github.com/xphox2/orca-mission-control/skills"
)

// runThemes prints all built-in studio themes, their workstation defaults,
// and their associated domain skill.
func runThemes(args []string, stdout, stderr io.Writer) error {
	if err := parseNoFlags("themes", "mc themes", args, stderr); err != nil {
		return err
	}
	fmt.Fprintln(stdout, "Built-in Orca Mission Control themes:")
	for _, t := range defaults.Themes() {
		fmt.Fprintf(stdout, "  %-20s %-30s (workstation: %s, skill: %s)\n",
			t.ID, t.Name, t.DefaultWorkstation, t.SkillName)
		fmt.Fprintf(stdout, "  %-20s %s\n", "", t.Description)
	}
	return nil
}

var skillsCommands = []command{
	{names: []string{"list"}, run: skillsList},
	{names: []string{"install"}, run: skillsInstall},
}

// runSkills lists or installs the embedded SKILL.md packs.
func runSkills(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return skillsList(nil, stdout, stderr)
	}
	if isHelp(args[0]) {
		fmt.Fprintln(stderr, `Usage:
  mc skills [list]
  mc skills install [--dir DIR | --global] [--theme T | --name S | --all] [--force]`)
		return flag.ErrHelp
	}
	cmd := findCommand(skillsCommands, args[0])
	if cmd == nil {
		return fmt.Errorf("unknown skills subcommand %q (want list or install)", args[0])
	}
	return cmd.run(args[1:], stdout, stderr)
}

func skillsList(args []string, stdout, stderr io.Writer) error {
	if err := parseNoFlags("skills list", "mc skills list", args, stderr); err != nil {
		return err
	}
	fmt.Fprintln(stdout, "Built-in Orca Mission Control skills:")
	for _, s := range skills.All() {
		tag := s.Theme
		if tag == "" {
			tag = "core"
		}
		fmt.Fprintf(stdout, "  %-26s [%-19s] %s\n", s.Name, tag, s.Summary)
	}
	return nil
}

// skillsInstall installs the packs into a project (.agents/skills/) or globally
// (~/.agents/skills/ + Claude/Gemini symlinks).
func skillsInstall(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("skills install", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dir := fs.String("dir", ".", "project root to install into (<dir>/.agents/skills/)")
	global := fs.Bool("global", false, "install globally to ~/.agents/skills/ and link into ~/.claude/skills/ & ~/.gemini/config/skills/")
	themeFlag := fs.String("theme", "", "install core + domain skill for a theme (unreal-game, reverse-engineering, app-dev, devops-infra)")
	nameFlag := fs.String("name", "", "install one specific skill by name")
	all := fs.Bool("all", false, "install all built-in skills")
	force := fs.Bool("force", false, "overwrite existing SKILL.md files")
	if err := fs.Parse(args); err != nil {
		return err
	}

	var toInstall []skills.SkillMeta
	switch {
	case *nameFlag != "":
		meta, ok := skills.Find(*nameFlag)
		if !ok {
			return fmt.Errorf("unknown skill %q (run `mc skills list`)", *nameFlag)
		}
		toInstall = []skills.SkillMeta{meta}
	case *all:
		toInstall = skills.All()
	case *themeFlag != "":
		spec, ok := defaults.Theme(*themeFlag)
		if !ok {
			return fmt.Errorf("unknown theme %q (run `mc themes`)", *themeFlag)
		}
		toInstall = skills.ForTheme(spec.ID)
	default:
		if *global {
			toInstall = skills.All()
		} else {
			toInstall = skills.ForTheme(defaults.ThemeUnrealGame)
		}
	}

	if *global {
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		return installSkillsGlobal(home, toInstall, *force, stdout)
	}

	absDir, err := filepath.Abs(*dir)
	if err != nil {
		return err
	}
	written, kept, err := installSkillsToRoot(filepath.Join(absDir, ".agents", "skills"), toInstall, *force)
	if err != nil {
		return err
	}
	for _, p := range written {
		fmt.Fprintf(stdout, "  installed: %s\n", p)
	}
	for _, p := range kept {
		fmt.Fprintf(stdout, "  kept:      %s (use --force to overwrite)\n", p)
	}
	return nil
}

func installSkillsToRoot(skillsRoot string, list []skills.SkillMeta, force bool) (written, kept []string, err error) {
	for _, meta := range list {
		data, rerr := skills.Read(meta)
		if rerr != nil {
			return written, kept, rerr
		}
		dst := filepath.Join(skillsRoot, meta.Name, "SKILL.md")
		if !force {
			if _, serr := os.Stat(dst); serr == nil {
				kept = append(kept, dst)
				continue
			}
		}
		if merr := os.MkdirAll(filepath.Dir(dst), 0o755); merr != nil {
			return written, kept, merr
		}
		if werr := os.WriteFile(dst, data, 0o644); werr != nil {
			return written, kept, werr
		}
		written = append(written, dst)
	}
	return written, kept, nil
}

func installSkillsGlobal(home string, list []skills.SkillMeta, force bool, stdout io.Writer) error {
	agentsRoot := filepath.Join(home, ".agents", "skills")
	written, kept, err := installSkillsToRoot(agentsRoot, list, force)
	if err != nil {
		return err
	}
	for _, p := range written {
		fmt.Fprintf(stdout, "  installed: %s\n", p)
	}
	for _, p := range kept {
		fmt.Fprintf(stdout, "  kept:      %s (use --force to overwrite)\n", p)
	}

	// Link into Claude Code and Antigravity global skill dirs when their parent
	// config directories exist.
	linkDirs := []string{
		filepath.Join(home, ".claude", "skills"),
		filepath.Join(home, ".gemini", "config", "skills"),
	}
	for _, linkParent := range linkDirs {
		if _, err := os.Stat(filepath.Dir(linkParent)); errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err := os.MkdirAll(linkParent, 0o755); err != nil {
			return err
		}
		for _, meta := range list {
			target := filepath.Join(agentsRoot, meta.Name)
			linkPath := filepath.Join(linkParent, meta.Name)
			if _, err := os.Lstat(linkPath); err == nil {
				if !force {
					continue
				}
				_ = os.RemoveAll(linkPath)
			}
			relTarget, err := filepath.Rel(linkParent, target)
			if err != nil {
				relTarget = target
			}
			if err := os.Symlink(relTarget, linkPath); err != nil {
				return err
			}
			fmt.Fprintf(stdout, "  linked:    %s -> %s\n", linkPath, relTarget)
		}
	}
	return nil
}
