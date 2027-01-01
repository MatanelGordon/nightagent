package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

type projectsAnswer struct {
	ETag    string        `json:"etag"`
	SavedIn string        `json:"saved_in"`
	Items   []projectItem `json:"items"`
	// The four keys that the list has from the start and that nothing fills yet.
	Machines    json.RawMessage `json:"machines"`
	ManagedRoot *string         `json:"managed_root"`
	Disk        json.RawMessage `json:"disk"`
	Issue       json.RawMessage `json:"issue"`
}

// ifMatch sends the tag that a request read the list with.
func ifMatch(tag string) func(*http.Request) {
	return func(r *http.Request) { r.Header.Set("If-Match", tag) }
}

// projectsList reads GET /api/projects, or fails the test.
func projectsList(t *testing.T, e *engine) projectsAnswer {
	t.Helper()
	response := send(e, "GET", "/api/projects", "", nil)
	if response.Code != 200 {
		t.Fatalf("GET /api/projects: %d %s", response.Code, response.Body)
	}
	var answer projectsAnswer
	must(t, json.Unmarshal(response.Body.Bytes(), &answer))
	if answer.ETag == "" || answer.ETag != response.Header().Get("ETag") {
		t.Fatalf("etag %q, header %q", answer.ETag, response.Header().Get("ETag"))
	}
	return answer
}

// projectFolderIn makes a folder apart from NightAgent's own folders, with
// its links resolved, as a project stores it.
func projectFolderIn(t *testing.T, _ *settings, name string) string {
	t.Helper()
	folder := filepath.Join(resolvedFolder(t.TempDir()), name)
	must(t, os.MkdirAll(folder, 0700))
	return folder
}

func projectBody(id, name, folder string) string {
	return projectBodyWith(id, name, folder, nil)
}

// projectBodyWith is the body of an add with more properties than the three
// that every add has.
func projectBodyWith(id, name, folder string, more map[string]any) string {
	body := map[string]any{"id": id, "name": name, "from": projectFrom{Kind: "folder", Path: folder}}
	maps.Copy(body, more)
	b, _ := json.Marshal(body)
	return string(b)
}

func projectBodyFrom(id, name string, from projectFrom) string {
	b, _ := json.Marshal(map[string]any{"id": id, "name": name, "from": from})
	return string(b)
}

// addTestProject adds a project over the API, or fails the test.
func addTestProject(t *testing.T, e *engine, id, name, folder string) {
	t.Helper()
	response := send(e, "POST", "/api/projects", projectBody(id, name, folder), ifMatch(projectsList(t, e).ETag))
	if response.Code != 201 {
		t.Fatalf("POST /api/projects: %d %s", response.Code, response.Body)
	}
}

// projectsFile is the file as it is, "" when it is missing.
func projectsFile(t *testing.T, s *settings) string {
	t.Helper()
	b, err := os.ReadFile(projectsPath(s))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(b)
}

func TestProjectsAPIListEmpty(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	response := send(e, "GET", "/api/projects", "", nil)
	if response.Code != 200 || !strings.Contains(response.Body.String(), `"items":[]`) {
		t.Fatalf("the empty list: %d %s", response.Code, response.Body)
	}
	answer := projectsList(t, e)
	if answer.SavedIn != projectsPath(s) || answer.ETag != `"`+digest(nil)+`"` {
		t.Errorf("the empty list: %+v", answer)
	}
	if string(answer.Machines) != "[]" || answer.ManagedRoot == nil || *answer.ManagedRoot != "" || string(answer.Disk) != "null" || string(answer.Issue) != "null" {
		t.Errorf("machines, managed_root, disk and issue of the empty list: %s", response.Body)
	}
	if _, err := os.Lstat(filepath.Dir(projectsPath(s))); !os.IsNotExist(err) {
		t.Errorf("a list made the folder: %v", err)
	}
}

