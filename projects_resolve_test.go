package main

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// unusable is one way in which the project shop cannot be used.
type unusable struct {
	why string
	// front is added to the front matter.
	front string
	// change gives the project another shape, or the disk.
	change func(t *testing.T, s *settings, p *project)
	config func(t *testing.T, c config)
	// says are the words of the reason, and path whether the event has one.
	says string
	path bool
}

func stateOf(state string) func(*testing.T, *settings, *project) {
	return func(_ *testing.T, _ *settings, p *project) { p.State = state }
}

// testTrash is a trash as NightAgent writes it. The state trashing needs one.
func testTrash(id string) *projectTrash {
	return &projectTrash{Name: id + "-0123456789abcdef", Why: trashUser}
}

func pathOf(path func(t *testing.T, s *settings, folder string) string) func(*testing.T, *settings, *project) {
	return func(t *testing.T, s *settings, p *project) { p.Path = path(t, s, p.Path) }
}

func wrapperIn(key string, more ...string) func(*testing.T, config) {
	return func(t *testing.T, c config) {
		c["harness"][key] = append([]string{placeHarnessAt(t, "nightagent-ssh")}, more...)
	}
}

var unusableProjects = map[string]unusable{
	"unknown":        {why: "unknown", says: "there is no project with this ID", change: func(_ *testing.T, _ *settings, p *project) { p.ID = "other" }},
	"removed":        {why: "removed", says: "it was removed", change: stateOf("removed")},
	"trashing":       {why: "trashed", says: "it is in the trash", change: func(_ *testing.T, _ *settings, p *project) { p.State, p.Trash = projectTrashing, testTrash(p.ID) }},
	"trashed":        {why: "trashed", says: "it is in the trash", change: stateOf("trashed")},
	"deleting":       {why: "trashed", says: "it is in the trash", change: stateOf("deleting")},
	"creating":       {why: "not_ready", says: "it is not ready", change: stateOf("creating")},
	"failed":         {why: "not_ready", says: "it is not ready", change: stateOf("failed")},
	"a machine":      {why: "machine", says: "on another machine", change: func(_ *testing.T, _ *settings, p *project) { p.Machine = "nas" }},
	"nightagent-ssh": {why: "ssh", says: "nightagent-ssh", config: wrapperIn("command", "-p", "{prompt}")},
	"nightagent-ssh in a shell": {why: "ssh", says: "nightagent-ssh", config: func(_ *testing.T, c config) {
		c["harness"]["command"] = []string{"sh", "-c", `exec /opt/bin/nightagent-ssh claude -p "$1"`, "sh", "{prompt}"}
	}},
	"nightagent-ssh in quotes": {why: "ssh", says: "nightagent-ssh", config: func(_ *testing.T, c config) {
		c["harness"]["command"] = []string{"sh", "-c", `exec "$HOME/bin/nightagent-ssh" claude -p "$1"`, "sh", "{prompt}"}
	}},
	"the wrapper for a session": {why: "ssh", says: "nightagent-ssh", config: wrapperIn("resume_command", "--resume", "{session_id}", "-p", "{prompt}")},
	"missing":                   {why: "missing", says: " is missing", path: true, change: func(t *testing.T, _ *settings, p *project) { must(t, os.Remove(p.Path)) }},
	"a file": {why: "not_folder", says: " is a file, not a folder", path: true, change: func(t *testing.T, _ *settings, p *project) {
		must(t, os.Remove(p.Path))
		write(t, p.Path, "a file")
	}},
	"no access": {why: "denied", says: "NightAgent may not open its folder ", path: true, change: func(t *testing.T, _ *settings, p *project) {
		if os.Geteuid() == 0 {
			t.Skip("root opens every folder")
		}
		must(t, os.Chmod(p.Path, 0))
		t.Cleanup(func() { _ = os.Chmod(p.Path, 0700) })
	}},
	"a link in its place": {why: "moved", says: "leads to ", path: true, change: func(t *testing.T, _ *settings, p *project) {
		must(t, os.Remove(p.Path))
		linkOrSkip(t, t.TempDir(), p.Path)
	}},
	"a link above it": {why: "moved", says: "leads to ", path: true, change: pathOf(func(t *testing.T, _ *settings, folder string) string {
		link := filepath.Join(resolvedFolder(t.TempDir()), "link")
		linkOrSkip(t, filepath.Dir(folder), link)
		return filepath.Join(link, "shop")
	})},
	"dots behind a link": {why: "moved", says: "leads to ", path: true, change: pathOf(func(t *testing.T, _ *settings, folder string) string {
		home := resolvedFolder(t.TempDir())
		must(t, os.Mkdir(filepath.Join(home, "shop"), 0700)) // what the cleaned path names
		must(t, os.Mkdir(filepath.Join(filepath.Dir(folder), "deep"), 0700))
		linkOrSkip(t, filepath.Join(filepath.Dir(folder), "deep"), filepath.Join(home, "link"))
		return home + "/link/../shop"
	})},
	"an empty path":    {why: "moved", says: "no full path", change: pathOf(func(*testing.T, *settings, string) string { return "" })},
	"a relative path":  {why: "moved", says: "no full path", path: true, change: pathOf(func(*testing.T, *settings, string) string { return "x" })},
	"a path that is .": {why: "moved", says: "no full path", path: true, change: pathOf(func(*testing.T, *settings, string) string { return "." })},
	"the inbox": {why: "own_folder", says: "NightAgent uses", path: true, change: pathOf(func(_ *testing.T, s *settings, _ string) string {
		return resolvedFolder(folderPath(s, "inbox"))
	})},
	"around the configuration": {why: "own_folder", says: "NightAgent uses", path: true, change: pathOf(func(_ *testing.T, s *settings, _ string) string {
		return filepath.Dir(resolvedFolder(configFolder(s)))
	})},
	"a workdir that leaves": {why: "outside", front: "workdir: link", says: "leads out of the project", path: true, change: func(t *testing.T, _ *settings, p *project) {
		linkOrSkip(t, t.TempDir(), filepath.Join(p.Path, "link"))
	}},
	"a workdir that leaves to a folder with the same beginning": {why: "outside", front: "workdir: link", says: "leads out of the project", path: true, change: func(t *testing.T, _ *settings, p *project) {
		must(t, os.Mkdir(p.Path+"-2", 0700))
		linkOrSkip(t, p.Path+"-2", filepath.Join(p.Path, "link"))
	}},
	"a missing workdir": {why: "missing", front: "workdir: packages/cart", says: "its workdir ", path: true},
	"a workdir that is a file": {why: "not_folder", front: "workdir: readme", says: "its workdir ", path: true, change: func(t *testing.T, _ *settings, p *project) {
		write(t, filepath.Join(p.Path, "readme"), "a file")
	}},
}

