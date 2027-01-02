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
	ETag  string        `json:"-"` // the header of the answer
	Items []projectItem `json:"items"`
	// The keys of the list beside the items. Nothing fills the other three yet.
	Machines    json.RawMessage `json:"machines"`
	ManagedRoot *string         `json:"managed_root"`
	Disk        json.RawMessage `json:"disk"`
	Issue       json.RawMessage `json:"issue"`
}

// ifMatch sends the tag that a request read the project with.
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
	if answer.ETag = response.Header().Get("ETag"); answer.ETag == "" {
		t.Fatalf("the list has no ETag: %s", response.Body)
	}
	return answer
}

// projectTagOf is the tag of one project, read as a client reads it.
func projectTagOf(t *testing.T, e *engine, id string) string {
	t.Helper()
	response := send(e, "GET", "/api/projects/"+id, "", nil)
	if response.Code != 200 || response.Header().Get("ETag") == "" {
		t.Fatalf("GET /api/projects/%s: %d %s", id, response.Code, response.Body)
	}
	return response.Header().Get("ETag")
}

var startsForRemoval sync.Mutex

// deleteProject removes a project with the tag that it has now.
// sendRemoval sends DELETE to a service, which knows its schedules: without them a
// project counts as in use.
func sendRemoval(t *testing.T, e *engine, path, body string, header func(*http.Request)) *httptest.ResponseRecorder {
	t.Helper()
	func() {
		// Removals at the same time must not start them twice.
		startsForRemoval.Lock()
		defer startsForRemoval.Unlock()
		e.mu.Lock()
		started := e.recurring != nil
		e.mu.Unlock()
		if !started {
			must(t, e.startRecurring())
		}
	}()
	return send(e, "DELETE", path, body, header)
}

func deleteProject(t *testing.T, e *engine, id, body string) *httptest.ResponseRecorder {
	t.Helper()
	return sendRemoval(t, e, "/api/projects/"+id, body, ifMatch(projectTagOf(t, e, id)))
}

// restarted closes the engine and starts another one on the same settings.
func restarted(t *testing.T, e *engine, s *settings) *engine {
	t.Helper()
	e.close()
	return idleEngine(t, s)
}

