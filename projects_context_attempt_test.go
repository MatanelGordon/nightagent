package main

import (
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// contextLines are the lines of the step log about the context folder that is
// not given. They belong to an attempt, so they stand behind its first line.
func contextLines(t *testing.T, p *placeRun) []string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(p.s.folder("results"), p.j.run, ".state", p.j.step+".log"))
	must(t, err)
	var lines []string
	begun := false
	for line := range strings.Lines(string(b)) {
		begun = begun || strings.HasPrefix(line, "[NightAgent] attempt at ")
		if text, ok := strings.CutPrefix(line, "[NightAgent] The context folder of the project is not given: "); ok {
			lines = append(lines, strings.TrimSuffix(text, "\n"))
			if !begun {
				t.Errorf("the line %q stands before the attempt", line)
			}
		}
	}
	return lines
}

// toldRun is a placeRun whose harness writes down what it got, with a night
// note and a continue prompt that have all placeholders.
func toldRun(t *testing.T, raw string) *placeRun {
	t.Helper()
	texts := t.TempDir()
	note, goOn := filepath.Join(texts, "note.txt"), filepath.Join(texts, "continue.txt")
	write(t, note, "Note {project} {project_context} {context}")
	write(t, goOn, "Go on {project} {project_context} {context}")
	return newPlaceRun(t, raw, toldConfig(t, func(c config) {
		c["harness"]["command"] = append(c["harness"]["command"].([]string), "--note", "{night_note}")
		c["harness"]["dir_args"] = []string{"--add-dir", "{dir}"}
		c["harness"]["night_note"], c["harness"]["continue_prompt"] = note, goOn
	}))
}

// withContext gives the project shop this context.
func (p *placeRun) withContext(folder string) {
	shop := shopAt(p.folder)
	shop.Context = folder
	p.setProjects(shop)
}

// addDirs are the folders that the harness got with a flag, in order.
func (got told) addDirs() []string {
	var folders []string
	for i, arg := range got.args {
		if arg == "--add-dir" {
			folders = append(folders, got.args[i+1])
		}
	}
	return folders
}

func staleVariables(t *testing.T) {
	t.Helper()
	for _, name := range []string{"NIGHTAGENT_FILES_DIR", "NIGHTAGENT_CONTEXT_DIR", "NIGHTAGENT_PROJECT", "NIGHTAGENT_PROJECT_CONTEXT_DIR"} {
		t.Setenv(name, "stale")
	}
}

func wantTold(t *testing.T, got told, prompt, note string, folders []string, env map[string]string) {
	t.Helper()
	if text := got.after("-p"); text != prompt {
		t.Errorf("the prompt is %q, want %q", text, prompt)
	}
	if text := got.after("--note"); text != note {
		t.Errorf("the night note is %q, want %q", text, note)
	}
	if dirs := got.addDirs(); !reflect.DeepEqual(dirs, folders) {
		t.Errorf("the flags name %q, want %q", dirs, folders)
	}
	if !maps.Equal(got.env, env) {
		t.Errorf("the environment has %v, want %v", got.env, env)
	}
}

