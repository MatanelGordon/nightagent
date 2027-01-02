package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

// clockAt makes projectNow tell t for the rest of the test.
func clockAt(t *testing.T, at time.Time) {
	t.Helper()
	previous := projectNow
	t.Cleanup(func() { projectNow = previous })
	projectNow = func() time.Time { return at }
}

// changeBody is a body of PUT with the two properties that every change has.
func changeBody(name, path string, more map[string]any) string {
	body := map[string]any{"name": name, "path": path}
	maps.Copy(body, more)
	b, _ := json.Marshal(body)
	return string(b)
}

// putProject changes a project with the tag that it has now.
func putProject(t *testing.T, e *engine, id, body string) *httptest.ResponseRecorder {
	t.Helper()
	return send(e, "PUT", "/api/projects/"+id, body, ifMatch(projectTagOf(t, e, id)))
}

// changedProject reads the answer of a PUT, or fails the test.
func changedProject(t *testing.T, response *httptest.ResponseRecorder) projectAnswer {
	t.Helper()
	return addedProject(t, response, 200)
}

// wantFieldRefused fails unless the answer is 422 invalid_project for field.
func wantFieldRefused(t *testing.T, response *httptest.ResponseRecorder, field, says string) {
	t.Helper()
	wantProjectsCode(t, response, 422, "invalid_project")
	var body struct {
		Fields map[string]string `json:"fields"`
	}
	must(t, json.Unmarshal(response.Body.Bytes(), &body))
	if body.Fields[field] == "" || !strings.Contains(body.Fields[field], says) {
		t.Errorf("fields.%s is %q, want %q: %s", field, body.Fields[field], says, response.Body)
	}
}

func TestProjectsAPIChangeEveryField(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	first := time.Date(2027, 1, 2, 8, 0, 0, 0, time.UTC)
	clockAt(t, first)
	folder := projectFolderIn(t, s, "shop")
	addTestProject(t, e, "shop", "Shop", folder)
	clockAt(t, first.Add(90*time.Minute+700*time.Millisecond))
	body := changeBody(" Shop site ", folder, map[string]any{
		"description": "The shop.", "context": "docs", "decisions": "strict", "one_at_a_time": false,
		"defaults": map[string]any{"model": "m1", "timeout": "2h", "max_retries": 3, "extra_args": []string{"--x"}},
	})
	response := putProject(t, e, "shop", body)
	answer := changedProject(t, response)
	want := newProject("shop", "Shop site", folder, first)
	want.Description, want.Context, want.Decisions, want.OneAtATime = "The shop.", "docs", "strict", false
	retries := 3
	want.Defaults = projectDefaults{Model: "m1", Timeout: "2h", MaxRetries: &retries, ExtraArgs: []string{"--x"}}
	want.Edited = first.Add(90 * time.Minute)
	if !strings.Contains(response.Body.String(), `"warnings":[]`) {
		t.Errorf("warnings are not []: %s", response.Body)
	}
	if !reflect.DeepEqual(answer.project, want) || answer.Status.Folder != "ok" || len(answer.Warnings) != 0 {
		t.Errorf("answer %+v, want %+v", answer, want)
	}
	if response.Header().Get("ETag") != projectTag(want) {
		t.Errorf("ETag %s, want %s", response.Header().Get("ETag"), projectTag(want))
	}
	check := func(e *engine, where string) {
		got := projectsList(t, e)
		if len(got.Items) != 1 || !reflect.DeepEqual(got.Items[0].project, want) || projectTagOf(t, e, "shop") != projectTag(want) {
			t.Errorf("%s: %+v", where, got.Items)
		}
	}
	check(e, "GET")
	check(restarted(t, e, s), "after a restart")
}

func TestProjectsAPIChangeLeftOutGetsDefaults(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	folder := projectFolderIn(t, s, "shop")
	more := map[string]any{"description": "d", "context": "c", "decisions": "loose", "one_at_a_time": false,
		"defaults": map[string]any{"model": "m", "extra_args": []string{"a"}}}
	send(e, "POST", "/api/projects", projectBodyWith("shop", "Shop", folder, more), nil)
	answer := changedProject(t, putProject(t, e, "shop", changeBody("Shop", folder, nil)))
	want := newProject("shop", "Shop", folder, answer.Created)
	want.Edited = answer.Edited
	if !reflect.DeepEqual(answer.project, want) {
		t.Errorf("after a bare PUT: %+v, want %+v", answer.project, want)
	}
	if !strings.Contains(projectsFile(t, s), `"extra_args": []`) {
		t.Error("extra_args is not [] in the file")
	}
}

