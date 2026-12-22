package main

import (
	"bytes"
	"flag"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xphox2/orca-mission-control/internal/model"
)

// captureLog collects what the code logs while fn runs.
func captureLog(t *testing.T, fn func()) string {
	t.Helper()
	var buf bytes.Buffer
	old := log.Writer()
	oldFlags := log.Flags()
	log.SetOutput(&buf)
	log.SetFlags(0)
	defer func() {
		log.SetOutput(old)
		log.SetFlags(oldFlags)
	}()
	fn()
	return buf.String()
}

// A --repo without mission-control/roles.json must not stop the server: the
// dashboard starts with an empty roster and says so once.
func TestLoadRolesMissingDefaultFileIsNotAnError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "roles.json")
	var (
		departments []model.Department
		err         error
	)
	out := captureLog(t, func() {
		departments, err = loadRoles(path, false)
	})
	if err != nil {
		t.Fatalf("loadRoles: %v", err)
	}
	if len(departments) != 0 {
		t.Fatalf("departments = %+v, want none", departments)
	}
	if !strings.Contains(out, "empty roster") || !strings.Contains(out, path) {
		t.Fatalf("log = %q, want one line naming the path and the empty roster", out)
	}
	if strings.Count(out, "\n") != 1 {
		t.Fatalf("log = %q, want exactly one line", out)
	}
}

// A roles.json that was asked for explicitly must be there: the caller named
// it, so a missing file is an error.
func TestLoadRolesMissingExplicitFileIsAnError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "roles.json")
	var err error
	captureLog(t, func() {
		_, err = loadRoles(path, true)
	})
	if err == nil {
		t.Fatal("a missing roles.json that was asked for must be an error")
	}
	if !strings.Contains(err.Error(), path) {
		t.Errorf("err = %v, want it to name the path", err)
	}
}

// A roles.json that cannot be parsed is an error either way.
func TestLoadRolesBrokenFileIsAnError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "roles.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o644); err != nil {
		t.Fatalf("writing roles.json: %v", err)
	}
	for _, required := range []bool{false, true} {
		var err error
		captureLog(t, func() {
			_, err = loadRoles(path, required)
		})
		if err == nil {
			t.Errorf("required=%t: a broken roles.json must be an error", required)
		}
	}
}

// A good roles.json is read as before.
func TestLoadRolesReadsTheFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "roles.json")
	body := `{"departments":[{"id":"qa","name":"Quality Assurance","roles":[{"id":"qa-lead","name":"QA Lead"}]}]}`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatalf("writing roles.json: %v", err)
	}
	departments, err := loadRoles(path, true)
	if err != nil {
		t.Fatalf("loadRoles: %v", err)
	}
	if len(departments) != 1 || departments[0].ID != "qa" || len(departments[0].Roles) != 1 {
		t.Fatalf("departments = %+v", departments)
	}
	if departments[0].Roles[0].ID != "qa-lead" {
		t.Fatalf("roles = %+v", departments[0].Roles)
	}
}

// The --roles flag is only "given" when it is on the command line.
func TestRolesGiven(t *testing.T) {
	newFlags := func(args ...string) *flag.FlagSet {
		flags := flag.NewFlagSet("serve", flag.ContinueOnError)
		flags.String("roles", "", "")
		flags.String("addr", "", "")
		if err := flags.Parse(args); err != nil {
			t.Fatalf("parsing %v: %v", args, err)
		}
		return flags
	}
	if rolesGiven(newFlags()) {
		t.Error("rolesGiven must be false when --roles was not given")
	}
	if !rolesGiven(newFlags("--roles", "somewhere/roles.json")) {
		t.Error("rolesGiven must be true when --roles was given")
	}
	if rolesGiven(newFlags("--addr", "127.0.0.1:1")) {
		t.Error("rolesGiven must be false for another flag")
	}
}