// Everything that one attempt tells the harness, in a new session and in one
// that goes on, with and without the shared context beside that of the project.
func TestProjectContextTold(t *testing.T) {
	t.Run("alone", func(t *testing.T) {
		staleVariables(t)
		p := toldRun(t, promptWith("project: shop", "Work"))
		folder := elsewhereFilled(t)
		p.withContext(folder)
		first := p.attempt(t.Context())
		harnessGiven(t, first)
		p.in.session = first.session
		harnessGiven(t, p.attempt(t.Context()))
		got := tellings(t)
		env := map[string]string{"NIGHTAGENT_PROJECT": "shop", "NIGHTAGENT_PROJECT_CONTEXT_DIR": folder}
		note := "Note Web shop " + folder + " {context}"
		wantTold(t, got[0], "Reference files for the project Web shop are in "+folder+".\n\nWork", note, []string{folder}, env)
		wantTold(t, got[1], "Go on Web shop "+folder+" {context}", note, []string{folder}, env)
		if lines := contextLines(t, p); len(lines) != 0 {
			t.Errorf("the step log says %q", lines)
		}
	})
	t.Run("beside the shared one", func(t *testing.T) {
		p := toldRun(t, promptWith("project: shop", "Work"))
		shared, folder := filled(t, contextFolder(p.s)), elsewhereFilled(t)
		p.withContext(folder)
		harnessGiven(t, p.attempt(t.Context()))
		wantTold(t, tellings(t)[0],
			"Shared reference files for every prompt are in "+shared+".\nReference files for the project Web shop are in "+folder+".\n\nWork",
			"Note Web shop "+folder+" "+shared, []string{shared, folder},
			map[string]string{"NIGHTAGENT_PROJECT": "shop", "NIGHTAGENT_CONTEXT_DIR": shared, "NIGHTAGENT_PROJECT_CONTEXT_DIR": folder})
	})
	t.Run("in the text of the prompt", func(t *testing.T) {
		p := toldRun(t, promptWith("project: shop", "For {project}, read {project_context}"))
		folder := elsewhereFilled(t)
		p.withContext(folder)
		harnessGiven(t, p.attempt(t.Context()))
		if got, want := tellings(t)[0].after("-p"), "For Web shop, read "+folder; got != want {
			t.Errorf("the prompt is %q, want %q", got, want)
		}
	})
	t.Run("a project without one", func(t *testing.T) {
		staleVariables(t)
		p := toldRun(t, promptWith("project: shop", "Work for {project}"))
		got := captureEvents(t)
		harnessGiven(t, p.attempt(t.Context()))
		wantTold(t, tellings(t)[0], "Work for Web shop", "Note Web shop {project_context} {context}", nil, map[string]string{"NIGHTAGENT_PROJECT": "shop"})
		if found := got.named("prompt.context_unavailable"); len(found) != 0 || len(contextLines(t, p)) != 0 {
			t.Errorf("events %+v, lines %q", found, contextLines(t, p))
		}
	})
	t.Run("a prompt without a project", func(t *testing.T) {
		staleVariables(t)
		p := toldRun(t, "Work on {project} in {project_context}")
		p.withContext(elsewhereFilled(t))
		harnessGiven(t, p.attempt(t.Context()))
		wantTold(t, tellings(t)[0], "Work on {project} in {project_context}", "Note {project} {project_context} {context}", nil, map[string]string{})
	})
}

// A context that cannot be given is told once, and the harness runs without it.
func TestProjectContextNotGiven(t *testing.T) {
	notGiven := func(t *testing.T, folder string) ([]string, []record, string) {
		t.Helper()
		staleVariables(t)
		p := toldRun(t, promptWith("project: shop", "Work"))
		if folder == "" {
			folder = configFolder(p.s)
		}
		p.withContext(folder)
		got := captureEvents(t)
		harnessGiven(t, p.attempt(t.Context()))
		wantTold(t, tellings(t)[0], "Work", "Note Web shop {project_context} {context}", nil, map[string]string{"NIGHTAGENT_PROJECT": "shop"})
		for _, r := range got.named("prompt.context_unavailable") {
			if r.Run != p.j.run || r.Step != p.j.step {
				t.Errorf("the event is about %s %s", r.Run, r.Step)
			}
		}
		return contextLines(t, p), got.named("prompt.context_unavailable"), folder
	}
	t.Run("refused", func(t *testing.T) {
		lines, found, folder := notGiven(t, "")
		if len(lines) != 1 || !strings.Contains(lines[0], "its context folder "+folder+" is not allowed: NightAgent uses this folder itself") {
			t.Fatalf("the step log says %q", lines)
		}
		if len(found) != 1 || !is(found[0], "project", "shop") || !is(found[0], "why", "own_folder") || !is(found[0], "file", folder) || fieldText(found[0].Data["err"]) != lines[0] {
			t.Errorf("events: %+v", found)
		}
	})
	t.Run("empty", func(t *testing.T) {
		lines, found, folder := notGiven(t, t.TempDir())
		if len(lines) != 1 || !strings.Contains(lines[0], folder) || len(found) != 0 {
			t.Errorf("the step log says %q, events %+v", lines, found)
		}
	})
}

