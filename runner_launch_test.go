package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestLaunchError keeps apart the causes that the system reports with the same
// words when a program does not start.
func TestLaunchError(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "missing")
	file := filepath.Join(dir, "file")
	write(t, file, "no folder")
	script := filepath.Join(dir, "script")
	write(t, script, "#!"+missing+"\n")
	must(t, os.Chmod(script, 0700))
	for name, test := range map[string]struct {
		program, dir string
		want         []string
	}{
		"missing folder":      {"sh", missing, []string{"folder", missing, "does not exist", "workdir"}},
		"folder is a file":    {"sh", file, []string{"folder", file, "is not a folder", "workdir"}},
		"missing program":     {missing, dir, []string{"program", missing, "does not exist", "harness.command"}},
		"missing interpreter": {script, dir, []string{script, "first line"}},
		"program not on PATH": {"nightagent-no-such-program", dir, []string{"executable file not found"}},
	} {
		t.Run(name, func(t *testing.T) {
			o := execute(context.Background(), []string{test.program}, test.dir, os.Environ(), func(string) {}, func(string) {})
			if o.err == nil || o.started {
				t.Fatalf("started: %+v", o)
			}
			got := o.err.Error()
			for _, want := range test.want {
				if !strings.Contains(got, want) {
					t.Errorf("%q does not say %q", got, want)
				}
			}
			if strings.Contains(got, "fork/exec") {
				t.Errorf("raw system text: %q", got)
			}
		})
	}
}
