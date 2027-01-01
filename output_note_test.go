package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestOutputNote(t *testing.T) {
	s := quietSettings(t, func(c config) { c["harness"]["output_dir"] = "/tmp/night" })
	note := strings.ReplaceAll(outputNoteText, "{output_dir}", "/tmp/night")

	t.Run("note before the join note", func(t *testing.T) {
		if got := outputNote(s, prompt{Body: "Do work"}, "Join parents"); got != note+"\n\nJoin parents" {
			t.Fatalf("output note: %q", got)
		}
		if got := outputNote(s, prompt{Body: "Do work"}, ""); got != note {
			t.Fatalf("output note alone: %q", got)
		}
	})
	t.Run("files note first", func(t *testing.T) {
		p := prompt{Body: "Do work", FilesPath: "/archive/files"}
		got, err := filesPreamble(s, p, outputNote(s, p, "Join parents"))
		must(t, err)
		files, output, join := strings.Index(got, "/archive/files"), strings.Index(got, note), strings.Index(got, "Join parents")
		if files < 0 || output < files || join < output {
			t.Fatalf("order of the notes: %q", got)
		}
	})
	t.Run("own workdir", func(t *testing.T) {
		p := prompt{Body: "Do work in {output_dir}", Options: overrides{Workdir: "/srv/code"}}
		if got := outputNote(s, p, "after"); got != "after" {
			t.Fatalf("a prompt with a workdir got a note: %q", got)
		}
		if got := withOutputDir(s, p).Body; got != p.Body {
			t.Fatalf("a prompt with a workdir was changed: %q", got)
		}
	})
	t.Run("placeholder", func(t *testing.T) {
		p := prompt{Body: "Write to {output_dir}/a.txt"}
		if got := outputNote(s, p, ""); got != "" {
			t.Fatalf("a prompt that names the folder got a note: %q", got)
		}
		if got := withOutputDir(s, p).Body; got != "Write to /tmp/night/a.txt" {
			t.Fatalf("placeholder: %q", got)
		}
	})
	t.Run("unset", func(t *testing.T) {
		off := quietSettings(t, nil)
		p := prompt{Body: "Write to {output_dir}"}
		if got := outputNote(off, prompt{Body: "Do work"}, "after"); got != "after" {
			t.Fatalf("no setting, but a note: %q", got)
		}
		if got := withOutputDir(off, p).Body; got != p.Body {
			t.Fatalf("no setting, but the body changed: %q", got)
		}
	})
}

// outputAttempt runs the first step of a new run once and returns what the fake
// harness was given, the step as run.json has it, and the report facts.
func outputAttempt(t *testing.T, s *settings, session string) (string, string) {
	t.Helper()
	e := idleEngine(t, s)
	r := persistedGraphRun(t, e, s)
	first := r.Steps[0]
	o, _ := e.attempt(context.Background(), job{r.ID, first.Name}, s, attemptInput{session: session, at: time.Now(), cancel: func(error) {}})
	if o.err != nil || o.session == "" {
		t.Fatalf("attempt: session %q, %v", o.session, o.err)
	}
	given, err := os.ReadFile(filepath.Join(os.Getenv("FAKE_CLAUDE_STATE"), o.session))
	must(t, err)
	state, err := os.ReadFile(filepath.Join(s.folder("results"), r.ID, ".state", "run.json"))
	must(t, err)
	return string(given), string(state)
}