func TestProjectsAPIAddListDelete(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	folder := projectFolderIn(t, s, "shop")
	write(t, filepath.Join(folder, "keep.txt"), "kept")
	first := projectsList(t, e)
	response := send(e, "POST", "/api/projects", projectBody("", " Shop site ", folder+"/"), ifMatch(first.ETag))
	if response.Code != 201 {
		t.Fatalf("add: %d %s", response.Code, response.Body)
	}
	var added projectItem
	must(t, json.Unmarshal(response.Body.Bytes(), &added))
	want := newProject("shop-site", "Shop site", folder, added.Created)
	if !reflect.DeepEqual(added, projectItem{project: want, Status: projectStatus{Folder: "ok"}}) || added.Created.IsZero() {
		t.Errorf("added %+v", added)
	}
	for _, part := range []string{`"path":`, `"machine":""`, `"description":""`, `"context":""`, `"decisions":"normal"`, `"max_retries":null`, `"extra_args":[]`,
		`"one_at_a_time":true`, `"managed":false`, `"origin":{"kind":"folder"}`, `"temporary":null`, `"state":"active"`, `"edited":`, `"status":{"folder":"ok"}`} {
		if !strings.Contains(response.Body.String(), part) {
			t.Errorf("the item has no %s: %s", part, response.Body)
		}
	}
	if strings.Contains(response.Body.String(), `"folder":"/`) {
		t.Errorf("the item has the key folder: %s", response.Body)
	}
	listed := projectsList(t, e)
	if len(listed.Items) != 1 || !reflect.DeepEqual(listed.Items[0], added) || listed.ETag == first.ETag || listed.ETag != response.Header().Get("ETag") {
		t.Fatalf("listed %+v, added %+v with %s", listed, added, response.Header().Get("ETag"))
	}
	addTestProject(t, e, "docs", "Docs", projectFolderIn(t, s, "docs"))
	response = send(e, "DELETE", "/api/projects/shop-site", "{}", ifMatch(projectsList(t, e).ETag))
	var rest projectsAnswer
	must(t, json.Unmarshal(response.Body.Bytes(), &rest))
	if response.Code != 200 || len(rest.Items) != 1 || rest.Items[0].ID != "docs" || rest.ETag != response.Header().Get("ETag") {
		t.Fatalf("remove: %d %s", response.Code, response.Body)
	}
	if got := projectsList(t, e); len(got.Items) != 1 || got.ETag != rest.ETag {
		t.Errorf("after the removal: %+v", got)
	}
	if b, err := os.ReadFile(filepath.Join(folder, "keep.txt")); err != nil || string(b) != "kept" {
		t.Errorf("the folder of a removed project: %q, %v", b, err)
	}
}