// Every reason ends the one step for good, before its harness starts, and
// another chain goes on.
func TestProjectResolve(t *testing.T) {
	for name, test := range unusableProjects {
		t.Run(name, func(t *testing.T) {
			s := placeSettings(t, func(c config) {
				if test.config != nil {
					test.config(t, c)
				}
			})
			shop := shopAt(projectFolderIn(t, s, "shop"))
			if test.change != nil {
				test.change(t, s, &shop)
			}
			storedProjects(t, s, shop)
			failed := failsUnavailable(t, s, test.front, test.why, test.says)
			if _, has := failed.Data["path"]; has != test.path {
				t.Errorf("the path of the event: %v, want one: %t", failed.Data["path"], test.path)
			}
		})
	}
	t.Run("the list cannot be read", func(t *testing.T) {
		s := placeSettings(t, nil)
		projectsFileOf(t, s, `{"version":2,"projects":[]}`)
		failsUnavailable(t, s, "", "list_unreadable", "cannot read the projects")
	})
	t.Run("no answer", func(t *testing.T) {
		s := placeSettings(t, nil)
		shop := shopAt(projectFolderIn(t, s, "shop"))
		storedProjects(t, s, shop)
		shortProjectLook(t, 50*time.Millisecond)
		blockedProjectLook(t)
		if failed := failsUnavailable(t, s, "", "no_answer", "its folder "+shop.Path+" did not answer within 100ms"); !is(failed, "path", shop.Path) {
			t.Errorf("the event: %+v", failed)
		}
	})
}

