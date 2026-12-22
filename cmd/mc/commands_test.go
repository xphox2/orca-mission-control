package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// runWithStreams runs one command line on the process streams, because some
// commands leave --help to the flag package, which writes to os.Stderr.
func runWithStreams(t *testing.T, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	oldOut, oldErr := os.Stdout, os.Stderr
	defer func() { os.Stdout, os.Stderr = oldOut, oldErr }()
	files := make([]*os.File, 2)
	for i := range files {
		f, err := os.Create(filepath.Join(t.TempDir(), "stream"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		files[i] = f
	}
	os.Stdout, os.Stderr = files[0], files[1]
	code = runMain(args, os.Stdout, os.Stderr)
	texts := make([]string, 2)
	for i, f := range files {
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(f)
		if err != nil {
			t.Fatal(err)
		}
		texts[i] = string(data)
	}
	return code, texts[0], texts[1]
}

// --help prints the usage on stderr, exits with 2 and does nothing else, for
// every command and subcommand in the program's own tables.
func TestHelpOfEveryCommand(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("MC_REPO", "")
	t.Setenv("MC_LOCK_DIR", filepath.Join(dir, "locks"))
	tried := 0
	check := func(args ...string) {
		for _, help := range []string{"--help", "-h"} {
			tried++
			line := append(append([]string{}, args...), help)
			code, out, errOut := runWithStreams(t, line...)
			if code != 2 || out != "" || !strings.Contains(errOut, "Usage") || strings.Contains(errOut, "unknown") {
				t.Errorf("mc %s: exit %d, stdout %q, stderr %q; want 2 and the usage on stderr", strings.Join(line, " "), code, out, errOut)
			}
		}
	}
	check()
	for _, cmd := range commands {
		for _, name := range cmd.names {
			check(name)
			for _, sub := range cmd.subs {
				for _, subName := range sub.names {
					check(name, subName)
				}
			}
		}
	}
	if tried < 2*(1+len(commands)+len(lockCommands)+len(skillsCommands)) {
		t.Errorf("only %d command lines were tried", tried)
	}
	if left, err := os.ReadDir(dir); err != nil || len(left) != 0 {
		t.Errorf("--help left files behind: %v, %v", left, err)
	}
}

// The usage text and the tables name the same commands.
func TestUsageNamesEveryCommand(t *testing.T) {
	var text strings.Builder
	usage(&text)
	for _, cmd := range commands {
		if !strings.Contains(text.String(), "\n  mc "+cmd.names[0]) {
			t.Errorf("the usage does not name %q", cmd.names[0])
		}
	}
}

// A command line without --help still works as before.
func TestCommandsWithoutFlags(t *testing.T) {
	for _, tt := range []struct {
		args []string
		code int
		want string // on stdout, or on stderr when the code is not 0
	}{
		{[]string{"version"}, 0, "mc " + Version},
		{[]string{"-v"}, 0, "mc " + Version},
		{[]string{"themes"}, 0, "Built-in Orca Mission Control themes:"},
		{[]string{"skills"}, 0, "Built-in Orca Mission Control skills:"},
		{[]string{"skills", "list"}, 0, "Built-in Orca Mission Control skills:"},
		{[]string{"skills", "nope"}, 1, "unknown skills subcommand"},
		{[]string{"nope"}, 1, "unknown command"},
		{[]string{"lock", "nope"}, 2, "unknown subcommand"},
		{nil, 2, "Usage:"},
	} {
		code, out, errOut := runWithStreams(t, tt.args...)
		said := out
		if tt.code != 0 {
			said = errOut
		}
		if code != tt.code || !strings.Contains(said, tt.want) {
			t.Errorf("mc %v: exit %d, stdout %q, stderr %q; want %d and %q", tt.args, code, out, errOut, tt.code, tt.want)
		}
	}
}