func TestProjectsAPIRefusals(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	shop := projectFolderIn(t, s, "shop")
	dir := filepath.Dir(shop)
	folder := func(path string) string {
		must(t, os.MkdirAll(path, 0700))
		return path
	}
	free := folder(filepath.Join(dir, "free"))
	braced := folder(filepath.Join(dir, "{free}"))
	keys := folder(filepath.Join(dir, "keys"))
	t.Setenv("CREDENTIALS_DIRECTORY", keys)
	write(t, filepath.Join(dir, "file.txt"), "a file")
	addTestProject(t, e, "shop", "Shop site", shop)
	links := os.Symlink(filepath.Join(dir, "nothing"), filepath.Join(dir, "dangling")) == nil &&
		os.Symlink(shop, filepath.Join(dir, "alias")) == nil &&
		os.Symlink(s.folder("inbox"), filepath.Join(dir, "in")) == nil
	closed := filepath.Join(dir, "closed")
	must(t, os.Mkdir(closed, 0))
	t.Cleanup(func() { _ = os.Chmod(closed, 0700) })
	with := func(key string, value any) string {
		return projectBodyWith("a", "A", free, map[string]any{key: value})
	}
	const own = "NightAgent uses"
	config := resolvedFolder(filepath.Dir(s.file))

	cases := []struct {
		name, method, target, body string
		status                     int
		code, field, says          string
		skip                       bool
	}{
		{name: "no name", body: projectBody("a", " ", free), status: 422, code: "invalid_project", field: "name"},
		{name: "a long name", body: projectBody("a", strings.Repeat("n", 121), free), status: 422, code: "invalid_project", field: "name"},
		{name: "a line break in the name", body: projectBody("a", "two\nlines", free), status: 422, code: "invalid_project", field: "name"},
		{name: "a capital in the ID", body: projectBody("Shop2", "A", free), status: 422, code: "invalid_project", field: "id"},
		{name: "a long ID", body: projectBody("a"+strings.Repeat("b", 32), "A", free), status: 422, code: "invalid_project", field: "id"},
		{name: "a name that gives no ID", body: projectBody("", "!!!", free), status: 422, code: "invalid_project", field: "id"},
		{name: "a name that starts with a digit", body: projectBody("", "2 shops", free), status: 422, code: "invalid_project", field: "id"},
		{name: "the ID none", body: projectBody("none", "A", free), status: 422, code: "invalid_project", field: "id"},
		{name: "the ID new, made from the name", body: projectBody("", "New", free), status: 422, code: "invalid_project", field: "id"},
		{name: "the ID of a device", body: projectBody("com1", "A", free), status: 422, code: "invalid_project", field: "id"},
		{name: "the ID of another device", body: projectBody("nul", "A", free), status: 422, code: "invalid_project", field: "id"},
		{name: "another machine", body: with("machine", "nas"), status: 422, code: "invalid_project", field: "machine"},
		{name: "a temporary project", body: with("temporary", map[string]int{"days": 7}), status: 422, code: "invalid_project", field: "temporary", says: "only deletes folders that it made itself"},
		{name: "a managed context", body: with("context", "managed"), status: 422, code: "invalid_project", field: "context"},
		{name: "a context that leaves the project", body: with("context", "../notes"), status: 422, code: "invalid_project", field: "context"},
		{name: "a long description", body: with("description", strings.Repeat("d", 4001)), status: 422, code: "invalid_project", field: "description"},
		{name: "unknown decisions", body: with("decisions", "wild"), status: 422, code: "invalid_project", field: "decisions"},
		{name: "a timeout that is no duration", body: with("defaults", map[string]any{"timeout": "soon"}), status: 422, code: "invalid_project", field: "defaults.timeout"},
		{name: "a timeout below zero", body: with("defaults", map[string]any{"timeout": "-1h"}), status: 422, code: "invalid_project", field: "defaults.timeout"},
		{name: "retries below zero", body: with("defaults", map[string]any{"max_retries": -1}), status: 422, code: "invalid_project", field: "defaults.max_retries"},
		{name: "a relative folder", body: projectBody("a", "A", "free"), status: 422, code: "invalid_project", field: "path"},
		{name: "a long folder", body: projectBody("a", "A", "/"+strings.Repeat("f", outputDirBytes)), status: 422, code: "invalid_project", field: "path"},
		{name: "a folder with dots", body: projectBody("a", "A", shop+"/../free"), status: 422, code: "invalid_project", field: "path"},
		{name: "a folder with a brace", body: projectBody("a", "A", braced), status: 422, code: "invalid_project", field: "path", says: "a brace"},
		{name: "a link to nothing", body: projectBody("a", "A", filepath.Join(dir, "dangling")), status: 422, code: "invalid_project", field: "path", says: "dangling is a link to nothing", skip: !links},
		{name: "the whole disk", body: projectBody("a", "A", "/"), status: 422, code: "invalid_project", field: "path", says: "The whole disk cannot be a project."},
		{name: "the Data folder", body: projectBody("a", "A", folderPath(s, "share")), status: 422, code: "invalid_project", field: "path", says: own},
		{name: "a folder in the inbox", body: projectBody("a", "A", folder(filepath.Join(s.folder("inbox"), "site"))), status: 422, code: "invalid_project", field: "path", says: "This folder is inside " + resolvedFolder(s.folder("inbox")) + ", which NightAgent uses itself."},
		{name: "a link into the inbox", body: projectBody("a", "A", filepath.Join(dir, "in")), status: 422, code: "invalid_project", field: "path", says: own, skip: !links},
		{name: "the configuration folder", body: projectBody("a", "A", filepath.Dir(s.file)), status: 422, code: "invalid_project", field: "path", says: "NightAgent uses this folder itself."},
		{name: "a folder in the configuration folder beside the Data folder", body: projectBody("a", "A", folder(filepath.Join(filepath.Dir(s.file), "templates"))), status: 422, code: "invalid_project", field: "path", says: "This folder is inside " + config + ", which NightAgent uses itself."},
		{name: "a folder around the configuration folder", body: projectBody("a", "A", filepath.Dir(filepath.Dir(s.file))), status: 422, code: "invalid_project", field: "path", says: "This folder contains " + config + ", which NightAgent uses itself."},
		{name: "a folder that holds keys", body: projectBody("a", "A", keys), status: 422, code: "invalid_project", field: "path", says: own},
		{name: "a folder in one that holds keys", body: projectBody("a", "A", folder(filepath.Join(keys, "site"))), status: 422, code: "invalid_project", field: "path", says: own},
		{name: "the folder of the projects", body: projectBody("a", "A", filepath.Dir(projectsPath(s))), status: 422, code: "invalid_project", field: "path", says: own},
		{name: "a missing folder", body: projectBody("a", "A", filepath.Join(dir, "none")), status: 422, code: "invalid_project", field: "path"},
		{name: "a file", body: projectBody("a", "A", filepath.Join(dir, "file.txt")), status: 422, code: "invalid_project", field: "path"},
		{name: "no access", body: projectBody("a", "A", closed), status: 403, code: "denied", skip: os.Geteuid() == 0},
		{name: "the same ID", body: projectBody("shop", "A", free), status: 409, code: "id_exists", field: "id"},
		{name: "the same folder", body: projectBody("a", "A", shop+"/"), status: 409, code: "folder_taken", field: "path"},
		{name: "the same folder through a link", body: projectBody("a", "A", filepath.Join(dir, "alias")), status: 409, code: "folder_taken", field: "path", skip: !links},
		{name: "a refused body that is only tried", body: projectBodyWith("shop", "A", free, map[string]any{"dry_run": true}), status: 409, code: "id_exists", field: "id"},
		{name: "no from", body: `{"name":"A"}`, status: 422, code: "invalid_project", field: "from"},
		{name: "a new empty folder", body: projectBodyFrom("a", "A", projectFrom{Kind: "empty"}), status: 422, code: "invalid_project", field: "from"},
		{name: "a clone", body: projectBodyFrom("a", "A", projectFrom{Kind: "clone", URL: "https://example.com/a.git"}), status: 422, code: "invalid_project", field: "from"},
		{name: "a from of no kind", body: projectBodyFrom("a", "A", projectFrom{Path: free}), status: 422, code: "invalid_project", field: "from"},
		{name: "the body of the first shape", body: `{"name":"A","folder":"/srv"}`, status: 400, code: "invalid_request"},
		{name: "an unknown property", body: `{"name":"A","folder":"/srv","host":"b"}`, status: 400, code: "invalid_request"},
		{name: "a property that a client cannot set", body: with("managed", true), status: 400, code: "invalid_request"},
		{name: "an unknown ID", method: "DELETE", target: "/api/projects/none", body: "{}", status: 404, code: "not_found"},
		{name: "a change", method: "PUT", target: "/api/projects/shop", body: projectBody("shop", "B", free), status: 404, code: "not_found"},
		{name: "a deeper address", method: "DELETE", target: "/api/projects/shop/folder", body: "{}", status: 404, code: "not_found"},
		{name: "one project", method: "GET", target: "/api/projects/shop", status: 404, code: "not_found"},
	}
	before := projectsFile(t, s)
	tag := projectsList(t, e).ETag
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if c.skip {
				t.Skip("this machine cannot make the case")
			}
			method, target := c.method, c.target
			if method == "" {
				method, target = "POST", "/api/projects"
			}
			response := send(e, method, target, c.body, ifMatch(tag))
			var issue scheduleError
			must(t, json.Unmarshal(response.Body.Bytes(), &issue))
			if response.Code != c.status || issue.Code != c.code || issue.Message == "" || !strings.Contains(issue.Message, c.says) {
				t.Fatalf("%d %s, want %d %s", response.Code, response.Body, c.status, c.code)
			}
			if c.field == "" && len(issue.Fields) != 0 || c.field != "" && (len(issue.Fields) != 1 || issue.Fields[c.field] == "") {
				t.Errorf("fields %v, want %q", issue.Fields, c.field)
			}
			if after := projectsFile(t, s); after != before {
				t.Errorf("the file changed to %s", after)
			}
		})
	}
}

