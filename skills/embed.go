// Package skills embeds the portable SKILL.md packs for Orca Mission Control
// and each built-in studio theme so `mc init` and `mc skills install` work from
// a single self-contained binary with zero external files required.
package skills

import (
	"embed"
	"io/fs"
	"sort"
	"strings"
)

//go:embed orca-mission-control/SKILL.md orca-unreal-game/SKILL.md orca-reverse-engineering/SKILL.md orca-app-dev/SKILL.md orca-devops-infra/SKILL.md
var Files embed.FS

// SkillMeta describes one embedded skill directory.
type SkillMeta struct {
	Name        string
	Theme       string // associated theme ID, or "" for core skill
	Summary     string
	RelMarkdown string // path inside Files
}

// All returns all built-in skills in display order.
func All() []SkillMeta {
	return []SkillMeta{
		{
			Name:        "orca-mission-control",
			Theme:       "",
			Summary:     "Core Mission Control setup, worker dispatch, presence hooks, locks, and public-repo safety",
			RelMarkdown: "orca-mission-control/SKILL.md",
		},
		{
			Name:        "orca-unreal-game",
			Theme:       "unreal-game",
			Summary:     "Unreal Engine 5 studio workflow: roles, editor & commandlet locks, C++/BP & asset discipline",
			RelMarkdown: "orca-unreal-game/SKILL.md",
		},
		{
			Name:        "orca-reverse-engineering",
			Theme:       "reverse-engineering",
			Summary:     "Reverse engineering lab workflow: static/dynamic triage, evidence ledger, rig locks, clean-room reconstruction",
			RelMarkdown: "orca-reverse-engineering/SKILL.md",
		},
		{
			Name:        "orca-app-dev",
			Theme:       "app-dev",
			Summary:     "Full-stack application studio workflow: API contracts, parallel FE/BE batches, staging lock, E2E QA",
			RelMarkdown: "orca-app-dev/SKILL.md",
		},
		{
			Name:        "orca-devops-infra",
			Theme:       "devops-infra",
			Summary:     "Infrastructure & SRE ops workflow: plan/dry-run gates, cluster locks, secret hygiene, SLO verification",
			RelMarkdown: "orca-devops-infra/SKILL.md",
		},
	}
}

// Find returns the SkillMeta matching name (case-insensitive).
func Find(name string) (SkillMeta, bool) {
	want := strings.ToLower(strings.TrimSpace(name))
	for _, s := range All() {
		if s.Name == want {
			return s, true
		}
	}
	return SkillMeta{}, false
}

// ForTheme returns the core skill plus the domain skill for themeID.
func ForTheme(themeID string) []SkillMeta {
	var out []SkillMeta
	for _, s := range All() {
		if s.Theme == "" || s.Theme == themeID {
			out = append(out, s)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].Theme < out[j].Theme
	})
	return out
}

// Read returns the raw SKILL.md bytes for a skill.
func Read(s SkillMeta) ([]byte, error) {
	return fs.ReadFile(Files, s.RelMarkdown)
}