func TestOutputDirAttempt(t *testing.T) {
	t.Run("unset", func(t *testing.T) {
		given, state := outputAttempt(t, quietSettings(t, nil), "")
		if strings.TrimRight(given, "\n") != "Left" {
			t.Fatalf("without the setting the harness was given %q", given)
		}
		if strings.Contains(state, "output_dir") {
			t.Fatalf("without the setting run.json names output_dir: %s", state)
		}
	})
	t.Run("set", func(t *testing.T) {
		given, state := outputAttempt(t, quietSettings(t, func(c config) { c["harness"]["output_dir"] = "/tmp/night" }), "")
		if want := strings.ReplaceAll(outputNoteText, "{output_dir}", "/tmp/night") + "\n\nLeft"; strings.TrimRight(given, "\n") != want {
			t.Fatalf("the harness was given %q, want %q", given, want)
		}
		if !strings.Contains(state, `"output_dir": "/tmp/night"`) && !strings.Contains(state, `"output_dir":"/tmp/night"`) {
			t.Fatalf("run.json does not name the folder: %s", state)
		}
	})
	t.Run("lost session", func(t *testing.T) {
		// The harness no longer has the saved session: the fresh one gets the note.
		given, state := outputAttempt(t, quietSettings(t, func(c config) { c["harness"]["output_dir"] = "/tmp/night" }), "gone")
		if !strings.HasPrefix(given, strings.ReplaceAll(outputNoteText, "{output_dir}", "/tmp/night")) {
			t.Fatalf("the fresh session was given %q", given)
		}
		if !strings.Contains(state, "/tmp/night") {
			t.Fatalf("run.json does not name the folder: %s", state)
		}
	})
	t.Run("resumed session", func(t *testing.T) {
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		r := persistedGraphRun(t, e, s)
		j := job{r.ID, r.Steps[0].Name}
		first, _ := e.attempt(context.Background(), j, s, attemptInput{at: time.Now(), cancel: func(error) {}})
		if first.err != nil || first.session == "" {
			t.Fatalf("first attempt: session %q, %v", first.session, first.err)
		}
		// The folder is set only now: the session that goes on was never told it.
		s.values["harness"]["output_dir"] = "/tmp/night"
		o, _ := e.attempt(context.Background(), j, s, attemptInput{session: first.session, at: time.Now(), cancel: func(error) {}})
		if o.err != nil || o.session != first.session {
			t.Fatalf("resumed attempt: session %q, want %q, %v", o.session, first.session, o.err)
		}
		given, err := os.ReadFile(filepath.Join(os.Getenv("FAKE_CLAUDE_STATE"), o.session))
		must(t, err)
		state, err := os.ReadFile(filepath.Join(s.folder("results"), r.ID, ".state", "run.json"))
		must(t, err)
		if strings.Contains(string(given), "/tmp/night") || strings.Contains(string(state), "output_dir") {
			t.Fatalf("a resumed session got the note or the folder: %q, %s", given, state)
		}
	})
}

func TestOutputDirValidation(t *testing.T) {
	with := func(value string) error {
		s := quietSettings(t, nil)
		s.values["harness"]["output_dir"] = strings.ReplaceAll(value, "{config}", filepath.Dir(s.file))
		return validateOutputDir(s)
	}
	for _, value := range []string{"", "/tmp", "/tmp/night", "out", "{config}/out"} {
		if err := with(value); err != nil {
			t.Errorf("%q was refused: %v", value, err)
		}
	}
	for name, value := range map[string]string{
		"parent":        "../out",
		"parent inside": "/tmp/a/../b",
		"newline":       "/tmp/a\nb",
		"control":       "/tmp/a\x07",
		"long":          "/" + strings.Repeat("a", 1024),
		"inbox":         "share/inbox",
		"inside inbox":  "share/inbox/new",
		"results":       "{config}/share/results/x",
		"share":         "share",
		"other case":    "Share/Inbox",
		"configuration": "{config}",
		"line break":    "/tmp/a\u2028b",
		"paragraph":     "/tmp/a\u2029b",
		"bidi override": "/tmp/a\u202eb",
		"placeholder":   "/tmp/{files}",
		"closing brace": "/tmp/a}",
	} {
		err := with(value)
		if err == nil || !strings.HasPrefix(err.Error(), "harness.output_dir") {
			t.Errorf("%s: %q gave %v", name, value, err)
		}
	}
}

func TestOutputDirValidationLinks(t *testing.T) {
	s := quietSettings(t, nil)
	home := filepath.Dir(s.file)
	must(t, os.MkdirAll(folderPath(s, "inbox"), 0o755))
	must(t, os.Symlink(folderPath(s, "inbox"), filepath.Join(home, "out")))
	for _, value := range []string{"out", "out/new", filepath.Join(home, "out")} {
		s.values["harness"]["output_dir"] = value
		if err := validateOutputDir(s); err == nil || !strings.HasPrefix(err.Error(), "harness.output_dir") {
			t.Errorf("a link into the inbox, %q, gave %v", value, err)
		}
	}
}

// linkOrSkip makes a symbolic link, or skips the test where none can be made.
func linkOrSkip(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}
}