func TestProjectsAPITooMany(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	full := projectsDisk{Version: projectsVersion}
	for i := range projectsMax {
		full.Projects = append(full.Projects, newProject(fmt.Sprintf("p%d", i), fmt.Sprintf("P %d", i), fmt.Sprintf("/srv/p%d", i), time.Now().UTC()))
	}
	must(t, writeProjects(s, full))
	before := projectsFile(t, s)
	list := projectsList(t, e)
	if len(list.Items) != projectsMax || list.Items[0].Status.Folder != "missing" {
		t.Fatalf("a full list: %d items, %+v", len(list.Items), list.Items[0])
	}
	response := send(e, "POST", "/api/projects", projectBody("more", "More", projectFolderIn(t, s, "more")), ifMatch(list.ETag))
	if response.Code != 409 || !strings.Contains(response.Body.String(), `"code":"too_many"`) {
		t.Errorf("the 51st project: %d %s", response.Code, response.Body)
	}
	if after := projectsFile(t, s); after != before {
		t.Error("the file changed")
	}
}

// A folder on a share that does not answer is refused in time.
func TestProjectsAPINoAnswer(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	folder := projectFolderIn(t, s, "share")
	tag := projectsList(t, e).ETag
	release, blocked := make(chan struct{}), make(chan struct{})
	defer close(release)
	go func() {
		_ = folderChecks.answer(context.Background(), "project "+folder, func() error { close(blocked); <-release; return nil })
	}()
	<-blocked
	response := send(e, "POST", "/api/projects", projectBody("a", "A", folder), func(r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 50*time.Millisecond)
		t.Cleanup(cancel)
		*r = *r.WithContext(ctx)
		r.Header.Set("If-Match", tag)
	})
	if response.Code != 503 || !strings.Contains(response.Body.String(), `"code":"no_answer"`) {
		t.Errorf("a folder that does not answer: %d %s", response.Code, response.Body)
	}
	if projectsFile(t, s) != "" {
		t.Error("the file was written")
	}
}

