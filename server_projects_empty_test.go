package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// wantNothingMade fails unless the request left the whole Data folder as it is.
func wantNothingMade(t *testing.T, s *settings, do func()) {
	t.Helper()
	before := exactTree(t, s.path("share"))
	do()
	after := exactTree(t, s.path("share"))
	for _, tree := range []map[string]string{before, after} { // the log is written meanwhile
		maps.DeleteFunc(tree, func(name, _ string) bool { return contains(s.folder("logs"), name) })
	}
	if !maps.Equal(before, after) {
		t.Errorf("%v changed to %v", before, after)
	}
}

// The first project makes the projects folder and its mark, and the second one
// uses them.
func TestProjectsEmptyCreate(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	got := captureEvents(t)
	response := send(e, "POST", "/api/projects", emptyBody("", " Shop site ", map[string]any{"description": "The shop.", "context": "managed", "decisions": "strict", "one_at_a_time": false}), nil)
	added := addedProject(t, response, 201)
	p := wantMade(t, s, "shop-site")
	if added.Name != "Shop site" || added.Description != "The shop." || added.Context != "managed" || added.Decisions != "strict" || added.OneAtATime ||
		!reflect.DeepEqual(added.Status, projectStatus{Folder: "ok"}) || added.State != projectActive || !added.Managed || added.Path != p.Path || len(added.Warnings) != 0 {
		t.Errorf("added %+v", added)
	}
	if response.Header().Get("ETag") != projectTag(p) || projectTagOf(t, e, "shop-site") != projectTag(p) {
		t.Errorf("the tag is %s, want %s", response.Header().Get("ETag"), projectTag(p))
	}
	disk, err := readProjects(s)
	must(t, err)
	if mark := string(mustRead(t, filepath.Join(s.folder("projects"), projectsMark))); disk.RootID == "" || mark != disk.RootID+"\n" {
		t.Errorf("the mark is %q, the list has %q", mark, disk.RootID)
	}
	if created := got.named("project.created"); len(created) != 1 || !is(created[0], "kind", "empty") || !is(created[0], "managed", true) {
		t.Errorf("project.created: %+v", created)
	}
	addEmptyProject(t, e, "docs")
	if second := wantMade(t, s, "docs"); second.Box.Token == p.Box.Token {
		t.Error("two projects have one token")
	}
	if again, err := readProjects(s); err != nil || again.RootID != disk.RootID {
		t.Errorf("the id of the folder became %s, %v", again.RootID, err)
	}
	// A change keeps the box, and so do a restart and a removal, which also
	// leaves the folder.
	write(t, filepath.Join(p.Path, "mine.txt"), "mine")
	changedProject(t, putProject(t, e, "shop-site", changeBody("Shop 2", p.Path, nil)))
	if q := wantMade(t, s, "shop-site"); q.Name != "Shop 2" || *q.Box != *p.Box {
		t.Errorf("after a change: %+v", q)
	}
	e = servedAgain(t, e, s)
	if q := wantMade(t, s, "shop-site"); *q.Box != *p.Box {
		t.Errorf("after a restart: %+v", q)
	}
	before := exactTree(t, s.folder("projects"))
	if response := deleteProject(t, e, "shop-site", "{}"); response.Code != 200 {
		t.Fatalf("remove: %d %s", response.Code, response.Body)
	}
	if q := savedProject(t, s, "shop-site"); q.State != projectStateRemoved || *q.Box != *p.Box || !maps.Equal(before, exactTree(t, s.folder("projects"))) {
		t.Errorf("after the removal: %+v", q)
	}
}