func TestProjectsAPIChangeFixedFields(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	folder := projectFolderIn(t, s, "shop")
	addTestProject(t, e, "shop", "Shop", folder)
	stored := projectsList(t, e).Items[0]
	refused := map[string]map[string]any{
		"id":      {"id": "other"},
		"machine": {"machine": "nas"},
		"managed": {"managed": true},
		"origin":  {"origin": map[string]any{"kind": "clone"}},
	}
	for field, extra := range refused {
		response := putProject(t, e, "shop", changeBody("Shop", folder, extra))
		wantFieldRefused(t, response, field, "cannot change")
	}
	at := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	wantFieldRefused(t, putProject(t, e, "shop", changeBody("Shop", folder, map[string]any{"origin": map[string]any{"kind": "folder", "at": at}})), "origin", "cannot change")
	same := map[string]any{"id": "shop", "machine": "", "managed": false, "origin": map[string]any{"kind": "folder"}}
	response := putProject(t, e, "shop", changeBody("Shop 2", folder, same))
	if got := changedProject(t, response); got.Name != "Shop 2" || got.Created != stored.Created {
		t.Errorf("unchanged fixed fields: %+v", got)
	}
}

func TestProjectsAPIChangeOriginTimeCompared(t *testing.T) {
	s := quietSettings(t, nil)
	folder := projectFolderIn(t, s, "shop")
	at := time.Date(2027, 1, 1, 10, 0, 0, 0, time.UTC)
	disk := projectsDisk{Version: projectsVersion, Projects: []project{newProject("shop", "Shop", folder, at)}}
	disk.Projects[0].Origin.At = &at
	b, _ := json.Marshal(disk)
	projectsFileOf(t, s, string(b))
	e := idleEngine(t, s)
	sameInstant := at.In(time.FixedZone("x", 3600)).Format(time.RFC3339)
	body := `{"name":"Shop","path":` + fmt.Sprintf("%q", folder) + `,"origin":{"kind":"folder","at":"` + sameInstant + `"}}`
	changedProject(t, send(e, "PUT", "/api/projects/shop", body, ifMatch(projectTagOf(t, e, "shop"))))
}

func TestProjectsAPIChangeRequestErrors(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	folder := projectFolderIn(t, s, "shop")
	addTestProject(t, e, "shop", "Shop", folder)
	tag := projectTagOf(t, e, "shop")
	good := changeBody("Shop", folder, nil)
	before := projectsFile(t, s)
	put := func(target, body string, change func(*http.Request)) *httptest.ResponseRecorder {
		return send(e, "PUT", target, body, change)
	}
	wantProjectsCode(t, put("/api/projects/shop", good, nil), 428, "precondition_required")
	wantProjectsCode(t, put("/api/projects/shop", good, func(r *http.Request) { r.Header.Set("If-Match", "nope") }), 400, "invalid_request")
	wantProjectsCode(t, put("/api/projects/Bad_ID", good, ifMatch(tag)), 400, "invalid_request")
	wantProjectsCode(t, put("/api/projects/shop", "{", ifMatch(tag)), 400, "invalid_request")
	for _, extra := range []string{`"state":"removed"`, `"created":"2020-01-01T00:00:00Z"`, `"edited":"2020-01-01T00:00:00Z"`, `"status":{}`,
		`"from":{"kind":"folder"}`, `"dry_run":true`, `"unknown":1`, `"description":null`, `"temporary":null`, `"defaults":null`} {
		body := `{"name":"Shop","path":` + fmt.Sprintf("%q", folder) + `,` + extra + `}`
		wantProjectsCode(t, put("/api/projects/shop", body, ifMatch(tag)), 400, "invalid_request")
	}
	wantFieldRefused(t, put("/api/projects/shop", `{"path":`+fmt.Sprintf("%q", folder)+`}`, ifMatch(tag)), "name", "name")
	wantFieldRefused(t, put("/api/projects/shop", `{"name":"Shop"}`, ifMatch(tag)), "path", "path")
	for field, more := range map[string]map[string]any{
		"description": {"description": strings.Repeat("d", 4001)}, "decisions": {"decisions": "wild"},
		"context": {"context": "../x"}, "defaults.timeout": {"defaults": map[string]any{"timeout": "soon"}},
		"temporary": {"temporary": map[string]int{"days": 3}},
	} {
		wantFieldRefused(t, put("/api/projects/shop", changeBody("Shop", folder, more), ifMatch(tag)), field, "")
	}
	wantFieldRefused(t, put("/api/projects/shop", changeBody(" ", folder, nil), ifMatch(tag)), "name", "name")
	wantFieldRefused(t, put("/api/projects/shop", changeBody("S", folder, map[string]any{"context": "managed"}), ifMatch(tag)), "context", "existing folder")
	if projectsFile(t, s) != before {
		t.Error("a refused PUT changed the file")
	}
}

