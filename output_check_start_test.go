package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// deadLink makes a link at path whose target is not there, as the folder of a
// disk that is not mounted yet.
func deadLink(t *testing.T, path string) {
	t.Helper()
	must(t, os.MkdirAll(filepath.Dir(path), 0o755))
	linkOrSkip(t, path+"-not-mounted", path)
}

// outputSettingsFile is a settings file with these lines for the harness and
// the folders.
func outputSettingsFile(t *testing.T, home, yaml string) string {
	t.Helper()
	file := filepath.Join(home, "nightagent.yaml")
	write(t, file, "server: {username: op}\n"+yaml)
	t.Setenv("NIGHTAGENT_SERVER_PASSWORD", "x")
	return file
}

// A link that cannot be followed may only wait for its disk, so the settings
// load and keep the problem. What can never be right still refuses them.
func TestOutputDirLoad(t *testing.T) {
	for name, test := range map[string]struct{ dead, yaml, names string }{
		"the setting":       {"out", "harness: {output_dir: out}\n", "symbolic link"},
		"a parent":          {"disk", "harness: {output_dir: disk/a/b}\n", "symbolic link"},
		"a folder":          {"ctx", "harness: {output_dir: out}\nfolders: {context: ../ctx}\n", "folders.context"},
		"a template folder": {"notes", "harness: {output_dir: out, night_note: notes/night-note.txt}\n", "harness.night_note"},
	} {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			deadLink(t, filepath.Join(home, test.dead))
			s, err := loadSettings(outputSettingsFile(t, home, test.yaml))
			must(t, err)
			if s.outputProblem == nil || !strings.HasPrefix(s.outputProblem.Error(), "harness.output_dir") || !strings.Contains(s.outputProblem.Error(), test.names) {
				t.Fatalf("the problem is %v, want one of harness.output_dir that names %q", s.outputProblem, test.names)
			}
		})
	}
	t.Run("a circle", func(t *testing.T) {
		home := t.TempDir()
		linkOrSkip(t, filepath.Join(home, "circle"), filepath.Join(home, "circle"))
		s, err := loadSettings(outputSettingsFile(t, home, "harness: {output_dir: circle/x}\n"))
		must(t, err)
		if s.outputProblem == nil {
			t.Fatal("a link in a circle is no problem")
		}
	})
	t.Run("no problem", func(t *testing.T) {
		home := t.TempDir()
		deadLink(t, filepath.Join(home, "ctx"))
		for _, yaml := range []string{"harness: {output_dir: out}\n", "folders: {context: ../ctx}\n"} {
			s, err := loadSettings(outputSettingsFile(t, home, yaml))
			must(t, err)
			if s.outputProblem != nil {
				t.Errorf("%q has the problem %v", yaml, s.outputProblem)
			}
		}
	})
	for name, value := range map[string]string{
		"two dots":                          "../out",
		"a placeholder":                     "'out/{files}'",
		"the inbox":                         "share/inbox",
		"the configuration folder":          ".",
		"a dead link in a folder":           "share/dead/new",
		"a template folder behind the rest": "notes/new",
	} {
		t.Run("refused: "+name, func(t *testing.T) {
			home := t.TempDir()
			deadLink(t, filepath.Join(home, "share", "dead"))
			deadLink(t, filepath.Join(home, "ctx"))
			// The context folder is a soft problem of every case beside the hard one.
			_, err := loadSettings(outputSettingsFile(t, home, "harness: {output_dir: "+value+", night_note: notes/night-note.txt}\nfolders: {context: ../ctx}\n"))
			if err == nil || !strings.HasPrefix(err.Error(), "harness.output_dir") || strings.Contains(err.Error(), "symbolic link") {
				t.Fatalf("%q gave %v, want the refusal of harness.output_dir that no repair of a link ends", value, err)
			}
		})
	}
}

// A disk that does not answer holds neither the start nor a save: both go on
// with the problem after one look.
func TestOutputDirLoadNoAnswer(t *testing.T) {
	file := outputSettingsFile(t, t.TempDir(), "harness: {output_dir: out}\n")
	s, err := loadSettings(file)
	must(t, err)
	blockedOutputCheck(t, s, 50*time.Millisecond)
	done := make(chan error, 1)
	go func() {
		loaded, err := loadSettings(file)
		if err == nil {
			err = loaded.outputProblem
		}
		done <- err
	}()
	select {
	case err = <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("loading the settings waits for the output folder")
	}
	var soft *outputUnchecked
	if !errors.As(err, &soft) || err.Error() != "harness.output_dir did not answer within 50ms: check that the disk or the network share is there" {
		t.Fatalf("loading with a folder that does not answer gave %v", err)
	}
}