func TestProjectsEmptyRefusals(t *testing.T) {
	from := func(from map[string]any) string { return emptyBody("shop", "Shop", map[string]any{"from": from}) }
	with := func(key string, value any) string { return emptyBody("shop", "Shop", map[string]any{key: value}) }
	in := func(prepare func(t *testing.T, folder string)) func(*testing.T, *engine, *settings) {
		return func(t *testing.T, e *engine, s *settings) { // the folder is in use
			addEmptyProject(t, e, "docs")
			prepare(t, s.folder("projects"))
		}
	}
	before := func(prepare func(t *testing.T, folder string)) func(*testing.T, *engine, *settings) {
		return func(t *testing.T, _ *engine, s *settings) { // no project was made yet
			must(t, os.Mkdir(s.folder("projects"), 0750))
			prepare(t, s.folder("projects"))
		}
	}
	plain := emptyBody("shop", "Shop", nil)
	for name, c := range map[string]struct {
		prepare     func(*testing.T, *engine, *settings)
		config      func(*testing.T, config)
		body        string
		status      int
		code, field string
		says        string
	}{
		"a path beside it":    {body: from(map[string]any{"kind": "empty", "path": "/srv/shop"}), status: 422, code: "invalid_project", field: "from"},
		"an address":          {body: from(map[string]any{"kind": "empty", "url": "https://example.com/a.git"}), status: 422, code: "invalid_project", field: "from"},
		"a clone":             {body: from(map[string]any{"kind": "clone", "url": "https://example.com/a.git"}), status: 422, code: "invalid_project", field: "from", says: "clone"},
		"no days":             {body: with("temporary", map[string]int{}), status: 422, code: "invalid_project", field: "temporary.days", says: "1 to 365 days"},
		"zero days":           {body: with("temporary", map[string]int{"days": 0}), status: 422, code: "invalid_project", field: "temporary.days", says: "1 to 365 days"},
		"more than a year":    {body: with("temporary", map[string]int{"days": 366}), status: 422, code: "invalid_project", field: "temporary.days", says: "1 to 365 days"},
		"a context with dots": {body: with("context", "../notes"), status: 422, code: "invalid_project", field: "context"},
		"no name":             {body: with("name", " "), status: 422, code: "invalid_project", field: "name"},
		"nightagent-ssh":      {body: plain, config: wrapperIn("command", "-p", "{prompt}"), status: 422, code: "invalid_project", field: "from", says: "nightagent-ssh"},
		"the ID is taken, with a project folder that is gone": {body: emptyBody("docs", "Docs", nil), prepare: in(func(t *testing.T, folder string) {
			must(t, os.Rename(folder, folder+"-away"))
		}), status: 409, code: "id_exists", field: "id"},
		"a folder with its name": {body: plain, prepare: in(func(t *testing.T, folder string) { must(t, os.Mkdir(filepath.Join(folder, "shop"), 0750)) }), status: 409, code: "folder_taken", field: "id"},
		"a file with its name":   {body: plain, prepare: in(func(t *testing.T, folder string) { write(t, filepath.Join(folder, "shop"), "mine") }), status: 409, code: "folder_taken", field: "id"},
		"a link with its name": {body: plain, prepare: in(func(t *testing.T, folder string) {
			must(t, os.Symlink(folder+"-nothing", filepath.Join(folder, "shop")))
		}), status: 409, code: "folder_taken", field: "id"},
		"a folder with files": {body: plain, prepare: before(func(t *testing.T, folder string) { write(t, filepath.Join(folder, "mine.txt"), "mine") }), status: 503, code: "root_unavailable", says: "not empty"},
		"an empty folder that can only be read": {body: plain, prepare: before(func(t *testing.T, folder string) {
			if os.Geteuid() == 0 {
				t.Skip("root writes everywhere")
			}
			must(t, os.Chmod(folder, 0500))
		}), status: 503, code: "root_unavailable", says: "may not read and write the projects folder"},
		"a folder of another list":  {body: plain, prepare: before(func(t *testing.T, folder string) { markAnd(t, folder, 1) }), status: 503, code: "root_unavailable", says: "another NightAgent"},
		"a mark that is lost":       {body: plain, prepare: in(func(t *testing.T, folder string) { must(t, os.Remove(filepath.Join(folder, projectsMark))) }), status: 503, code: "root_unavailable", says: "no hidden file"},
		"a file in place of it all": {body: plain, prepare: func(t *testing.T, _ *engine, s *settings) { write(t, s.folder("projects"), "mine") }, status: 503, code: "root_unavailable", says: "is a file"},
		"a link to nothing": {body: plain, prepare: func(t *testing.T, _ *engine, s *settings) {
			must(t, os.Symlink(s.folder("projects")+"-gone", s.folder("projects")))
		}, status: 503, code: "root_unavailable", says: "link to nothing"},
		"another folder after a restart": {body: plain, prepare: func(t *testing.T, e *engine, _ *settings) {
			other := filepath.Join(t.TempDir(), "code")
			e.pending = quietSettings(t, func(c config) { c["folders"]["projects"] = other })
		}, status: 503, code: "root_unavailable", says: "Restart NightAgent first"},
	} {
		for _, dry := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, dry_run %t", name, dry), func(t *testing.T) {
				s := quietSettings(t, func(config config) {
					if c.config != nil {
						c.config(t, config)
					}
				})
				e := idleEngine(t, s)
				if c.prepare != nil {
					c.prepare(t, e, s)
				}
				got := captureEvents(t)
				var response *httptest.ResponseRecorder
				wantNothingMade(t, s, func() {
					response = send(e, "POST", "/api/projects", strings.Replace(c.body, `{`, fmt.Sprintf(`{"dry_run":%t,`, dry), 1), nil)
				})
				wantProjectsCode(t, response, c.status, c.code)
				var issue scheduleError
				must(t, json.Unmarshal(response.Body.Bytes(), &issue))
				if c.field != "" && issue.Fields[c.field] == "" || !strings.Contains(issue.Message, c.says) {
					t.Errorf("the answer is %s, want %q for %q", response.Body, c.says, c.field)
				}
				if len(got.named("project.created"))+len(got.named("project.create_failed")) != 0 {
					t.Errorf("a refusal has events: %v", eventNames(got.all()))
				}
				if logged := len(got.named("request.failed")); (logged == 1) != (c.code == "root_unavailable") {
					t.Errorf("request.failed %d times for %s", logged, c.code)
				}
			})
		}
	}
}