func TestProjectsAPIChangeNotThereStaleNotReady(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	folder := projectFolderIn(t, s, "shop")
	addTestProject(t, e, "shop", "Shop", folder)
	addTestProject(t, e, "gone", "Gone", projectFolderIn(t, s, "gone"))
	goneTag := projectTagOf(t, e, "gone")
	deleteProject(t, e, "gone", "{}")
	tag := projectTagOf(t, e, "shop")
	body := changeBody("Shop", folder, nil)
	wantProjectsCode(t, send(e, "PUT", "/api/projects/nobody", body, ifMatch(tag)), 404, "not_found")
	wantProjectsCode(t, send(e, "PUT", "/api/projects/gone", body, ifMatch(goneTag)), 404, "not_found")
	changedProject(t, send(e, "PUT", "/api/projects/shop", changeBody("One", folder, nil), ifMatch(tag)))
	stale := send(e, "PUT", "/api/projects/shop", changeBody("Two", folder, nil), ifMatch(tag))
	wantProjectsCode(t, stale, 412, "revision_changed")
	removal := sendRemoval(t, e, "/api/projects/shop", "{}", ifMatch(tag))
	if stale.Body.String() != removal.Body.String() {
		t.Errorf("the 412 of PUT and DELETE differ:\n%s\n%s", stale.Body, removal.Body)
	}
	wantProjectsCode(t, send(e, "PUT", "/api/projects/shop", body, ifMatch(`"x"`)), 412, "revision_changed")

	for _, state := range []string{"creating", "failed", "trashing", "trashed", "deleting"} {
		disk, err := readProjects(s)
		must(t, err)
		disk.Projects[0].State, disk.Projects[0].Trash = state, nil
		if state == "trashing" || state == "deleting" {
			disk.Projects[0].Trash = testTrash("shop")
		}
		b, _ := json.Marshal(disk)
		projectsFileOf(t, s, string(b))
		e = restarted(t, e, s)
		response := send(e, "PUT", "/api/projects/shop", body, ifMatch(projectTag(disk.Projects[0])))
		wantProjectsCode(t, response, 409, "not_ready")
	}
}

func TestProjectsAPIChangeSameTagOnce(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	folder := projectFolderIn(t, s, "shop")
	addTestProject(t, e, "shop", "Shop", folder)
	tag := projectTagOf(t, e, "shop")
	var wait sync.WaitGroup
	codes := make(chan int, 2)
	for _, name := range []string{"One", "Two"} {
		wait.Add(1)
		go func() {
			defer wait.Done()
			codes <- send(e, "PUT", "/api/projects/shop", changeBody(name, folder, nil), ifMatch(tag)).Code
		}()
	}
	wait.Wait()
	close(codes)
	got := map[int]int{}
	for code := range codes {
		got[code]++
	}
	if got[200] != 1 || got[412] != 1 {
		t.Errorf("two PUTs with one tag gave %v, want one 200 and one 412", got)
	}
}