// deadOutputSettings has harness.output_dir "out", which is a dead link.
func deadOutputSettings(t *testing.T) *settings {
	t.Helper()
	return quietSettings(t, func(c config) {
		deadLink(t, filepath.Join(c["harness"]["workdir"].(string), "out"))
		c["harness"]["output_dir"] = "out"
	})
}

// startWithDeadOutputDir: the start says once that the folder cannot be checked.
func startWithDeadOutputDir(t *testing.T, got *capturedEvents) {
	s := deadOutputSettings(t)
	idleEngine(t, s).started("", "started")
	found := got.named("settings.output_dir")
	if len(found) != 1 || found[0].Level != "warn" || !is(found[0], "path", outputDir(s)) || !strings.Contains(fieldText(found[0].Data["err"]), "harness.output_dir") || !strings.Contains(found[0].Message, "NightAgent started") {
		t.Fatalf("with a dead link: %+v", found)
	}
	idleEngine(t, quietSettings(t, func(c config) { c["harness"]["output_dir"] = "out" })).started("", "started")
	if found = got.named("settings.output_dir"); len(found) != 1 {
		t.Fatalf("with a good folder: %+v", found[1:])
	}
}

// The service starts with a dead link: a prompt with a project runs, and one
// that is told the folder fails with the reason.
func TestOutputDirDeadLinkService(t *testing.T) {
	got := captureEvents(t)
	s := deadOutputSettings(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	service := startService(t, ctx, s, nil)
	if _, ok := got.waitFor("settings.output_dir", 5*time.Second); !ok || len(got.named("service.started")) != 1 {
		t.Fatal("the service did not start with the warning")
	}
	cancel()
	must(t, service.wait(t))

	e, id := startNight(t, s, map[string]string{
		"1a-work.md":    "Work",
		"1b-project.md": "---\nworkdir: " + t.TempDir() + "\n---\nWork",
	})
	r := finish(t, e, id, ended)
	if p := r.getStep("1b-project.md"); p.Status != "done" {
		t.Errorf("the prompt with a project is %s, want done", p.Status)
	}
	told := r.getStep("1a-work.md")
	if note := told.Events[len(told.Events)-1].Note; told.Status != "failed" || told.Attempts != 1 || !strings.Contains(note, "harness.output_dir") || !strings.Contains(note, "symbolic link") {
		t.Errorf("the prompt that is told the folder: %s after %d attempts, %q", told.Status, told.Attempts, note)
	}
}

// settingsWarnings are the warnings of an answer of /api/settings, which has
// the list always.
func settingsWarnings(t *testing.T, body []byte) []settingsWarning {
	t.Helper()
	var view struct {
		Warnings *[]settingsWarning `json:"warnings"`
	}
	must(t, json.Unmarshal(body, &view))
	if view.Warnings == nil {
		t.Fatalf("the answer has no list of warnings: %s", body)
	}
	return *view.Warnings
}

// A service that started with the warning saves what has nothing to do with the
// folder. A save that brings the problem itself is refused and writes nothing.
func TestOutputDirSaves(t *testing.T) {
	put := func(e *engine, body string) (int, string) {
		response := send(e, "PUT", "/api/settings", body, nil)
		return response.Code, response.Body.String()
	}
	t.Run("an unrelated save with a dead link", func(t *testing.T) {
		s := deadOutputSettings(t)
		e := idleEngine(t, s)
		code, body := put(e, `{"budget":{"max_retries":7}}`)
		if code != 200 {
			t.Fatalf("%d %s", code, body)
		}
		if found := settingsWarnings(t, []byte(body)); len(found) != 1 || found[0].Setting != "harness.output_dir" || !strings.Contains(found[0].Text, "symbolic link") {
			t.Errorf("warnings of the save: %+v", found)
		}
		loaded, err := loadSettings(s.file)
		must(t, err)
		if loaded.integer("budget", "max_retries") != 7 {
			t.Error("the save did not reach the file")
		}
		if code, body = put(e, `{"harness":{"output_dir":"made"}}`); code != 200 || len(settingsWarnings(t, []byte(body))) != 0 {
			t.Errorf("a good folder instead: %d %s", code, body)
		}
	})
	t.Run("a template and a folder change with a dead link", func(t *testing.T) {
		// The problem was there before, and neither change brings it.
		s := deadOutputSettings(t)
		e := idleEngine(t, s)
		for _, body := range []string{`{"harness":{"night_note":"notes/night-note.txt"}}`, `{"folders":{"scheduled":"elsewhere"}}`} {
			if code, answer := put(e, body); code != 200 || len(settingsWarnings(t, []byte(answer))) != 1 {
				t.Errorf("%s: %d %s", body, code, answer)
			}
		}
		if code, answer := put(e, `{"harness":{"output_dir":"out/new"}}`); code != 400 {
			t.Errorf("another folder behind the same link: %d %s", code, answer)
		}
	})
	t.Run("an unrelated save without an answer", func(t *testing.T) {
		s := quietSettings(t, func(c config) { c["harness"]["output_dir"] = "out" })
		e := idleEngine(t, s)
		blockedOutputCheck(t, s, 50*time.Millisecond)
		if code, body := put(e, `{"budget":{"max_retries":7}}`); code != 200 || len(settingsWarnings(t, []byte(body))) != 1 {
			t.Errorf("%d %s", code, body)
		}
	})
	t.Run("a dead folder is repaired before the restart", func(t *testing.T) {
		// Until the restart the dead folder stays in use, and prompts are checked with it.
		s := quietSettings(t, func(c config) {
			deadLink(t, filepath.Join(c["harness"]["workdir"].(string), "snippets"))
			c["harness"]["output_dir"] = "out"
			c["folders"]["scheduled"] = filepath.Join(c["harness"]["workdir"].(string), "snippets")
		})
		if s.outputProblem == nil {
			t.Fatal("the dead folder is no problem")
		}
		e := idleEngine(t, s)
		code, body := put(e, `{"folders":{"scheduled":"scheduled"}}`)
		if code != 200 {
			t.Fatalf("%d %s", code, body)
		}
		for name, answer := range map[string][]byte{"PUT": []byte(body), "GET": send(e, "GET", "/api/settings", "", nil).Body.Bytes()} {
			if found := settingsWarnings(t, answer); len(found) != 1 || !strings.Contains(found[0].Text, "folders.scheduled") || !strings.Contains(found[0].Text, "until NightAgent is restarted") {
				t.Errorf("%s until the restart: %+v", name, found)
			}
		}
		if code, body = put(e, `{"harness":{"output_dir":"made"}}`); code != 400 || !strings.Contains(body, "in use until the restart") {
			t.Errorf("another folder before the restart: %d %s", code, body)
		}
	})
	for name, test := range map[string]struct{ dir, body, want string }{
		"output_dir to a dead link": {"out", `{"harness":{"output_dir":"dead/new"}}`, "harness.output_dir must not be or pass through a symbolic link"},
		"context to a dead link":    {"out", `{"folders":{"context":"../dead"}}`, "harness.output_dir cannot be checked against folders.context"},
		"a template to a dead link": {"out", `{"harness":{"night_note":"dead/night-note.txt"}}`, "harness.output_dir cannot be checked against harness.night_note"},
	} {
		t.Run(name, func(t *testing.T) {
			s := quietSettings(t, func(c config) { c["harness"]["output_dir"] = test.dir })
			deadLink(t, filepath.Join(filepath.Dir(s.file), "dead"))
			code, body := put(idleEngine(t, s), test.body)
			if code != 400 || !strings.Contains(body, test.want) {
				t.Errorf("%d %s, want 400 with %q", code, body, test.want)
			}
			if _, err := os.Stat(s.file); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("the refused save wrote the settings file: %v", err)
			}
		})
	}
}

