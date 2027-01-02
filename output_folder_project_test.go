package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// outputFolderPlaces are the rows of TestOutputFolder for a prompt with a
// project or a workdir. The setting would give every one of them a note.
func outputFolderPlaces(t *testing.T) {
	const setting, body = "/tmp/night", "Write to {output_dir}/a.txt"
	own, work := t.TempDir(), t.TempDir()
	p := newPlaceRun(t, "Work", func(c config) { c["harness"]["output_dir"] = setting })
	cart, home := filepath.Join(p.folder, "packages", "cart"), filepath.Dir(p.s.file)
	must(t, os.MkdirAll(cart, 0700))
	must(t, os.MkdirAll(filepath.Join(home, "relative"), 0700))
	const project = "project: shop\n"
	for name, test := range map[string]struct {
		front, folder string
		note          bool
	}{
		"a project":                         {project, p.folder, false},
		"a project and a workdir":           {project + "workdir: packages/cart", cart, false},
		"a project and an output_dir":       {project + "output_dir: " + own, p.folder, false},
		"a project and an empty output_dir": {project + "output_dir:", p.folder, false},
		"a workdir":                         {"workdir: " + work, work, false},
		"a relative workdir":                {"workdir: relative", filepath.Join(home, "relative"), false},
		"a workdir and an empty output_dir": {"workdir: " + work + "\noutput_dir:", work, false},
		"a workdir and an output_dir":       {"workdir: " + work + "\noutput_dir: " + own, own, true},
		"an empty project":                  {"project:", setting, true},
	} {
		t.Run(name, func(t *testing.T) {
			want := "Work"
			if test.note {
				want = noteFor(test.folder) + "\n\nWork"
			}
			p.prompt(t, promptWith(test.front, "Work"))
			if got := harnessGiven(t, p.attempt(t.Context())); got != want {
				t.Errorf("the note: given %q, want %q", got, want)
			}
			if state := savedStep(t, p.s, p.j); strings.Contains(state, "output") != test.note {
				t.Errorf("the note: run.json %s", state)
			}
			p.prompt(t, promptWith(test.front, body))
			if got, want := harnessGiven(t, p.attempt(t.Context())), "Write to "+test.folder+"/a.txt"; got != want {
				t.Errorf("the placeholder: given %q, want %q", got, want)
			}
			if state := savedStep(t, p.s, p.j); strings.Contains(state, "told_output") != test.note {
				t.Errorf("the placeholder: run.json %s", state)
			}
		})
	}
	t.Run("the folder of the setting is not checked for a project", func(t *testing.T) {
		before := p.s.values["harness"]["output_dir"]
		defer func() { p.s.values["harness"]["output_dir"] = before }()
		p.s.values["harness"]["output_dir"] = filepath.Join(folderPath(p.s, "inbox"), "x") // refused
		p.prompt(t, promptWith(project, body))
		if got := harnessGiven(t, p.attempt(t.Context())); got != "Write to "+p.folder+"/a.txt" {
			t.Errorf("given %q", got)
		}
	})
	t.Run("a folder whose name a later placeholder could change", func(t *testing.T) {
		for _, name := range []string{"{branch}", "a}", "line\nbreak"} {
			odd := filepath.Join(own, name)
			must(t, os.MkdirAll(odd, 0700))
			p.prompt(t, promptWith("workdir: "+strconv.Quote(odd), body))
			if got := harnessGiven(t, p.attempt(t.Context())); got != body {
				t.Errorf("a workdir %q: given %q", name, got)
			}
			p.setProjects(shopAt(resolvedFolder(odd)))
			p.prompt(t, promptWith(project, body))
			if got := harnessGiven(t, p.attempt(t.Context())); got != body {
				t.Errorf("a project %q: given %q", name, got)
			}
		}
	})
	t.Run("a workdir behind nightagent-ssh is on another machine", func(t *testing.T) {
		wrapper := placeHarnessAt(t, "nightagent-ssh")
		p := newPlaceRun(t, promptWith("workdir: "+work, body), func(c config) { c["harness"]["command"] = []string{wrapper, "-p", "{prompt}"} })
		if got := harnessGiven(t, p.attempt(t.Context())); got != body {
			t.Errorf("given %q", got)
		}
		p.prompt(t, promptWith("workdir: "+work+"\noutput_dir: "+own, body))
		if got := harnessGiven(t, p.attempt(t.Context())); got != "Write to "+own+"/a.txt" {
			t.Errorf("its own output_dir: given %q", got)
		}
	})
}