// A try writes nothing, also not the projects folder or its mark.
func TestProjectsEmptyDryRun(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	try := func(id string) {
		t.Helper()
		wantNothingMade(t, s, func() {
			tried := addedProject(t, send(e, "POST", "/api/projects", emptyBody(id, "Shop", map[string]any{"dry_run": true}), nil), 200)
			if tried.State != projectActive || !tried.Managed || tried.Origin.Kind != "empty" || tried.Status.Folder != "missing" || tried.Path != filepath.Join(resolvedFolder(s.folder("projects")), id, "work") {
				t.Errorf("tried %+v", tried)
			}
		})
	}
	try("shop")
	if _, err := os.Lstat(s.folder("projects")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a try made the folder: %v", err)
	}
	must(t, os.Mkdir(s.folder("projects"), 0750))
	try("shop")
	write(t, filepath.Join(s.folder("projects"), projectsMark), testRootID+"\n") // left by a create that stopped
	try("shop")
	addEmptyProject(t, e, "shop")
	try("docs")
}

// A failure at each point leaves the project in the list as failed, and Retry
// makes it.
func TestProjectsEmptyFails(t *testing.T) {
	for _, stage := range boxStages[1:] {
		t.Run(stage, func(t *testing.T) {
			s := quietSettings(t, nil)
			e := idleEngine(t, s)
			got := captureEvents(t)
			works := failAtBoxStep(t, stage)
			response := send(e, "POST", "/api/projects", emptyBody("shop", "Shop", nil), nil)
			wantProjectsCode(t, response, 503, "create_failed")
			var issue scheduleError
			must(t, json.Unmarshal(response.Body.Bytes(), &issue))
			if !issue.Retryable || !strings.Contains(issue.Message, s.folder("projects")) || !strings.Contains(issue.Message, "Try again") || strings.Contains(issue.Message, "the disk broke") {
				t.Errorf("the answer is %s", response.Body)
			}
			failed := got.named("project.create_failed")
			if len(failed) != 1 || failed[0].Level != "warn" || !is(failed[0], "project", "shop") || !is(failed[0], "kind", "empty") || !is(failed[0], "stage", stage) || !strings.Contains(fieldText(failed[0].Data["err"]), "the disk broke") {
				t.Errorf("project.create_failed: %+v", failed)
			}
			if items := projectsList(t, e).Items; len(items) != 1 || items[0].State != "failed" || len(got.named("project.created")) != 0 {
				t.Errorf("the list has %+v", items)
			}
			token := savedProject(t, s, "shop").Box.Token
			if slices.Index(boxStages, stage) < slices.Index(boxStages, "rename") {
				wantNotMade(t, s, "shop")
				wantProjectsCode(t, retryOf(t, e, "shop"), 503, "create_failed")
			} else if wantNoStaging(t, s); !slices.Equal(inProjects(t, s), []string{"shop"}) { // the box is whole and stays, and Retry takes it
				t.Errorf("the folder has %v", inProjects(t, s))
			}
			works()
			answer := addedProject(t, retryOf(t, e, "shop"), 200)
			if p := wantMade(t, s, "shop"); p.Box.Token != token || answer.State != projectActive || answer.Status.Folder != "ok" {
				t.Errorf("after Retry: %+v with %+v", p, answer)
			}
			if created := got.named("project.created"); len(created) != 1 || !is(created[0], "managed", true) {
				t.Errorf("project.created: %+v", created)
			}
		})
	}
}