// GET looks at the folder each time, so a repair clears the warning without a
// restart, and a link that leads into the inbox later is reported too.
func TestOutputDirWarnings(t *testing.T) {
	s := deadOutputSettings(t)
	e := idleEngine(t, s)
	link := outputDir(s)
	get := func() []settingsWarning {
		t.Helper()
		response := send(e, "GET", "/api/settings", "", nil)
		if response.Code != 200 || response.Header().Get("ETag") == "" {
			t.Fatalf("%d %s", response.Code, response.Body)
		}
		return settingsWarnings(t, response.Body.Bytes())
	}
	if found := get(); len(found) != 1 || found[0].Setting != "harness.output_dir" || !strings.HasPrefix(found[0].Text, "harness.output_dir must not be or pass through a symbolic link") {
		t.Fatalf("with a dead link: %+v", found)
	}
	must(t, os.MkdirAll(link+"-not-mounted", 0o755))
	if found := get(); len(found) != 0 {
		t.Fatalf("after the repair: %+v", found)
	}
	must(t, os.Remove(link))
	linkOrSkip(t, folderPath(s, "inbox"), link)
	if found := get(); len(found) != 1 || !strings.HasPrefix(found[0].Text, "harness.output_dir must not be folders.share") || !strings.Contains(found[0].Text, "now leads to") {
		t.Fatalf("with a link into the inbox: %+v", found)
	}
	must(t, os.Remove(link))
	blockedOutputCheck(t, s, 50*time.Millisecond)
	if found := get(); len(found) != 1 || !strings.Contains(found[0].Text, "did not answer within 50ms") {
		t.Fatalf("without an answer: %+v", found)
	}
}