// failsUnavailable runs a night in which 1a-shop.md names the project shop
// and 1b-other.md none, and returns the event of the first.
func failsUnavailable(t *testing.T, s *settings, front, why, says string) record {
	t.Helper()
	got := captureEvents(t)
	remote := throughSSH(s) // then the harness of this test is no harness for the other chain
	files := map[string]string{"1a-shop.md": promptWith(strings.TrimSpace("project: shop\n"+front), "Work"), "2a-next.md": "Next"}
	if !remote {
		files["1b-other.md"] = "Other"
	}
	e, id := startNight(t, s, files)
	r := finish(t, e, id, ended)
	p := r.getStep("1a-shop.md")
	if p.Status != "failed" || p.Attempts != 1 || p.Session != "" || p.OutputDir != "" || p.Told != nil {
		t.Fatalf("the step: %+v", p)
	}
	if len(about(got, "step.retrying", p.Name)) != 0 {
		t.Error("the step was tried again")
	}
	failed := oneAbout(t, got, "project.unavailable", p.Name)
	text := fieldText(failed.Data["err"])
	if failed.Level != "warn" || failed.Run != id || !is(failed, "project", "shop") || !is(failed, "why", why) {
		t.Errorf("the event: %+v", failed)
	}
	if !strings.HasPrefix(text, "the prompt was not started, because its project shop cannot be used: ") || !strings.Contains(text, says) {
		t.Errorf("the reason %q does not say %q", text, says)
	}
	if note := p.Events[len(p.Events)-1].Note; note != text {
		t.Errorf("the step says %q, the event %q", note, text)
	}
	wentOnBeside(t, s, r, remote)
	return failed
}

// wentOnBeside checks that only the steps without a project were started, all
// of them in the folder of the settings.
func wentOnBeside(t *testing.T, s *settings, r run, remote bool) {
	t.Helper()
	log, err := os.ReadFile(filepath.Join(s.folder("results"), r.ID, ".state", "1a-shop.md.log"))
	must(t, err)
	if strings.Contains(string(log), "attempt at") {
		t.Errorf("the harness was started: %s", log)
	}
	if remote {
		return
	}
	if next := r.getStep("2a-next.md"); next.Status != "done" {
		t.Errorf("the next step of the chain: %+v", next)
	}
	if other := r.getStep("1b-other.md"); other.Status != "done" {
		t.Errorf("the other chain: %+v", other)
	}
	home := resolvedFolder(s.str("harness", "workdir"))
	for _, folder := range workedIn(t) {
		if folder != home {
			t.Errorf("a harness worked in %s", folder)
		}
	}
}

// A prompt behind it that needs a success does not run.
func TestProjectUnavailableSkips(t *testing.T) {
	s := placeSettings(t, nil)
	e, id := startNight(t, s, map[string]string{"1a-shop.md": promptWith("project: shop", "Work"), "2a-only.md": promptWith("requires_success: true", "Only")})
	r := finish(t, e, id, ended)
	if first, second := r.getStep("1a-shop.md"), r.getStep("2a-only.md"); first.Status != "failed" || second.Status != "skipped" {
		t.Errorf("the steps are %s and %s, want failed and skipped", first.Status, second.Status)
	}
	if got := workedIn(t); len(got) != 0 {
		t.Errorf("a harness worked in %v", got)
	}
}

// A folder that NightAgent may only read is fine: the agent may be another
// account, or only answer a question.
func TestProjectResolveReadOnly(t *testing.T) {
	p := newPlaceRun(t, promptWith("project: shop", "Work"), nil)
	must(t, os.Chmod(p.folder, 0500))
	t.Cleanup(func() { _ = os.Chmod(p.folder, 0700) })
	harnessGiven(t, p.attempt(t.Context()))
	if got := workedIn(t); !reflect.DeepEqual(got, []string{p.folder}) {
		t.Errorf("the harness worked in %v, want %s", got, p.folder)
	}
}

// The project is looked up at each attempt: one whose folder changed between
// two attempts is used with the new folder, and with a new session, which gets
// what every new session is told.
func TestProjectResolveAgain(t *testing.T) {
	previous := makeJoinNote
	t.Cleanup(func() { makeJoinNote = previous })
	makeJoinNote = func(*settings, []stepRef, map[string]string) (string, error) { return "Parent answers", nil }
	p := newPlaceRun(t, promptWith("project: shop", "Work"), nil)
	p.in.parents = inRun(p.j.run, "1b-one.md", "1c-two.md")
	first := p.attempt(t.Context())
	harnessGiven(t, first)
	moved := projectFolderIn(t, p.s, "moved")
	p.setProjects(shopAt(moved)) // as an edit by hand does: PUT refuses it while the run is unfinished
	p.in.session = first.session
	second := p.attempt(t.Context())
	if got, want := harnessGiven(t, second), "Parent answers\n\nWork"; second.session == first.session || got != want {
		t.Errorf("session %q after %q was given %q, want a new one with %q", second.session, first.session, got, want)
	}
	if got := workedIn(t); !reflect.DeepEqual(got, []string{p.folder, moved}) {
		t.Errorf("the harness worked in %v, want %s and %s", got, p.folder, moved)
	}
}