// A link whose target is not there yet cannot be followed, so nothing says
// where the folder will be once the target is made: it is refused.
func TestOutputDirValidationDanglingLinks(t *testing.T) {
	s := quietSettings(t, nil)
	home := filepath.Dir(s.file)
	must(t, os.MkdirAll(filepath.Join(home, "real"), 0o755))
	linkOrSkip(t, filepath.Join(home, "later"), filepath.Join(home, "out"))
	linkOrSkip(t, filepath.Join(home, "share", "not-yet"), filepath.Join(home, "real", "deep"))
	linkOrSkip(t, filepath.Join(home, "circle"), filepath.Join(home, "circle"))
	// A link to a link whose target is missing cannot be followed either.
	linkOrSkip(t, filepath.Join(home, "out"), filepath.Join(home, "chain"))
	// A link that can be followed: what is missing behind it is no link.
	linkOrSkip(t, filepath.Join(home, "real"), filepath.Join(home, "good"))
	for _, value := range []string{"out", "out/new", filepath.Join(home, "out"), "real/deep", "real/deep/a/b", "circle/x", "chain", "chain/new"} {
		s.values["harness"]["output_dir"] = value
		if err := validateOutputDir(s); err == nil || !strings.HasPrefix(err.Error(), "harness.output_dir") || !strings.Contains(err.Error(), "symbolic link") {
			t.Errorf("a link without a target, %q, gave %v", value, err)
		}
	}
	// Folders that are simply not there yet, with no link on the way, stay allowed.
	for _, value := range []string{"real/new", "real/new/deeper", "fresh/a/b", "good/new", "good/new/deeper"} {
		s.values["harness"]["output_dir"] = value
		if err := validateOutputDir(s); err != nil {
			t.Errorf("%q was refused: %v", value, err)
		}
	}
	// What the gap allowed: the target is made later and the folder is the inbox.
	must(t, os.MkdirAll(folderPath(s, "inbox"), 0o755))
	linkOrSkip(t, folderPath(s, "inbox"), filepath.Join(home, "share", "not-yet"))
	s.values["harness"]["output_dir"] = "real/deep"
	if err := validateOutputDir(s); err == nil || !strings.HasPrefix(err.Error(), "harness.output_dir") {
		t.Errorf("a chain of links to the inbox gave %v", err)
	}
}

// The Settings page saves through PUT /api/settings: a refused folder comes
// back as the refusal and neither the file nor the running settings take it.
func TestOutputDirRefusedBySettingsAPI(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	home := filepath.Dir(s.file)
	bodies := map[string]string{"the inbox": `{"harness":{"output_dir":"share/inbox"}}`, "a parent": `{"harness":{"output_dir":"../out"}}`}
	if err := os.Symlink(filepath.Join(home, "later"), filepath.Join(home, "out")); err == nil {
		bodies["a link without a target"] = `{"harness":{"output_dir":"out/new"}}`
	}
	for name, body := range bodies {
		response := send(e, "PUT", "/api/settings", body, nil)
		if response.Code != 400 || !strings.Contains(response.Body.String(), "harness.output_dir must") {
			t.Errorf("%s: %d %s", name, response.Code, response.Body)
		}
		if b, err := os.ReadFile(s.file); err == nil && strings.Contains(string(b), "output_dir") {
			t.Errorf("%s: the refused folder was written: %s", name, b)
		}
		if view := send(e, "GET", "/api/settings", "", nil).Body.String(); strings.Contains(view, "share/inbox") || strings.Contains(view, "../out") || strings.Contains(view, "out/new") {
			t.Errorf("%s: the refused folder is in the settings: %s", name, view)
		}
	}
	if response := send(e, "PUT", "/api/settings", `{"harness":{"output_dir":"made"}}`, nil); response.Code != 200 {
		t.Fatalf("a good folder: %d %s", response.Code, response.Body)
	}
	next, err := loadSettings(s.file)
	must(t, err)
	if got := next.str("harness", "output_dir"); got != "made" {
		t.Errorf("after the save the file has %q", got)
	}
}

// A step whose output folder cannot be saved in run.json is not started: the
// attempt returns the error and cancels with errStateNotSaved.
func TestOutputDirNotSaved(t *testing.T) {
	s := quietSettings(t, func(c config) { c["harness"]["output_dir"] = "/tmp/night" })
	e := idleEngine(t, s)
	r := persistedGraphRun(t, e, s)
	// A folder with something in it where run.json belongs: the save cannot replace it.
	must(t, os.Remove(e.statePath(r.ID)))
	must(t, os.MkdirAll(filepath.Join(e.statePath(r.ID), "in-the-way"), 0o755))
	var cause error
	o, _ := e.attempt(context.Background(), job{r.ID, r.Steps[0].Name}, s, attemptInput{at: time.Now(), cancel: func(err error) { cause = err }})
	if o.err == nil || !strings.Contains(o.err.Error(), "save the output folder of the step") {
		t.Fatalf("the attempt gave %v", o.err)
	}
	if !errors.Is(cause, errStateNotSaved) {
		t.Errorf("the attempt was cancelled with %v", cause)
	}
	if o.session != "" {
		t.Errorf("the harness was started: session %q", o.session)
	}
	e.mu.Lock()
	kept := e.getRun(r.ID).getStep(r.Steps[0].Name).OutputDir
	e.mu.Unlock()
	if kept != "" {
		t.Errorf("the step kept the unsaved folder %q", kept)
	}
}