// The folder of another project that does not answer does not stop an add. It
// is compared by its stored path, which has its links resolved.
func TestProjectsAPIAddBesideFolderWithoutAnswer(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	shop, docs := projectFolderIn(t, s, "shop"), projectFolderIn(t, s, "docs")
	addTestProject(t, e, "nas", "NAS", shop)
	limit := folderCheckTime
	t.Cleanup(func() { folderCheckTime = limit })
	folderCheckTime = 50 * time.Millisecond
	release, blocked := make(chan struct{}), make(chan struct{})
	defer close(release)
	go func() {
		_ = folderChecks.answer(context.Background(), "check "+shop, func() error { close(blocked); <-release; return nil })
	}()
	<-blocked
	response := send(e, "POST", "/api/projects", projectBody("shop", "Shop", shop), nil)
	if response.Code != 409 || !strings.Contains(response.Body.String(), `"code":"folder_taken"`) {
		t.Errorf("the folder of a project that does not answer: %d %s", response.Code, response.Body)
	}
	if response = send(e, "POST", "/api/projects", projectBody("docs", "Docs", docs), nil); response.Code != 201 {
		t.Fatalf("an add while the folder of another project does not answer: %d %s", response.Code, response.Body)
	}
}

func TestProjectsAPITags(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	one, two := projectFolderIn(t, s, "one"), projectFolderIn(t, s, "two")
	wantCode := func(response *httptest.ResponseRecorder, status int, code string) {
		t.Helper()
		if response.Code != status || !strings.Contains(response.Body.String(), `"code":"`+code+`"`) {
			t.Errorf("%d %s, want %d %s", response.Code, response.Body, status, code)
		}
	}
	wantCode(send(e, "DELETE", "/api/projects/one", "{}", nil), 428, "precondition_required")
	wantCode(send(e, "DELETE", "/api/projects/one", "{}", ifMatch("no quotes")), 400, "invalid_request")
	wantCode(send(e, "DELETE", "/api/projects/one", "{}", ifMatch(`"another"`)), 412, "projects_changed")
	if projectsFile(t, s) != "" {
		t.Fatal("a refused tag wrote the file")
	}
	// An add needs no tag: it is checked and appended under one lock. A tag
	// that is sent all the same is not looked at.
	tag := projectsList(t, e).ETag
	if response := send(e, "POST", "/api/projects", projectBody("one", "One", one), nil); response.Code != 201 || response.Header().Get("ETag") == tag {
		t.Fatalf("an add without a tag: %d %s", response.Code, response.Body)
	}
	if response := send(e, "POST", "/api/projects", projectBody("two", "Two", two), ifMatch(tag)); response.Code != 201 {
		t.Fatalf("an add with the tag of an earlier list: %d %s", response.Code, response.Body)
	}
	wantCode(send(e, "DELETE", "/api/projects/one", "{}", ifMatch(tag)), 412, "projects_changed")
	// A hand edit changes the tag too.
	current := projectsList(t, e).ETag
	write(t, projectsPath(s), projectsFile(t, s)+"\n")
	wantCode(send(e, "DELETE", "/api/projects/one", "{}", ifMatch(current)), 412, "projects_changed")
	if got := projectsList(t, e); len(got.Items) != 2 || got.ETag == current {
		t.Errorf("after the refusals: %+v", got)
	}
}