// projectsFileOf writes projects.json before an engine is started.
func projectsFileOf(t *testing.T, s *settings, content string) {
	t.Helper()
	must(t, os.MkdirAll(filepath.Dir(projectsPath(s)), 0700))
	write(t, projectsPath(s), content)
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
	response := send(e, "POST", "/api/projects", projectBody(id, name, folder), nil)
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
	if answer.ETag != projectsTag(projectsDisk{Version: projectsVersion, Projects: []project{}}) {
		t.Errorf("the tag of the empty list: %+v", answer)
	}
	var keys map[string]json.RawMessage
	must(t, json.Unmarshal(response.Body.Bytes(), &keys))
	if len(keys) != 5 || keys["items"] == nil || keys["machines"] == nil || keys["managed_root"] == nil || keys["disk"] == nil || keys["issue"] == nil {
		t.Errorf("the list has the keys %v, want items, machines, managed_root, disk and issue", keys)
	}
	if string(answer.Machines) != "[]" || answer.ManagedRoot == nil || *answer.ManagedRoot != folderPath(s, "projects") || string(answer.Disk) != "null" || string(answer.Issue) != "null" {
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
	response := send(e, "POST", "/api/projects", projectBody("", " Shop site ", folder+"/"), nil)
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
	listed.Items[0].Status.InUse = nil // an add does not say it
	if len(listed.Items) != 1 || !reflect.DeepEqual(listed.Items[0], added) || listed.ETag == first.ETag || response.Header().Get("ETag") != projectTag(added.project) || projectTagOf(t, e, "shop-site") != projectTag(added.project) {
		t.Fatalf("listed %+v, added %+v with %s", listed, added, response.Header().Get("ETag"))
	}
	addTestProject(t, e, "docs", "Docs", projectFolderIn(t, s, "docs"))
	response = deleteProject(t, e, "shop-site", "{}")
	var rest projectsAnswer
	must(t, json.Unmarshal(response.Body.Bytes(), &rest))
	if response.Code != 200 || len(rest.Items) != 1 || rest.Items[0].ID != "docs" {
		t.Fatalf("remove: %d %s", response.Code, response.Body)
	}
	if got := projectsList(t, e); len(got.Items) != 1 || got.ETag != response.Header().Get("ETag") {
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
	keys := folder(filepath.Join(dir, "keys"))
	t.Setenv("CREDENTIALS_DIRECTORY", keys)
	write(t, filepath.Join(dir, "file.txt"), "a file")
	addTestProject(t, e, "shop", "Shop site", shop)
	links := os.Symlink(filepath.Join(dir, "nothing"), filepath.Join(dir, "dangling")) == nil &&
		os.Symlink(shop, filepath.Join(dir, "alias")) == nil &&
		os.Symlink(s.folder("inbox"), filepath.Join(dir, "in")) == nil
	closed := filepath.Join(dir, "closed")
	inner := filepath.Join(closed, "inner")
	must(t, os.MkdirAll(inner, 0700))
	must(t, os.Chmod(closed, 0))
	closedLinks := os.Symlink(closed, filepath.Join(dir, "to-closed")) == nil &&
		os.Symlink(inner, filepath.Join(dir, "to-inner")) == nil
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
		{name: "a path that is too long for the system", body: projectBody("a", "A", "/"+strings.Repeat("f", 5000)), status: 422, code: "invalid_project", field: "path", says: "too long"},
		{name: "a name that is too long for the system", body: projectBody("a", "A", "/"+strings.Repeat("f", 300)), status: 422, code: "invalid_project", field: "path", says: "too long"},
		{name: "a control character in the path", body: projectBody("a", "A", free+"\u0007"), status: 422, code: "invalid_project", field: "path", says: "control character"},
		{name: "a line separator in the path", body: projectBody("a", "A", free+"\u2028x"), status: 422, code: "invalid_project", field: "path", says: "control character"},
		{name: "a folder with dots", body: projectBody("a", "A", shop+"/../free"), status: 422, code: "invalid_project", field: "path"},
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
		{name: "no access", body: projectBody("a", "A", closed), status: 403, code: "denied", field: "path", says: "may not open this folder", skip: os.Geteuid() == 0},
		{name: "a folder below a closed folder", body: projectBody("a", "A", inner), status: 403, code: "denied", field: "path", says: "may not open this folder", skip: os.Geteuid() == 0},
		{name: "a link to a closed folder", body: projectBody("a", "A", filepath.Join(dir, "to-closed")), status: 403, code: "denied", field: "path", says: "may not open this folder", skip: os.Geteuid() == 0 || !closedLinks},
		{name: "a link to a folder below a closed folder", body: projectBody("a", "A", filepath.Join(dir, "to-inner")), status: 403, code: "denied", field: "path", says: "may not open this folder", skip: os.Geteuid() == 0 || !closedLinks},
		{name: "a closed folder that is only tried", body: projectBodyWith("a", "A", closed, map[string]any{"dry_run": true}), status: 403, code: "denied", field: "path", says: "may not open this folder", skip: os.Geteuid() == 0},
		{name: "the same ID", body: projectBody("shop", "A", free), status: 409, code: "id_exists", field: "id"},
		{name: "the same folder", body: projectBody("a", "A", shop+"/"), status: 409, code: "folder_taken", field: "path"},
		{name: "the same folder through a link", body: projectBody("a", "A", filepath.Join(dir, "alias")), status: 409, code: "folder_taken", field: "path", skip: !links},
		{name: "a refused body that is only tried", body: projectBodyWith("shop", "A", free, map[string]any{"dry_run": true}), status: 409, code: "id_exists", field: "id"},
		{name: "no from", body: `{"name":"A"}`, status: 422, code: "invalid_project", field: "from"},
		{name: "a new empty folder with a path", body: projectBodyFrom("a", "A", projectFrom{Kind: "empty", Path: free}), status: 422, code: "invalid_project", field: "from"},
		{name: "a clone", body: projectBodyFrom("a", "A", projectFrom{Kind: "clone", URL: "https://example.com/a.git"}), status: 422, code: "invalid_project", field: "from"},
		{name: "a from of no kind", body: projectBodyFrom("a", "A", projectFrom{Path: free}), status: 422, code: "invalid_project", field: "from"},
		{name: "the body of the first shape", body: `{"name":"A","folder":"/srv"}`, status: 400, code: "invalid_request"},
		{name: "an unknown property", body: `{"name":"A","folder":"/srv","host":"b"}`, status: 400, code: "invalid_request"},
		{name: "a property that a client cannot set", body: with("managed", true), status: 400, code: "invalid_request"},
		{name: "an unknown ID", method: "DELETE", target: "/api/projects/none", body: "{}", status: 404, code: "not_found"},
		{name: "a change with the body of an add", method: "PUT", target: "/api/projects/shop", body: projectBody("shop", "B", free), status: 400, code: "invalid_request"},
		{name: "a change of an action", method: "PUT", target: "/api/projects/shop/keep", body: "{}", status: 404, code: "not_found"},
		{name: "a deeper address", method: "DELETE", target: "/api/projects/shop/folder", body: "{}", status: 404, code: "not_found"},
		{name: "an unknown project", method: "GET", target: "/api/projects/nothing", status: 404, code: "not_found"},
		{name: "a bad ID to read", method: "GET", target: "/api/projects/Shop", status: 400, code: "invalid_request", says: "Invalid project ID."},
		{name: "a bad ID to remove", method: "DELETE", target: "/api/projects/a_b", body: "{}", status: 400, code: "invalid_request", says: "Invalid project ID."},
	}
	before := projectsFile(t, s)
	tag := projectTagOf(t, e, "shop")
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

// More than 64 projects are all looked at, and the 51st and the 71st can be
// added: there is no limit, and the folders are looked at 32 at a time.
func TestProjectsAPIManyProjects(t *testing.T) {
	s := quietSettings(t, nil)
	full := projectsDisk{Version: projectsVersion}
	for i := range 70 {
		full.Projects = append(full.Projects, newProject(fmt.Sprintf("p%d", i), fmt.Sprintf("P %d", i), fmt.Sprintf("/srv/p%d", i), time.Now().UTC()))
	}
	full.Projects[5].Path = projectFolderIn(t, s, "there")
	must(t, writeProjects(s, full))
	e := idleEngine(t, s)
	list := projectsList(t, e)
	if len(list.Items) != 70 {
		t.Fatalf("%d items, want 70", len(list.Items))
	}
	for i, item := range list.Items {
		if want := map[bool]string{true: "ok", false: "missing"}[i == 5]; item.Status.Folder != want {
			t.Fatalf("project %d has the folder %q, want %q", i, item.Status.Folder, want)
		}
	}
	for _, id := range []string{"more", "last"} {
		if response := send(e, "POST", "/api/projects", projectBody(id, id, projectFolderIn(t, s, id)), nil); response.Code != 201 {
			t.Fatalf("the project %s beyond the 70: %d %s", id, response.Code, response.Body)
		}
	}
	if got := projectsList(t, e); len(got.Items) != 72 {
		t.Errorf("%d projects, want 72", len(got.Items))
	}
}

// One folder that does not answer leaves every other folder with its own word.
func TestProjectsAPIOneDeadFolderAmongMany(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	dead := projectFolderIn(t, s, "dead")
	addTestProject(t, e, "dead", "Dead", dead)
	for i := range 40 {
		addTestProject(t, e, fmt.Sprintf("ok%d", i), "Ok", projectFolderIn(t, s, fmt.Sprintf("ok%d", i)))
	}
	gone := projectFolderIn(t, s, "gone")
	addTestProject(t, e, "gone", "Gone", gone)
	must(t, os.Remove(gone))
	limit := folderCheckTime
	t.Cleanup(func() { folderCheckTime = limit })
	folderCheckTime = 50 * time.Millisecond
	release, blocked := make(chan struct{}), make(chan struct{})
	defer close(release)
	go func() {
		_ = projectChecks.answer(context.Background(), dead, func() error { close(blocked); <-release; return nil })
	}()
	<-blocked
	for _, item := range projectsList(t, e).Items {
		want := "ok"
		switch item.ID {
		case "dead":
			want = "unchecked"
		case "gone":
			want = "missing"
		}
		if item.Status.Folder != want {
			t.Errorf("%s has the folder %q, want %q", item.ID, item.Status.Folder, want)
		}
	}
}

// More folders that do not answer than folderChecks has keys leave the other
// projects, an add and the folders of Settings as they are.
func TestProjectsAPIManyDeadFolders(t *testing.T) {
	const dead = 70
	s := quietSettings(t, nil)
	full, now := projectsDisk{Version: projectsVersion}, time.Now().UTC()
	release := make(chan struct{})
	defer close(release)
	root := resolvedFolder(t.TempDir())
	for i := range dead {
		path, blocked := filepath.Join(root, fmt.Sprintf("dead%d", i)), make(chan struct{})
		full.Projects = append(full.Projects, newProject(fmt.Sprintf("dead%d", i), "Dead", path, now))
		go func() {
			_ = projectChecks.answer(context.Background(), path, func() error { close(blocked); <-release; return nil })
		}()
		<-blocked
	}
	full.Projects = append(full.Projects, newProject("live", "Live", projectFolderIn(t, s, "live"), now))
	must(t, writeProjects(s, full))
	e := idleEngine(t, s)
	limit := folderCheckTime
	t.Cleanup(func() { folderCheckTime = limit })
	// An add that is the first to meet the dead folders ends in time: one look
	// after the other at 32 each would take longer than browseTime.
	folderCheckTime = browseTime / 2
	addTestProject(t, e, "first", "First", projectFolderIn(t, s, "first"))
	folderCheckTime = 50 * time.Millisecond
	for range 2 { // the second list meets the looks that the first left behind
		items := projectsList(t, e).Items
		if len(items) != dead+2 || items[0].Status.Folder != "unchecked" || items[dead].Status.Folder != "ok" {
			t.Fatalf("%d items, the first %+v, the last %+v", len(items), items[0].Status, items[len(items)-1].Status)
		}
	}
	folderCheckTime = limit
	addTestProject(t, e, "more", "More", projectFolderIn(t, s, "more"))
	share := folderPath(s, "share")
	if facts := lookAtFolders(t.Context(), []string{share})[share]; facts.state == folderNoAnswer {
		t.Error("the folders of projects used up the looks of Settings")
	}
}

// A folder on a share that does not answer is refused in time.
func TestProjectsAPINoAnswer(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	folder := projectFolderIn(t, s, "share")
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
		_ = projectChecks.answer(context.Background(), shop, func() error { close(blocked); <-release; return nil })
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
	deleteProject(t, e, "docs", "{}")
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

// Every state of a folder has one of the five words of status.folder.
func TestProjectsFolderStatusWords(t *testing.T) {
	for state, want := range map[string]string{
		folderReady: "ok", folderReadOnly: "ok", folderMissing: "missing", folderNotFolder: "unreadable",
		folderDenied: "unreadable", folderReplaced: "replaced", folderNoAnswer: "unchecked", "": "unchecked",
	} {
		if got := projectFolderStatus(state); got != want {
			t.Errorf("the folder state %q is %q, want %q", state, got, want)
		}
	}
}

// The file of the first shape is read as it is, and rewritten in the shape of
// the spec by the first change, with nothing lost, and only once. A removed
// project stays in it as removed.
func TestProjectsAPIRewritesM6FileOnce(t *testing.T) {
	for _, first := range []string{"POST", "DELETE"} {
		t.Run(first, func(t *testing.T) {
			s := quietSettings(t, nil)
			shop, docs := projectFolderIn(t, s, "shop"), projectFolderIn(t, s, "docs")
			old := `{"version":1,"projects":[` +
				`{"id":"shop","name":"Shop site","folder":` + quotedJSON(t, shop) + `,"created":"2026-05-04T03:02:01Z"},` +
				`{"id":"docs","name":"Docs","folder":` + quotedJSON(t, docs) + `,"created":"2026-05-05T03:02:01Z"}]}`
			projectsFileOf(t, s, old)
			e := idleEngine(t, s)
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
				if response := deleteProject(t, e, "docs", "{}"); response.Code != 200 {
					t.Fatalf("remove: %d %s", response.Code, response.Body)
				}
				want[1].State, paths = projectStateRemoved, 2
			}
			file := projectsFile(t, s)
			if strings.Contains(file, `"folder":`) || strings.Count(file, `"path":`) != paths || !strings.Contains(file, `"version": 1`) {
				t.Fatalf("the file after the first change:\n%s", file)
			}
			got, err := readProjects(s)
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

// Every change through the API keeps the id of the projects folder, which
// NightAgent needs to know the folder again.
func TestProjectsAPIKeepsRootID(t *testing.T) {
	s := quietSettings(t, nil)
	projectsFileOf(t, s, `{"version":1,"managed_root_id":"`+testRootID+`","projects":[]}`)
	e := idleEngine(t, s)
	kept := func(after string) {
		t.Helper()
		if disk, err := readProjects(s); err != nil || disk.RootID != testRootID || len(disk.Projects) != 1 {
			t.Errorf("after %s the list is %+v, %v", after, disk, err)
		}
	}
	folder := projectFolderIn(t, s, "shop")
	addTestProject(t, e, "shop", "Shop", folder)
	kept("an add")
	b, err := json.Marshal(map[string]any{"name": "Web shop", "path": folder})
	must(t, err)
	if response := send(e, "PUT", "/api/projects/shop", string(b), ifMatch(projectTagOf(t, e, "shop"))); response.Code != 200 {
		t.Fatalf("change: %d %s", response.Code, response.Body)
	}
	kept("a change")
	if response := deleteProject(t, e, "shop", "{}"); response.Code != 200 {
		t.Fatalf("remove: %d %s", response.Code, response.Body)
	}
	kept("a remove")
	if disk, err := restarted(t, e, s).projectsNow(); err != nil || disk.RootID != testRootID {
		t.Errorf("after a restart the list is %+v, %v", disk, err)
	}
}

// What is in the projects folder is NightAgent's own, also while the folder has
// no mark yet, so a folder there cannot be added as an existing one.
func TestProjectsAPIRefusesProjectsFolder(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	folder := filepath.Join(s.folder("projects"), "shop")
	must(t, os.MkdirAll(folder, 0750))
	response := send(e, "POST", "/api/projects", projectBody("shop", "Shop", folder), nil)
	if response.Code != 422 || !strings.Contains(response.Body.String(), "which NightAgent uses itself") {
		t.Errorf("a folder in the projects folder: %d %s", response.Code, response.Body)
	}
}