// A client that goes away after the project was saved changes nothing.
func TestProjectsEmptyClientGone(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	got := captureEvents(t)
	ctx, cancel := context.WithCancel(t.Context())
	atBoxStep(t, func(stage string) error {
		if stage == "staging" {
			cancel()
			time.Sleep(20 * time.Millisecond)
		}
		return nil
	})
	send(e, "POST", "/api/projects", emptyBody("shop", "Shop", nil), func(r *http.Request) { *r = *r.WithContext(ctx) })
	wantMade(t, s, "shop")
	if len(got.named("project.created")) != 1 || len(got.named("project.create_failed")) != 0 {
		t.Errorf("events: %v", eventNames(got.all()))
	}
}

// A create that is late ends by itself. The project is failed meanwhile, no
// Retry works beside it, and a later one takes its box.
func TestProjectsEmptyLate(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	got := captureEvents(t)
	shortBoxTime(t, 100*time.Millisecond)
	release, ended := make(chan struct{}), make(chan struct{})
	runs := make(chan string, 64)
	atBoxStep(t, func(stage string) error {
		switch runs <- stage; stage {
		case "work":
			<-release
		case "check":
			close(ended)
		}
		return nil
	})
	response := send(e, "POST", "/api/projects", emptyBody("shop", "Shop", nil), nil)
	wantProjectsCode(t, response, 503, "create_failed")
	if !strings.Contains(response.Body.String(), "did not answer within 100ms") {
		t.Errorf("the answer is %s", response.Body)
	}
	steps := len(runs)
	wantProjectsCode(t, retryOf(t, e, "shop"), 503, "create_failed")
	if p := savedProject(t, s, "shop"); p.State != "failed" || len(runs) != steps+1 { // only the mark was looked at
		t.Errorf("the project is %+v after %d and %d steps", p, steps, len(runs))
	}
	if failed := got.named("project.create_failed"); len(failed) != 2 || !is(failed[0], "stage", "no_answer") {
		t.Errorf("events: %+v", failed)
	}
	close(release)
	<-ended
	boxFree(t, s, "shop")
	atBoxStep(t, func(string) error { return nil })
	shortBoxTime(t, 10*time.Second)
	addedProject(t, retryOf(t, e, "shop"), 200)
	wantMade(t, s, "shop")
}

// When the save before the box fails nothing is made. When the save after it
// fails, the file says creating, and the next start finishes it.
func TestProjectsEmptySaveFailure(t *testing.T) {
	for _, at := range []int{1, 2} {
		t.Run(fmt.Sprintf("save %d", at), func(t *testing.T) {
			s := quietSettings(t, nil)
			e := idleEngine(t, s)
			got := captureEvents(t)
			previous, saves := writeProjects, 0
			t.Cleanup(func() { writeProjects = previous })
			writeProjects = func(s *settings, disk projectsDisk) error {
				if saves++; saves == at {
					return errors.New("disk full")
				}
				return previous(s, disk)
			}
			wantProjectsCode(t, send(e, "POST", "/api/projects", emptyBody("shop", "Shop", nil), nil), 500, "internal_error")
			if failed := got.named("project.save_failed"); len(failed) != 1 || !is(failed[0], "action", "add") || len(got.named("project.created")) != 0 {
				t.Errorf("events: %+v", got.all())
			}
			writeProjects = previous
			if at == 1 {
				if names := inProjects(t, s); len(names) != 0 || projectsFile(t, s) != "" {
					t.Errorf("the folder has %v, the file %s", names, projectsFile(t, s))
				}
				addEmptyProject(t, servedAgain(t, e, s), "shop") // the mark of before is taken
			} else {
				if p := savedProject(t, s, "shop"); p.State != "creating" {
					t.Errorf("the file has %+v", p)
				}
				servedAgain(t, e, s)
			}
			wantMade(t, s, "shop")
		})
	}
}