func TestProjectsAPIMissingFolderShowsState(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	gone, stays := projectFolderIn(t, s, "gone"), projectFolderIn(t, s, "stays")
	addTestProject(t, e, "gone", "Gone", gone)
	addTestProject(t, e, "stays", "Stays", stays)
	must(t, os.Remove(gone))
	got := projectsList(t, e)
	if len(got.Items) != 2 || got.Items[0].Status.Folder != "missing" || got.Items[1].Status.Folder != "ok" {
		t.Fatalf("states: %+v", got.Items)
	}
	write(t, gone, "a file now")
	if got = projectsList(t, e); got.Items[0].Status.Folder != "unreadable" {
		t.Errorf("a file in place of the folder: %+v", got.Items[0])
	}
	// The state of the project is not the state of its folder.
	if got.Items[0].State != "active" || got.Items[1].State != "active" {
		t.Errorf("the state of a project with a folder that is gone: %+v", got.Items)
	}
	if _, err := os.Stat(stays); err != nil {
		t.Error(err)
	}
}

// A file that this release cannot read stops the projects, and nothing else.
func TestProjectsAPIUnreadableFile(t *testing.T) {
	s := quietSettings(t, nil)
	const later = `{"version":2,"projects":[{"id":"a","temporary":true}]}`
	must(t, os.MkdirAll(filepath.Dir(projectsPath(s)), 0700))
	write(t, projectsPath(s), later)
	e := idleEngine(t, s) // the file is there before the start, and does not stop it
	got := captureEvents(t)
	for _, request := range [][3]string{
		{"GET", "/api/projects", ""},
		{"POST", "/api/projects", projectBody("a", "A", projectFolderIn(t, s, "a"))},
		{"DELETE", "/api/projects/a", "{}"},
	} {
		response := send(e, request[0], request[1], request[2], ifMatch(`"`+digest([]byte(later))+`"`))
		var issue scheduleError
		must(t, json.Unmarshal(response.Body.Bytes(), &issue))
		if response.Code != 500 || issue.Code != "projects_unreadable" || !strings.Contains(issue.Message, projectsPath(s)) {
			t.Errorf("%s %s: %d %s", request[0], request[1], response.Code, response.Body)
		}
	}
	if failed := got.named("request.failed"); len(failed) != 3 {
		t.Errorf("%d records of request.failed, want 3", len(failed))
	} else {
		wantRequestFailed(t, failed[:1], "GET", "/api/projects", 500)
	}
	if after := projectsFile(t, s); after != later {
		t.Errorf("the file changed to %s", after)
	}
	for _, target := range []string{"/api/status", "/api/queue", "/api/folders"} {
		if response := send(e, "GET", target, "", nil); response.Code != 200 {
			t.Errorf("GET %s with an unreadable projects file: %d %s", target, response.Code, response.Body)
		}
	}
}