// A new session in place of a lost one gets the context of the folder that the
// project has by then, and the options that the attempt began with.
func TestProjectContextLostSession(t *testing.T) {
	p := toldRun(t, promptWith("project: shop", "Work"))
	shop := shopAt(p.folder)
	shop.Context, shop.Defaults.Model, shop.Defaults.ExtraArgs = "docs", "first", []string{"--first"}
	before := filled(t, filepath.Join(p.folder, "docs"))
	p.setProjects(shop)
	moved := shop
	moved.Path = projectFolderIn(t, p.s, "moved")
	moved.Defaults = projectDefaults{Model: "second", ExtraArgs: []string{"--second"}}
	after := filled(t, filepath.Join(moved.Path, "docs"))
	onEvent(t, "step.session_lost", func() { p.setProjects(moved) })
	p.in.session = "gone"
	harnessGiven(t, p.attempt(t.Context()))
	got := tellings(t)
	if len(got) != 2 {
		t.Fatalf("the harness was started %d times", len(got))
	}
	env := func(folder string) map[string]string {
		return map[string]string{"NIGHTAGENT_PROJECT": "shop", "NIGHTAGENT_PROJECT_CONTEXT_DIR": folder}
	}
	wantTold(t, got[0], "Go on Web shop "+before+" {context}", "Note Web shop "+before+" {context}", []string{before}, env(before))
	wantTold(t, got[1], "Reference files for the project Web shop are in "+after+".\n\nWork", "Note Web shop "+after+" {context}", []string{after}, env(after))
	for i, start := range got {
		if start.after("--model") != "first" || start.after("first") != "--first" || strings.Contains(strings.Join(start.args, " "), "second") {
			t.Errorf("start %d has the flags %q", i+1, start.args)
		}
	}
}

// A name or a path with a placeholder in it is not filled again.
func TestProjectContextFilledOnce(t *testing.T) {
	p := prompt{ContextPath: "/shared", Project: promptProject{ID: "shop", Name: "{files} {context} {project_context}", Context: "/docs/{project}"}}
	got := withPromptFolders("{project}|{project_context}|{context}|{files}", p)
	if want := "{files} {context} {project_context}|/docs/{project}|/shared|{files}"; got != want {
		t.Errorf("%q, want %q", got, want)
	}
}

// The prompt that uses one of the folders itself gets no files note.
func TestProjectContextNote(t *testing.T) {
	s := quietSettings(t, nil)
	p := prompt{Project: promptProject{ID: "shop", Name: "Web shop", Context: "/docs"}}
	for body, note := range map[string]bool{"Work": true, "Work on {project}": true, "Read {project_context}": false, "Read {context}": false, "Read {files}": false} {
		p.Body = body
		got, err := filesPreamble(s, p, "")
		must(t, err)
		if want := "Reference files for the project Web shop are in /docs."; note && got != want || !note && got != "" {
			t.Errorf("%q: the note is %q", body, got)
		}
	}
	p.Body, p.Project.Context = "Work", ""
	if got, err := filesPreamble(s, p, ""); err != nil || got != "" {
		t.Errorf("a project without a context has the note %q, %v", got, err)
	}
	// Without a value {project_context} stays as it is, so it does not say where the files are.
	for name, told := range map[string]promptProject{"no project": {}, "a project whose context is refused": p.Project} {
		got, err := filesPreamble(s, prompt{Body: "Read {project_context}", FilesPath: "/files", Project: told}, "")
		if err != nil || !strings.HasPrefix(got, "Files for this prompt are in /files.") {
			t.Errorf("%s: the note is %q, %v", name, got, err)
		}
	}
}