// A session can be found lost hours after the attempt began, so the project is
// looked up again for the new one.
func TestProjectResolveLostSession(t *testing.T) {
	lost := func(t *testing.T) *placeRun {
		p := newPlaceRun(t, promptWith("project: shop", "Write to {output_dir}"), nil)
		p.in.session = "gone"
		return p
	}
	t.Run("the folder is there", func(t *testing.T) {
		p := lost(t)
		if got, want := harnessGiven(t, p.attempt(t.Context())), "Write to "+p.folder; got != want {
			t.Errorf("the new session was given %q, want %q", got, want)
		}
		if got := workedIn(t); !reflect.DeepEqual(got, []string{p.folder, p.folder}) {
			t.Errorf("the harness worked in %v", got)
		}
	})
	t.Run("the folder went away", func(t *testing.T) {
		got := captureEvents(t)
		p := lost(t)
		t.Setenv("ON_RESUME", `rmdir "$(pwd -P)"`)
		o := p.attempt(t.Context())
		if o.err == nil || !o.final || o.started || !strings.Contains(o.err.Error(), "its folder "+p.folder+" is missing") {
			t.Errorf("the attempt: final %t, started %t, %v", o.final, o.started, o.err)
		}
		if worked := workedIn(t); len(worked) != 1 {
			t.Errorf("the harness worked in %v, want only the lost session", worked)
		}
		if found := got.named("project.unavailable"); len(found) != 1 || !is(found[0], "why", "missing") {
			t.Errorf("events: %+v", found)
		}
	})
	t.Run("the project has another folder", func(t *testing.T) {
		p := lost(t)
		moved := projectFolderIn(t, p.s, "moved")
		onEvent(t, "step.session_lost", func() { p.setProjects(shopAt(moved)) })
		if got, want := harnessGiven(t, p.attempt(t.Context())), "Write to "+moved; got != want {
			t.Errorf("the new session was given %q, want %q", got, want)
		}
		if got := workedIn(t); !reflect.DeepEqual(got, []string{p.folder, moved}) {
			t.Errorf("the harness worked in %v", got)
		}
		if q := p.step(); movedNotes(&q) != 0 {
			t.Errorf("the session was lost and then dropped too: %+v", q.Events)
		}
		wantPin(t, "the step", p.step().Project, stepProject{ID: "shop", Name: "Web shop", Path: moved, Inode: inodeAt(t, moved)})
	})
}

// onEvent runs do when a record of the event is written.
func onEvent(t *testing.T, name string, do func()) {
	t.Helper()
	events.mu.Lock()
	defer events.mu.Unlock()
	previous := events.seen
	events.seen = func(r record) {
		if r.Event == name {
			do()
		}
		if previous != nil {
			previous(r)
		}
	}
	t.Cleanup(func() {
		events.mu.Lock()
		defer events.mu.Unlock()
		events.seen = previous
	})
}

// An archived prompt that cannot be read may name a project, so nothing runs.
func TestProjectArchivedPromptIssue(t *testing.T) {
	for name, raw := range map[string]string{
		"an unknown key":  promptWith("project: shop\nnew_key: 1", "Work"),
		"no end":          "---\nproject: shop\nWork",
		"not YAML":        promptWith("project: [", "Work"),
		"nothing at all":  "",
		"a wrong timeout": promptWith("timeout: soon", "Work"),
	} {
		t.Run(name, func(t *testing.T) {
			p := newPlaceRun(t, raw, nil)
			o := p.attempt(t.Context())
			if o.err == nil || !o.final || o.started || !strings.HasPrefix(o.err.Error(), "the prompt was not started, because its archived text cannot be used: ") {
				t.Errorf("the attempt: final %t, started %t, %v", o.final, o.started, o.err)
			}
			if got := workedIn(t); len(got) != 0 {
				t.Errorf("the harness worked in %v", got)
			}
		})
	}
}

func TestProjectWithoutProjectLooksAtNothing(t *testing.T) {
	p := newPlaceRun(t, "Work", nil)
	p.e.projectsFault = fmt.Errorf("damaged")
	for front, want := range map[string]string{
		"":                      p.s.path(p.s.str("harness", "workdir")),
		"workdir: /not/there":   "/not/there",
		"workdir: not-there":    filepath.Join(filepath.Dir(p.s.file), "not-there"),
		"project:\nworkdir: no": filepath.Join(filepath.Dir(p.s.file), "no"),
	} {
		_, options, _ := parseMarkdown([]byte(promptWith(front, "Work")))
		if got, err := p.e.attemptWorkdir(t.Context(), p.s, job{}, &attemptInput{}, options); err != nil || got != want {
			t.Errorf("%q: %q, %v, want %q", front, got, err, want)
		}
	}
}
