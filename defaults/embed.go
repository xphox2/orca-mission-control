// Package defaults embeds the built-in studio themes (rosters, workstation
// labels, and matching skill IDs) so Mission Control works out of the box
// across Unreal Game, Reverse Engineering, App Dev, and DevOps/Infra projects.
package defaults

import (
	_ "embed"
	"encoding/json"
	"strings"

	"github.com/xphox2/orca-mission-control/internal/model"
)

// Theme IDs supported out of the box.
const (
	ThemeUnrealGame         = "unreal-game"
	ThemeReverseEngineering = "reverse-engineering"
	ThemeAppDev             = "app-dev"
	ThemeDevOpsInfra        = "devops-infra"
)

//go:embed roles.unreal.json
var UnrealRolesJSON []byte

//go:embed roles.reverse-engineering.json
var ReverseEngineeringRolesJSON []byte

//go:embed roles.app-dev.json
var AppDevRolesJSON []byte

//go:embed roles.devops-infra.json
var DevOpsInfraRolesJSON []byte

// ThemeSpec describes one built-in studio preset.
type ThemeSpec struct {
	ID                 string
	Name               string
	Description        string
	DefaultWorkstation string
	DefaultCompute     string
	DefaultLeadRole    string
	SkillName          string
	RolesJSON          []byte
}

// Themes returns all built-in studio themes in display order.
func Themes() []ThemeSpec {
	return []ThemeSpec{
		{
			ID:                 ThemeUnrealGame,
			Name:               "Unreal Game Studio",
			Description:        "UE5 C++/Blueprints, Graphics/Art, PIE QA, and shared Unreal Editor lock",
			DefaultWorkstation: "Unreal Editor",
			DefaultCompute:     "Local Rack",
			DefaultLeadRole:    "executive",
			SkillName:          "orca-unreal-game",
			RolesJSON:          UnrealRolesJSON,
		},
		{
			ID:                 ThemeReverseEngineering,
			Name:               "Reverse Engineering Lab",
			Description:        "Static binary/web analysis, Frida/GDB runtime lab, and clean-room reconstruction",
			DefaultWorkstation: "Disassembly Rig",
			DefaultCompute:     "Analysis Cluster",
			DefaultLeadRole:    "re-lead",
			SkillName:          "orca-reverse-engineering",
			RolesJSON:          ReverseEngineeringRolesJSON,
		},
		{
			ID:                 ThemeAppDev,
			Name:               "Application Development Studio",
			Description:        "Full-stack backend/API, frontend/UX design, E2E QA, and staging preview rig",
			DefaultWorkstation: "Staging Preview",
			DefaultCompute:     "Build Cluster",
			DefaultLeadRole:    "prod-lead",
			SkillName:          "orca-app-dev",
			RolesJSON:          AppDevRolesJSON,
		},
		{
			ID:                 ThemeDevOpsInfra,
			Name:               "Infrastructure & Ops Command",
			Description:        "IaC/Terraform, Kubernetes, security hardening, and SRE reliability ops",
			DefaultWorkstation: "Cluster Console",
			DefaultCompute:     "Worker Nodes",
			DefaultLeadRole:    "ops-lead",
			SkillName:          "orca-devops-infra",
			RolesJSON:          DevOpsInfraRolesJSON,
		},
	}
}

// NormalizeTheme resolves aliases and defaults empty/unknown values to unreal-game.
func NormalizeTheme(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "unreal", "unreal-game", "ue5", "game":
		return ThemeUnrealGame
	case "re", "reveng", "reverse", "reverse-engineering", "binary":
		return ThemeReverseEngineering
	case "app", "app-dev", "appdev", "web", "fullstack", "software":
		return ThemeAppDev
	case "devops", "devops-infra", "infra", "ops", "sre", "cloud":
		return ThemeDevOpsInfra
	default:
		return ""
	}
}

// Theme returns the ThemeSpec for id (accepting aliases). Unknown non-empty
// IDs return ok=false; empty ID returns the default Unreal Game theme.
func Theme(id string) (ThemeSpec, bool) {
	norm := NormalizeTheme(id)
	if norm == "" {
		return ThemeSpec{}, false
	}
	for _, t := range Themes() {
		if t.ID == norm {
			return t, true
		}
	}
	return ThemeSpec{}, false
}

// RolesForTheme returns a fresh copy of the embedded roster for a theme ID.
func RolesForTheme(themeID string) ([]model.Department, error) {
	spec, ok := Theme(themeID)
	if !ok {
		spec, _ = Theme(ThemeUnrealGame)
	}
	var f struct {
		Departments []model.Department `json:"departments"`
	}
	if err := json.Unmarshal(spec.RolesJSON, &f); err != nil {
		return nil, err
	}
	return f.Departments, nil
}

// UnrealRoles returns a fresh copy of the default Unreal Engine studio roster.
func UnrealRoles() ([]model.Department, error) {
	return RolesForTheme(ThemeUnrealGame)
}