// Projects change neither the settings file nor what NightAgent takes for a run.
func TestProjectsLeaveSettingsAndRunsAlone(t *testing.T) {
	s := quietSettings(t, nil)
	settingsFile := func() []byte {
		b, err := os.ReadFile(s.file)
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		return b
	}
	before := settingsFile()
	e, err := newEngine(s)
	must(t, err)
	queueBefore, err := os.ReadFile(queuePath(s))
	must(t, err)
	addTestProject(t, e, "shop", "Shop site", projectFolderIn(t, s, "shop"))
	addTestProject(t, e, "docs", "Docs", projectFolderIn(t, s, "docs"))
	send(e, "DELETE", "/api/projects/docs", "{}", ifMatch(projectsList(t, e).ETag))
	e.close()
	if !bytes.Equal(settingsFile(), before) {
		t.Error("the settings file changed")
	}
	if queueAfter, err := os.ReadFile(queuePath(s)); err != nil || !bytes.Equal(queueAfter, queueBefore) {
		t.Errorf("queue.json changed: %v", err)
	}
	if info, err := os.Stat(filepath.Dir(projectsPath(s))); err != nil || !info.IsDir() {
		t.Fatalf("the folder of the projects: %v", err)
	}
	again := idleEngine(t, s)
	locked(again, ".projects", func(r *run) {
		if r != nil || len(again.runs) != 0 {
			t.Errorf("the folder of the projects was taken for a run: %d runs", len(again.runs))
		}
	})
	if response := send(again, "GET", "/api/status", "", nil); response.Code != 200 || strings.Contains(response.Body.String(), ".projects") {
		t.Errorf("the status after a restart: %d %s", response.Code, response.Body)
	}
	if got := projectsList(t, again); len(got.Items) != 1 || got.Items[0].ID != "shop" {
		t.Errorf("the projects after a restart: %+v", got.Items)
	}
}

// Adds at the same time lose nothing: each is checked and appended under
// projectSaves, so none needs the tag of the list.
func TestProjectsConcurrentAdds(t *testing.T) {
	const writers = 8
	for _, c := range []struct {
		name      string
		id        func(int) string
		oneFolder bool
		added     int
		code      string
	}{
		{"different IDs", func(i int) string { return fmt.Sprintf("p%d", i) }, false, writers, "id_exists"},
		{"one ID", func(int) string { return "same" }, false, 1, "id_exists"},
		{"one folder", func(i int) string { return fmt.Sprintf("p%d", i) }, true, 1, "folder_taken"},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := quietSettings(t, nil)
			e := idleEngine(t, s)
			folders := make([]string, writers)
			for i := range folders {
				folders[i] = projectFolderIn(t, s, fmt.Sprintf("p%d", i))
				if c.oneFolder {
					folders[i] = folders[0]
				}
			}
			answers := make([]*httptest.ResponseRecorder, writers)
			var wait sync.WaitGroup
			for i := range writers {
				wait.Add(1)
				go func() {
					defer wait.Done()
					answers[i] = send(e, "POST", "/api/projects", projectBody(c.id(i), fmt.Sprintf("P %d", i), folders[i]), nil)
				}()
			}
			wait.Wait()
			added, refused := 0, 0
			for _, answer := range answers {
				switch {
				case answer.Code == 201:
					added++
				case answer.Code == 409 && strings.Contains(answer.Body.String(), `"code":"`+c.code+`"`):
					refused++
				default:
					t.Errorf("an answer: %d %s", answer.Code, answer.Body)
				}
			}
			if added != c.added || refused != writers-c.added {
				t.Errorf("%d added and %d refused, want %d and %d", added, refused, c.added, writers-c.added)
			}
			if got := projectsList(t, e); len(got.Items) != c.added {
				t.Errorf("%d projects, want %d", len(got.Items), c.added)
			}
		})
	}
}