func TestProjectsAPIChangeNothingChanged(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	folder := projectFolderIn(t, s, "shop")
	clockAt(t, time.Date(2027, 1, 2, 8, 0, 0, 0, time.UTC))
	addTestProject(t, e, "shop", "Shop", folder)
	clockAt(t, time.Date(2027, 1, 3, 8, 0, 0, 0, time.UTC))
	before, tag := projectsFile(t, s), projectTagOf(t, e, "shop")
	got := captureEvents(t)
	response := send(e, "PUT", "/api/projects/shop", changeBody("Shop", folder, nil), ifMatch(tag))
	answer := changedProject(t, response)
	if projectsFile(t, s) != before || response.Header().Get("ETag") != tag || answer.Edited.Day() != 2 {
		t.Errorf("a PUT without change saved: edited %v", answer.Edited)
	}
	if len(got.named("project.changed")) != 0 {
		t.Error("a PUT without change has an event")
	}
}

func TestProjectsAPIChangeSaveFailure(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	folder := projectFolderIn(t, s, "shop")
	addTestProject(t, e, "shop", "Shop", folder)
	before, tag := projectsFile(t, s), projectTagOf(t, e, "shop")
	previous := writeProjects
	t.Cleanup(func() { writeProjects = previous })
	writeProjects = func(*settings, projectsDisk) error { return errors.New("disk full") }
	got := captureEvents(t)
	wantProjectsCode(t, send(e, "PUT", "/api/projects/shop", changeBody("New", folder, nil), ifMatch(tag)), 500, "internal_error")
	if failed := got.named("project.save_failed"); len(failed) != 1 || !is(failed[0], "action", "change") {
		t.Errorf("project.save_failed: %+v", failed)
	}
	if len(got.named("project.changed")) != 0 || projectsFile(t, s) != before {
		t.Error("a failed save has an event or changed the file")
	}
	e.mu.Lock()
	name := e.projects.Projects[0].Name
	e.mu.Unlock()
	if name != "Shop" {
		t.Errorf("the name in memory is %q", name)
	}
	wantProjectsCode(t, send(e, "GET", "/api/projects/shop", "", nil), 503, "projects_unavailable")
}

func TestProjectsAPIChangeManaged(t *testing.T) {
	s := quietSettings(t, nil)
	folder := projectFolderIn(t, s, "made")
	p := newProject("made", "Made", folder, time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC))
	p.Managed = true
	b, _ := json.Marshal(projectsDisk{Version: projectsVersion, Projects: []project{p}})
	projectsFileOf(t, s, string(b))
	e := idleEngine(t, s)
	for _, days := range []int{0, 366} {
		response := putProject(t, e, "made", changeBody("Made", folder, map[string]any{"temporary": map[string]int{"days": days}}))
		wantFieldRefused(t, response, "temporary.days", "1")
	}
	wantFieldRefused(t, putProject(t, e, "made", changeBody("Made", filepath.Join(filepath.Dir(folder), "else"), nil)), "path", "made")
	more := map[string]any{"temporary": map[string]int{"days": 30}, "context": "managed"}
	answer := changedProject(t, putProject(t, e, "made", changeBody("Made", folder, more)))
	if answer.Temporary == nil || answer.Temporary.Days != 30 || answer.Context != "managed" || !answer.Managed {
		t.Errorf("managed change: %+v", answer.project)
	}
}

func TestProjectsActionsRouting(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	var seen []string
	projectActions["probe"] = projectAction{http.MethodPost, func(e *engine, w http.ResponseWriter, r *http.Request, id string) {
		seen = append(seen, id)
		w.WriteHeader(http.StatusNoContent)
	}}
	t.Cleanup(func() { delete(projectActions, "probe") })
	if r := send(e, "POST", "/api/projects/shop/probe", "", nil); r.Code != 204 || len(seen) != 1 || seen[0] != "shop" {
		t.Errorf("a known action: %d %s %v", r.Code, r.Body, seen)
	}
	wantProjectsCode(t, send(e, "GET", "/api/projects/shop/probe", "", nil), 404, "not_found")
	wantProjectsCode(t, send(e, "POST", "/api/projects/shop/other", "", nil), 404, "not_found")
	wantProjectsCode(t, send(e, "POST", "/api/projects/Bad_ID/probe", "", nil), 400, "invalid_request")
	delete(projectActions, "probe")
	wantProjectsCode(t, send(e, "POST", "/api/projects/shop/probe", "", nil), 404, "not_found")
	if len(seen) != 1 {
		t.Error("a removed action still ran")
	}
}
