package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// wantProjectsCode fails unless the answer has this status and code.
func wantProjectsCode(t *testing.T, response *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	if response.Code != status || !strings.Contains(response.Body.String(), `"code":"`+code+`"`) {
		t.Errorf("%d %s, want %d %s", response.Code, response.Body, status, code)
	}
}

// A removed ID is never free again, its folder is, and the entry stays.
func TestProjectsRemovedIDIsNeverFree(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	shop := projectFolderIn(t, s, "shop")
	addTestProject(t, e, "shop", "Shop", shop)
	addTestProject(t, e, "docs", "Docs", projectFolderIn(t, s, "docs"))
	before := projectsFile(t, s)
	if response := deleteProject(t, e, "shop", "{}"); response.Code != 200 {
		t.Fatalf("remove: %d %s", response.Code, response.Body)
	}
	disk, err := readProjects(s)
	must(t, err)
	if len(disk.Projects) != 2 || disk.Projects[0].ID != "shop" || disk.Projects[0].State != projectStateRemoved || disk.Projects[0].Path != shop {
		t.Fatalf("the entry of a removed project: %+v (file before: %s)", disk.Projects, before)
	}
	again := func(e *engine) {
		t.Helper()
		for _, id := range []string{"shop", ""} {
			response := send(e, "POST", "/api/projects", projectBody(id, "Shop", projectFolderIn(t, s, "other"+id)), nil)
			wantProjectsCode(t, response, 409, "id_exists")
			var issue scheduleError
			must(t, json.Unmarshal(response.Body.Bytes(), &issue))
			if issue.Fields["id"] == "" || !strings.Contains(issue.Message, "A removed project had this ID, and an ID is never used again. Send another id.") {
				t.Errorf("the refusal of a removed ID %q: %s", id, response.Body)
			}
			if try := send(e, "POST", "/api/projects", projectBodyWith(id, "Shop", shop, map[string]any{"dry_run": true}), nil); try.Code != 409 {
				t.Errorf("a try with a removed ID: %d %s", try.Code, try.Body)
			}
		}
	}
	again(e)
	// The ID is refused before the folder is looked at.
	wantProjectsCode(t, send(e, "POST", "/api/projects", projectBody("shop", "Shop", filepath.Join(shop, "nothing")), nil), 409, "id_exists")
	wantProjectsCode(t, sendRemoval(t, e, "/api/projects/shop", "{}", ifMatch(`"x"`)), 404, "not_found")
	wantProjectsCode(t, sendRemoval(t, e, "/api/projects/shop", "{}", ifMatch(`"x"`)), 404, "not_found")
	e = restarted(t, e, s)
	again(e)
	// The folder of a removed project is free, under another ID and without a warning.
	response := send(e, "POST", "/api/projects", projectBody("shop-2", "Shop 2", shop), nil)
	if added := addedProject(t, response, 201); len(added.Warnings) != 0 {
		t.Errorf("a folder of a removed project gave %v", added.Warnings)
	}
	one := send(e, "GET", "/api/projects/shop", "", nil)
	var item projectItem
	must(t, json.Unmarshal(one.Body.Bytes(), &item))
	if one.Code != 200 || item.State != projectStateRemoved || item.Status.Folder != "unchecked" {
		t.Errorf("GET of a removed project: %d %s", one.Code, one.Body)
	}
}

func TestProjectsListStates(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	addTestProject(t, e, "shop", "Shop", projectFolderIn(t, s, "shop"))
	addTestProject(t, e, "docs", "Docs", projectFolderIn(t, s, "docs"))
	deleteProject(t, e, "docs", "{}")
	ids := func(target string) []string {
		response := send(e, "GET", target, "", nil)
		if response.Code != 200 {
			t.Fatalf("GET %s: %d %s", target, response.Code, response.Body)
		}
		var answer projectsAnswer
		must(t, json.Unmarshal(response.Body.Bytes(), &answer))
		got := []string{}
		for _, item := range answer.Items {
			got = append(got, item.ID+":"+item.State+":"+item.Status.Folder)
		}
		return got
	}
	for target, want := range map[string]string{
		"/api/projects": "shop:active:ok", "/api/projects?state=removed": "docs:removed:unchecked", "/api/projects?state=trashed": "",
	} {
		if got := strings.Join(ids(target), ","); got != want {
			t.Errorf("GET %s lists %q, want %q", target, got, want)
		}
	}
	for _, target := range []string{"/api/projects?state=x", "/api/projects?state=", "/api/projects?state=active", "/api/projects?state=removed&state=trashed"} {
		wantProjectsCode(t, send(e, "GET", target, "", nil), 400, "invalid_request")
	}
}