// The look of GET waits outside the lock of the engine.
func TestOutputDirWarningsWithoutLock(t *testing.T) {
	s := quietSettings(t, func(c config) { c["harness"]["output_dir"] = "out" })
	e := idleEngine(t, s)
	blockedOutputCheck(t, s, time.Hour)
	ctx, cancel := context.WithCancel(context.Background())
	answered := make(chan struct{})
	go func() {
		defer close(answered)
		send(e, "GET", "/api/settings", "", func(r *http.Request) { *r = *r.WithContext(ctx) })
	}()
	if !waitForLook(s, func(op *folderOp) bool { return op.users == 2 }) { // the held look and the one of GET
		t.Error("GET does not look at the folder")
	}
	free := make(chan struct{})
	go func() { e.mu.Lock(); close(free); e.mu.Unlock() }()
	select {
	case <-free:
	case <-time.After(5 * time.Second):
		t.Error("GET holds the engine while it waits for the folder")
	}
	cancel()
	<-answered
}

// A save checks the folder under the lock of the engine. The wait for a disk
// that hangs is over before that.
func TestOutputDirSaveWithoutLock(t *testing.T) {
	s := quietSettings(t, func(c config) { c["harness"]["output_dir"] = "out" })
	e := idleEngine(t, s)
	blockedOutputCheck(t, s, 2*time.Second)
	saved := make(chan int, 1)
	go func() { saved <- send(e, "PUT", "/api/settings", `{"budget":{"max_retries":7}}`, nil).Code }()
	if !waitForLook(s, func(op *folderOp) bool { return op.users == 2 }) { // the held look and the one of the save
		t.Error("the save does not look at the folder")
	}
	if !e.mu.TryLock() {
		t.Error("the save holds the engine while it waits for the folder")
	} else {
		e.mu.Unlock()
	}
	if code := <-saved; code != 200 {
		t.Errorf("the save: %d", code)
	}
}

// The assistant may not propose a setting that decides about the folder, so a
// problem with it refuses none of its proposals.
func TestOutputDirAssistant(t *testing.T) {
	for _, key := range outputRuleSettings() {
		if assistRefusal(quietSettings(t, nil), key) == "" {
			t.Errorf("the assistant may propose %s, so assistCheck has to refuse one with a problem", key)
		}
	}
	s := deadOutputSettings(t)
	e := idleEngine(t, s)
	changes, rejected := e.assistCheck(s, s, assistAnswer{Changes: []assistProposal{{Key: "budget.max_retries", Value: json.RawMessage("7")}}})
	if len(changes) != 1 || len(rejected) != 0 {
		t.Fatalf("an unrelated proposal with a dead link: %+v, %+v", changes, rejected)
	}
}

// doctor and validate name the problem and do not fail because of it.
func TestOutputDirDoctor(t *testing.T) {
	for _, dead := range []bool{true, false} {
		s := quietSettings(t, func(c config) { c["harness"]["output_dir"] = "out" })
		if dead {
			s = deadOutputSettings(t)
		}
		for name, command := range map[string]func() error{
			"doctor":   func() error { return doctor(context.Background(), s) },
			"validate": func() error { return validateCommand(context.Background(), s) },
		} {
			var err error
			output := captureOutput(t, func() { err = command() })
			if got := strings.Contains(output, "WARN harness.output_dir must not be or pass through a symbolic link"); got != dead {
				t.Errorf("%s with a dead link %t: %s", name, dead, output)
			}
			if err != nil && strings.Contains(err.Error(), "output_dir") {
				t.Errorf("%s fails: %v", name, err)
			}
			if name == "validate" {
				must(t, err)
			}
		}
	}
}