// Of two adds at once as the first ones ever both are made, or one when they
// have one ID.
func TestProjectsEmptyTogether(t *testing.T) {
	for _, ids := range [][]string{{"shop", "shop"}, {"shop", "docs"}} {
		t.Run(strings.Join(ids, " and "), func(t *testing.T) {
			s := quietSettings(t, nil)
			e := idleEngine(t, s)
			codes := make([]int, len(ids))
			var wait sync.WaitGroup
			for i, id := range ids {
				wait.Go(func() { codes[i] = send(e, "POST", "/api/projects", emptyBody(id, "Shop", nil), nil).Code })
			}
			wait.Wait()
			slices.Sort(codes)
			want := []int{201, 201}
			if ids[0] == ids[1] {
				want = []int{201, 409}
			}
			if !reflect.DeepEqual(codes, want) {
				t.Errorf("the answers are %v, want %v", codes, want)
			}
			for _, id := range ids {
				wantMade(t, s, id)
			}
		})
	}
}

// The token is in the list and in the box, and nowhere else.
func TestProjectsTokenHidden(t *testing.T) {
	s := quietSettings(t, nil)
	got := captureEvents(t)
	e, id := startNight(t, s, map[string]string{"1a-work.md": "Work"})
	finish(t, e, id, ended)
	var said []string
	ask := func(method, target, body string, change func(*http.Request)) {
		response := send(e, method, target, body, change)
		said = append(said, method+" "+target+": "+response.Body.String()+fmt.Sprint(response.Header()))
	}
	ask("POST", "/api/projects", emptyBody("shop", "Shop", nil), nil)
	works := failAtBoxStep(t, "token")
	ask("POST", "/api/projects", emptyBody("docs", "Docs", nil), nil)
	ask("POST", "/api/projects/docs/retry", "{}", ifMatch(projectTagOf(t, e, "docs")))
	works()
	shop, docs := savedProject(t, s, "shop"), savedProject(t, s, "docs")
	ask("PUT", "/api/projects/shop", changeBody("Shop 2", shop.Path, nil), ifMatch(projectTagOf(t, e, "shop")))
	replaceFolder(t, shop.Path)
	p := &placeRun{s: s, e: e}
	p.prompt(t, promptWith("project: shop", "Work"))
	finish(t, e, p.j.run, ended)
	for _, target := range []string{"projects", "projects/shop", "projects/docs", "runs", "runs/" + id, "runs/" + p.j.run, "status", "settings", "folders", "queue", "prompts", "history", "logs", "sources", "fs?path=" + s.folder("projects")} {
		ask("GET", "/api/"+target, "", nil)
	}
	ask("POST", "/api/projects/docs/retry", "{}", ifMatch(projectTagOf(t, e, "docs")))
	ask("DELETE", "/api/projects/shop", "{}", ifMatch(projectTagOf(t, e, "shop")))
	ask("GET", "/api/projects?state=removed", "", nil)
	for _, r := range got.all() {
		said = append(said, fmt.Sprintf("%s %s %+v %s", r.Event, r.Message, r.Data, fieldText(r.Data["err"])))
	}
	for _, text := range said {
		if strings.Contains(text, shop.Box.Token) || strings.Contains(text, docs.Box.Token) || strings.Contains(text, `"box"`) {
			t.Errorf("the token is in %s", text)
		}
	}
	if len(got.named("project.unavailable")) != 1 || len(got.named("project.create_failed")) != 2 {
		t.Errorf("the events of the test: %v", eventNames(got.all()))
	}
}

// managed_root is where a new project would be made, or nothing when NightAgent
// cannot make one.
func TestProjectsManagedRootShown(t *testing.T) {
	for name, c := range map[string]struct {
		config func(*testing.T, config)
		want   func(*settings) string
	}{
		"the default":    {func(*testing.T, config) {}, func(s *settings) string { return filepath.Join(s.path("share"), "projects") }},
		"nightagent-ssh": {wrapperIn("resume_command", "--resume", "{session_id}", "-p", "{prompt}"), func(*settings) string { return "" }},
	} {
		t.Run(name, func(t *testing.T) {
			s := quietSettings(t, func(config config) { c.config(t, config) })
			e := idleEngine(t, s)
			if got := projectsList(t, e).ManagedRoot; got == nil || *got != c.want(s) {
				t.Errorf("managed_root is %v, want %q", got, c.want(s))
			}
			if _, err := os.Lstat(s.folder("projects")); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("the list made the folder: %v", err)
			}
		})
	}
}