func TestProjectsTags(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	one, two := projectFolderIn(t, s, "one"), projectFolderIn(t, s, "two")
	created := send(e, "POST", "/api/projects", projectBody("one", "One", one), nil)
	tried := send(e, "POST", "/api/projects", projectBodyWith("try", "Try", projectFolderIn(t, s, "try"), map[string]any{"dry_run": true}), nil)
	if tried.Code != 200 || tried.Header().Get("ETag") != "" {
		t.Errorf("a try: %d with the ETag %q", tried.Code, tried.Header().Get("ETag"))
	}
	addTestProject(t, e, "two", "Two", two)
	tagOne, tagTwo := projectTagOf(t, e, "one"), projectTagOf(t, e, "two")
	if created.Header().Get("ETag") != tagOne || tagOne == tagTwo {
		t.Errorf("the tag of the add %q, of GET one %q and %q", created.Header().Get("ETag"), tagOne, tagTwo)
	}
	// The folder of a project going missing is no edit.
	must(t, os.Remove(two))
	if projectTagOf(t, e, "two") != tagTwo {
		t.Error("a folder that is gone changed the tag")
	}
	before := projectsFile(t, s)
	wantProjectsCode(t, sendRemoval(t, e, "/api/projects/one", "{}", nil), 428, "precondition_required")
	wantProjectsCode(t, sendRemoval(t, e, "/api/projects/one", "{}", ifMatch("no quotes")), 400, "invalid_request")
	old := sendRemoval(t, e, "/api/projects/one", "{}", ifMatch(tagTwo))
	wantProjectsCode(t, old, 412, "revision_changed")
	if !strings.Contains(old.Body.String(), "This project changed since it was opened. Read it again and repeat your change.") {
		t.Errorf("the message of 412: %s", old.Body)
	}
	wantProjectsCode(t, sendRemoval(t, e, "/api/projects/nothing", "{}", ifMatch(tagOne)), 404, "not_found")
	if projectsFile(t, s) != before {
		t.Fatal("a refusal wrote the file")
	}
	// A change of another project is no conflict, and the tag of the add works.
	if response := sendRemoval(t, e, "/api/projects/two", "{}", ifMatch(tagTwo)); response.Code != 200 {
		t.Fatalf("remove two: %d %s", response.Code, response.Body)
	}
	if response := sendRemoval(t, e, "/api/projects/one", "{}", ifMatch(created.Header().Get("ETag"))); response.Code != 200 {
		t.Errorf("remove one with the tag of its add: %d %s", response.Code, response.Body)
	}
}

// The body of a removal: what it may say, and that a refusal leaves the file
// and the folder as they are.
func TestProjectsRemoveBody(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	shop := projectFolderIn(t, s, "shop")
	write(t, filepath.Join(shop, "keep.txt"), "kept")
	addTestProject(t, e, "shop", "Shop", shop)
	managed := newProject("made", "Made", projectFolderIn(t, s, "made"), time.Now().UTC().Truncate(time.Second))
	managed.Managed = true
	e.mu.Lock()
	e.projects.Projects = append(e.projects.Projects, managed)
	hand := e.projects
	e.mu.Unlock()
	must(t, writeProjects(s, hand))
	before := projectsFile(t, s)
	for _, c := range []struct {
		name, id, body string
		status         int
		code, field    string
	}{
		{"trash of a folder that is not managed", "shop", `{"files":"trash"}`, 409, "not_managed", "files"},
		{"trash of a managed folder without a box", "made", `{"files":"trash"}`, 409, "not_managed", "files"},
		{"another word", "shop", `{"files":"delete"}`, 422, "invalid_project", "files"},
		{"an empty word", "shop", `{"files":""}`, 422, "invalid_project", "files"},
		{"an unknown field", "shop", `{"files":"keep","force":true}`, 400, "invalid_request", ""},
		{"no body", "shop", ``, 400, "invalid_request", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			response := sendRemoval(t, e, "/api/projects/"+c.id, c.body, ifMatch(projectTagOf(t, e, c.id)))
			wantProjectsCode(t, response, c.status, c.code)
			var issue scheduleError
			must(t, json.Unmarshal(response.Body.Bytes(), &issue))
			if c.field != "" && issue.Fields[c.field] == "" {
				t.Errorf("no fields.%s: %s", c.field, response.Body)
			}
			if projectsFile(t, s) != before {
				t.Error("the file changed")
			}
			if b, err := os.ReadFile(filepath.Join(shop, "keep.txt")); err != nil || string(b) != "kept" {
				t.Errorf("the folder: %q %v", b, err)
			}
		})
	}
	// The word is looked at before the tag: a body that is wrong answers 422 without one.
	wantProjectsCode(t, sendRemoval(t, e, "/api/projects/shop", `{"files":"x"}`, nil), 422, "invalid_project")
	for i, body := range []string{`{}`, `{"files":"keep"}`} {
		id := fmt.Sprintf("again%d", i)
		addTestProject(t, e, id, "Again", projectFolderIn(t, s, id))
		if response := deleteProject(t, e, id, body); response.Code != 200 {
			t.Errorf("remove with %s: %d %s", body, response.Code, response.Body)
		}
	}
}