// Every state of a folder has one of the four words of status.folder.
func TestProjectsFolderStatusWords(t *testing.T) {
	for state, want := range map[string]string{
		folderReady: "ok", folderReadOnly: "ok", folderMissing: "missing", folderNotFolder: "unreadable",
		folderDenied: "unreadable", folderNoAnswer: "unchecked", "": "unchecked",
	} {
		if got := projectFolderStatus(state); got != want {
			t.Errorf("the folder state %q is %q, want %q", state, got, want)
		}
	}
}

// The file of the first shape is rewritten in the shape of the spec by the
// first change, with nothing lost, and only once.
func TestProjectsAPIRewritesM6FileOnce(t *testing.T) {
	for _, first := range []string{"POST", "DELETE"} {
		t.Run(first, func(t *testing.T) {
			s := quietSettings(t, nil)
			e := idleEngine(t, s)
			shop, docs := projectFolderIn(t, s, "shop"), projectFolderIn(t, s, "docs")
			old := `{"version":1,"projects":[` +
				`{"id":"shop","name":"Shop site","folder":` + quotedJSON(t, shop) + `,"created":"2026-05-04T03:02:01Z"},` +
				`{"id":"docs","name":"Docs","folder":` + quotedJSON(t, docs) + `,"created":"2026-05-05T03:02:01Z"}]}`
			must(t, os.MkdirAll(filepath.Dir(projectsPath(s)), 0700))
			write(t, projectsPath(s), old)
			listed := projectsList(t, e)
			if len(listed.Items) != 2 || listed.Items[0].Path != shop || listed.Items[0].Status.Folder != "ok" || projectsFile(t, s) != old {
				t.Fatalf("the list of the first shape: %+v", listed.Items)
			}
			paths := 3
			want := []project{
				newProject("shop", "Shop site", shop, time.Date(2026, 5, 4, 3, 2, 1, 0, time.UTC)),
				newProject("docs", "Docs", docs, time.Date(2026, 5, 5, 3, 2, 1, 0, time.UTC)),
			}
			if first == "POST" {
				addTestProject(t, e, "more", "More", projectFolderIn(t, s, "more"))
			} else {
				if response := send(e, "DELETE", "/api/projects/docs", "{}", ifMatch(listed.ETag)); response.Code != 200 {
					t.Fatalf("remove: %d %s", response.Code, response.Body)
				}
				want, paths = want[:1], 1
			}
			file := projectsFile(t, s)
			if strings.Contains(file, `"folder":`) || strings.Count(file, `"path":`) != paths || !strings.Contains(file, `"version": 1`) {
				t.Fatalf("the file after the first change:\n%s", file)
			}
			got, _, err := readProjects(s)
			must(t, err)
			if !reflect.DeepEqual(got.Projects[:len(want)], want) {
				t.Errorf("the old projects are %+v, want %+v", got.Projects[:len(want)], want)
			}
			if first == "POST" && (len(got.Projects) != 3 || got.Projects[2].ID != "more" || got.Projects[2].State != "active") {
				t.Errorf("the new project: %+v", got.Projects)
			}
			// A second change has nothing left to convert: the old entries keep their bytes.
			entry := file[strings.Index(file, `"id": "shop"`):strings.Index(file, `"edited": "2026-05-04T03:02:01Z"`)]
			addTestProject(t, e, "last", "Last", projectFolderIn(t, s, "last"))
			if again := projectsFile(t, s); !strings.Contains(again, entry) || strings.Contains(again, `"folder":`) {
				t.Errorf("the second change wrote the first project again in another way:\n%s", again)
			}
		})
	}
}

// quotedJSON is a string as JSON writes it.
func quotedJSON(t *testing.T, text string) string {
	t.Helper()
	b, err := json.Marshal(text)
	must(t, err)
	return string(b)
}