// The check must run where the settings file is loaded, not only by itself.
// A folder of NightAgent behind a link that cannot be followed hides where it
// will be, so the output folder cannot be told apart from it: it is refused,
// and names the setting to repair.
func TestOutputDirValidationUnfollowedFolders(t *testing.T) {
	s := quietSettings(t, nil)
	home := filepath.Dir(s.file)
	linkOrSkip(t, filepath.Join(home, "data", "ctx"), filepath.Join(home, "ctx"))
	linkOrSkip(t, filepath.Join(home, "data", "notes"), filepath.Join(home, "notes"))
	refused := func(setting string) {
		t.Helper()
		err := validateOutputDir(s)
		if err == nil || !strings.HasPrefix(err.Error(), "harness.output_dir") || !strings.Contains(err.Error(), setting) {
			t.Errorf("an output folder with %s behind a link without a target gave %v", setting, err)
		}
	}
	// Nothing changes for an installation that does not use the setting.
	s.values["folders"]["context"] = filepath.Join(home, "ctx", "shared")
	if err := validateOutputDir(s); err != nil {
		t.Errorf("no output folder was refused: %v", err)
	}
	// Once data/ctx is made, data/ctx/shared is the context folder.
	s.values["harness"]["output_dir"] = filepath.Join(home, "data", "ctx", "shared")
	refused("folders.context")
	s.values["harness"]["output_dir"] = "elsewhere"
	refused("folders.context")
	s.values["folders"]["context"] = ""
	if err := validateOutputDir(s); err != nil {
		t.Errorf("%q was refused with the context folder off: %v", "elsewhere", err)
	}
	s.values["harness"]["night_note"] = "notes/night-note.txt"
	s.values["harness"]["output_dir"] = "data/notes"
	refused("harness.night_note")
}

func TestOutputDirRefusedAtLoad(t *testing.T) {
	file := filepath.Join(t.TempDir(), "nightagent.yaml")
	write(t, file, "server: {username: op}\nfolders: {share: share}\nharness: {output_dir: share/inbox}\n")
	t.Setenv("NIGHTAGENT_SERVER_PASSWORD", "x")
	if _, err := loadSettings(file); err == nil || !strings.HasPrefix(err.Error(), "harness.output_dir") {
		t.Fatalf("a settings file with the inbox as output folder gave %v", err)
	}
}

func TestOutputDirValidationTemplates(t *testing.T) {
	s := quietSettings(t, nil)
	s.values["harness"]["night_note"] = "notes/night-note.txt"
	for _, value := range []string{"notes", "notes/new"} {
		s.values["harness"]["output_dir"] = value
		if err := validateOutputDir(s); err == nil || !strings.HasPrefix(err.Error(), "harness.output_dir") {
			t.Errorf("the folder of a template, %q, gave %v", value, err)
		}
	}
}

func TestResetStepOutputDir(t *testing.T) {
	p := step{Session: "s", OutputDir: "/tmp/night"}
	resetStep(&p, time.Now())
	if p.OutputDir != "" {
		t.Fatalf("a reset step kept its output folder %q", p.OutputDir)
	}
}

func TestOutputDirReport(t *testing.T) {
	template, err := readReportTemplate("templates/report.html")
	must(t, err)
	render := func(p step) string {
		var report bytes.Buffer
		must(t, template.Execute(&report, reportData{Run: "night", Step: p, Summary: summary{Title: "Done", TLDR: "Work was done."}}))
		return report.String()
	}
	p := step{Name: "1a-work.md", Status: "done", Started: time.Date(2026, 12, 21, 22, 39, 0, 0, time.UTC)}
	without := render(p)
	if strings.Contains(without, "New files") {
		t.Fatal("a step without an output folder has a New files line in its report")
	}
	p.OutputDir = "/tmp/night"
	with := render(p)
	line := `<dt>New files</dt><dd class="mono">/tmp/night</dd>`
	if strings.Count(with, line) != 1 {
		t.Fatalf("the report does not name the folder for new files once:\n%s", with)
	}
	// The line is all the folder adds: without it the report is as before.
	if strings.Replace(with, line, "", 1) != without {
		t.Fatal("the output folder changes more of the report than its own line")
	}
}