// A file that this release cannot read stops the projects and nothing else,
// until a restart reads a good one.
func TestProjectsFileFault(t *testing.T) {
	for name, content := range map[string]string{
		"a later version": `{"version":2,"projects":[{"id":"a","temporary":true}]}`,
		"damaged JSON":    `{"version":1,"projects":[`,
	} {
		t.Run(name, func(t *testing.T) {
			s := quietSettings(t, nil)
			projectsFileOf(t, s, content)
			got := captureEvents(t)
			e := idleEngine(t, s) // the file does not stop the start
			requests := [][3]string{
				{"GET", "/api/projects", ""},
				{"GET", "/api/projects/a", ""},
				{"POST", "/api/projects", projectBody("a", "A", projectFolderIn(t, s, "a"))},
				{"POST", "/api/projects", projectBodyWith("a", "A", projectFolderIn(t, s, "b"), map[string]any{"dry_run": true})},
				{"DELETE", "/api/projects/a", "{}"},
			}
			for _, request := range requests {
				response := send(e, request[0], request[1], request[2], ifMatch(`"x"`))
				var issue scheduleError
				must(t, json.Unmarshal(response.Body.Bytes(), &issue))
				if response.Code != 503 || issue.Code != "projects_unavailable" || issue.Retryable ||
					issue.Message != "NightAgent cannot read the projects in "+projectsPath(s)+". Correct or move the file, then restart NightAgent. See the service log." {
					t.Errorf("%s %s: %d %s", request[0], request[1], response.Code, response.Body)
				}
			}
			if failed := got.named("project.state_failed"); len(failed) != 1 || !is(failed[0], "file", projectsPath(s)) {
				t.Errorf("project.state_failed: %+v", failed)
			}
			if failed := got.named("request.failed"); len(failed) != 0 {
				t.Errorf("request.failed for the 503s: %+v", failed)
			}
			if projectsFile(t, s) != content {
				t.Error("the file changed")
			}
			for _, target := range []string{"/api/status", "/api/queue", "/api/folders"} {
				if response := send(e, "GET", target, "", nil); response.Code != 200 {
					t.Errorf("GET %s with an unreadable projects file: %d %s", target, response.Code, response.Body)
				}
			}
			// Correcting the file changes nothing until a restart.
			write(t, projectsPath(s), `{"version":1,"projects":[]}`)
			if response := send(e, "GET", "/api/projects", "", nil); response.Code != 503 {
				t.Errorf("a corrected file without a restart: %d", response.Code)
			}
			e = restarted(t, e, s)
			if response := send(e, "GET", "/api/projects", "", nil); response.Code != 200 {
				t.Errorf("a corrected file after a restart: %d %s", response.Code, response.Body)
			}
		})
	}
}

// A save that fails undoes the change in memory, stops the projects until a
// restart, and leaves the old list in the file.
func TestProjectsSaveFailure(t *testing.T) {
	for _, action := range []string{"add", "remove"} {
		t.Run(action, func(t *testing.T) {
			s := quietSettings(t, nil)
			e := idleEngine(t, s)
			addTestProject(t, e, "shop", "Shop", projectFolderIn(t, s, "shop"))
			before, tag := projectsFile(t, s), projectTagOf(t, e, "shop")
			previous := writeProjects
			t.Cleanup(func() { writeProjects = previous })
			writeProjects = func(*settings, projectsDisk) error { return errors.New("disk full") }
			got := captureEvents(t)
			var response *httptest.ResponseRecorder
			if action == "add" {
				response = send(e, "POST", "/api/projects", projectBody("docs", "Docs", projectFolderIn(t, s, "docs")), nil)
			} else {
				response = sendRemoval(t, e, "/api/projects/shop", "{}", ifMatch(tag))
			}
			wantProjectsCode(t, response, 500, "internal_error")
			e.mu.Lock()
			held := append([]project{}, e.projects.Projects...)
			e.mu.Unlock()
			if len(held) != 1 || held[0].State != projectActive {
				t.Errorf("the list in memory after the failure: %+v", held)
			}
			if failed := got.named("project.save_failed"); len(failed) != 1 || !is(failed[0], "action", action) || !is(failed[0], "file", projectsPath(s)) {
				t.Errorf("project.save_failed: %+v", failed)
			}
			wantProjectsCode(t, send(e, "GET", "/api/projects", "", nil), 503, "projects_unavailable")
			again := sendRemoval(t, e, "/api/projects/shop", "{}", ifMatch(tag))
			wantProjectsCode(t, again, 503, "projects_unavailable")
			if !strings.Contains(again.Body.String(), "NightAgent could not save the projects in "+projectsPath(s)+". Check the free space and permissions of the results folder, then restart NightAgent.") {
				t.Errorf("the message of the save fault: %s", again.Body)
			}
			if len(got.named("project.save_failed")) != 1 || projectsFile(t, s) != before {
				t.Error("a second event, or the file changed")
			}
			writeProjects = previous
			e = restarted(t, e, s)
			if list := projectsList(t, e); len(list.Items) != 1 || list.Items[0].ID != "shop" || list.Items[0].State != projectActive {
				t.Errorf("after a restart: %+v", list.Items)
			}
		})
	}
}

// When only the sync after the rename failed, the file has the change already.
// The request fails and the projects stop, and the next start reads the file.
func TestProjectsSaveUnsynced(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	addTestProject(t, e, "shop", "Shop", projectFolderIn(t, s, "shop"))
	previous := writeProjects
	t.Cleanup(func() { writeProjects = previous })
	writeProjects = func(s *settings, disk projectsDisk) error { return errors.Join(previous(s, disk), errUnsynced) }
	got := captureEvents(t)
	wantProjectsCode(t, sendRemoval(t, e, "/api/projects/shop", "{}", ifMatch(projectTagOf(t, e, "shop"))), 500, "internal_error")
	wantProjectsCode(t, send(e, "GET", "/api/projects/shop", "", nil), 503, "projects_unavailable")
	failed := got.named("project.save_failed")
	if len(failed) != 1 || !strings.Contains(fmt.Sprint(failed[0].Data["err"]), "the file was replaced") || len(got.named("project.removed")) != 0 {
		t.Errorf("project.save_failed: %+v", failed)
	}
	writeProjects = previous
	e = restarted(t, e, s)
	if list := projectsList(t, e); len(list.Items) != 0 {
		t.Errorf("after the restart: %+v", list.Items)
	}
}

// Adds, removals and lists at the same time lose nothing.
func TestProjectsConcurrentChanges(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	const each = 6
	for i := range each {
		addTestProject(t, e, fmt.Sprintf("old%d", i), "Old", projectFolderIn(t, s, fmt.Sprintf("old%d", i)))
	}
	var wait sync.WaitGroup
	failures := make(chan string, 3*each)
	for i := range each {
		folder := projectFolderIn(t, s, fmt.Sprintf("new%d", i))
		oldID := fmt.Sprintf("old%d", i)
		oldTag := projectTagOf(t, e, oldID)
		wait.Add(3)
		go func() {
			defer wait.Done()
			if r := send(e, "POST", "/api/projects", projectBody(fmt.Sprintf("new%d", i), "New", folder), nil); r.Code != 201 {
				failures <- fmt.Sprintf("add: %d %s", r.Code, r.Body)
			}
		}()
		go func() {
			defer wait.Done()
			if r := sendRemoval(t, e, "/api/projects/"+oldID, "{}", ifMatch(oldTag)); r.Code != 200 {
				failures <- fmt.Sprintf("remove: %d %s", r.Code, r.Body)
			}
		}()
		go func() {
			defer wait.Done()
			if r := send(e, "GET", "/api/projects", "", nil); r.Code != 200 {
				failures <- fmt.Sprintf("list: %d %s", r.Code, r.Body)
			}
		}()
	}
	wait.Wait()
	close(failures)
	for failure := range failures {
		t.Error(failure)
	}
	if got := projectsList(t, e); len(got.Items) != each {
		t.Errorf("%d projects are in use, want %d", len(got.Items), each)
	}
	disk, err := readProjects(s)
	must(t, err)
	if len(disk.Projects) != 2*each {
		t.Errorf("the file has %d entries, want %d", len(disk.Projects), 2*each)
	}
}
