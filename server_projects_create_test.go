package main

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// projectAnswer is the answer of an add: the item and its warnings.
type projectAnswer struct {
	projectItem
	Warnings []string `json:"warnings"`
}

// addedProject reads the answer of an add, or fails the test.
func addedProject(t *testing.T, response *httptest.ResponseRecorder, status int) projectAnswer {
	t.Helper()
	if response.Code != status || !strings.Contains(response.Body.String(), `"warnings":[`) {
		t.Fatalf("an add: %d %s, want %d with warnings", response.Code, response.Body, status)
	}
	var answer projectAnswer
	must(t, json.Unmarshal(response.Body.Bytes(), &answer))
	return answer
}

func TestProjectsAPICreate(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	shop := projectFolderIn(t, s, "shop")
	write(t, filepath.Join(shop, "keep.txt"), "kept")
	sent := filepath.Join(filepath.Dir(shop), "alias")
	if err := os.Symlink(shop, sent); err != nil {
		sent = shop // this machine cannot make a link
	}
	retries := 2
	more := map[string]any{
		"machine": "", "description": "The shop's front end.", "context": "docs/agents", "decisions": "strict",
		"defaults":      map[string]any{"model": "opus", "timeout": "1h", "max_retries": retries, "extra_args": []string{"--verbose"}},
		"one_at_a_time": false,
	}
	want := newProject("web-shop", "Web shop", shop, time.Time{})
	want.Description, want.Context, want.Decisions, want.OneAtATime = "The shop's front end.", "docs/agents", "strict", false
	want.Defaults = projectDefaults{Model: "opus", Timeout: "1h", MaxRetries: &retries, ExtraArgs: []string{"--verbose"}}
	same := func(got project) bool {
		want.Created, want.Edited = got.Created, got.Edited
		return reflect.DeepEqual(got, want) && !got.Created.IsZero() && got.Created.Equal(got.Edited)
	}

	// A try answers what an add would, and writes nothing.
	more["dry_run"] = true
	tried := addedProject(t, send(e, "POST", "/api/projects", projectBodyWith("", " Web shop ", sent, more), nil), 200)
	if !same(tried.project) || tried.Status.Folder != "ok" || len(tried.Warnings) != 0 {
		t.Errorf("tried %+v", tried)
	}
	if projectsFile(t, s) != "" || len(projectsList(t, e).Items) != 0 {
		t.Fatal("a try wrote the project")
	}

	delete(more, "dry_run")
	response := send(e, "POST", "/api/projects", projectBodyWith("", " Web shop ", sent, more), nil)
	added := addedProject(t, response, 201)
	if !same(added.project) || added.Status.Folder != "ok" || len(added.Warnings) != 0 {
		t.Errorf("added %+v", added)
	}
	listed := projectsList(t, e)
	listed.Items[0].Status.InUse = nil // an add does not say it
	if len(listed.Items) != 1 || !reflect.DeepEqual(listed.Items[0], added.projectItem) || response.Header().Get("ETag") != projectTag(added.project) {
		t.Fatalf("listed %+v, added %+v", listed.Items, added)
	}

	// Names may repeat, a hidden folder can be a project, and a body with
	// only a name and a folder gets the defaults.
	hidden := filepath.Join(filepath.Dir(shop), ".hidden")
	must(t, os.Mkdir(hidden, 0700))
	plain := addedProject(t, send(e, "POST", "/api/projects", projectBody("second", "WEB SHOP", hidden), nil), 201)
	if !reflect.DeepEqual(plain.project, newProject("second", "WEB SHOP", hidden, plain.Created)) {
		t.Errorf("a project with the defaults: %+v", plain.project)
	}
	long := projectBodyWith("long", strings.Repeat("n", 120), projectFolderIn(t, s, "long"), map[string]any{"description": strings.Repeat("d", 4000)})
	addedProject(t, send(e, "POST", "/api/projects", long, nil), 201)
	if b, err := os.ReadFile(filepath.Join(shop, "keep.txt")); err != nil || string(b) != "kept" {
		t.Errorf("the folder of a new project: %q, %v", b, err)
	}
}

// A folder inside the folder of another project, or around it, is allowed
// and answered with a warning.
func TestProjectsAPINestedFolderWarns(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	shop := projectFolderIn(t, s, "shop")
	inner, outer := filepath.Join(shop, "site"), filepath.Dir(shop)
	must(t, os.Mkdir(inner, 0700))
	addTestProject(t, e, "shop", "Shop site", shop)

	tried := addedProject(t, send(e, "POST", "/api/projects", projectBodyWith("in", "In", inner, map[string]any{"dry_run": true}), nil), 200)
	if len(tried.Warnings) != 1 || !strings.Contains(tried.Warnings[0], "inside the folder of the project Shop site") {
		t.Errorf("the warnings of a try inside: %q", tried.Warnings)
	}
	added := addedProject(t, send(e, "POST", "/api/projects", projectBody("in", "In", inner), nil), 201)
	if len(added.Warnings) != 1 || added.Warnings[0] != tried.Warnings[0] {
		t.Errorf("the warnings of an add inside: %q", added.Warnings)
	}
	around := addedProject(t, send(e, "POST", "/api/projects", projectBody("out", "Out", outer), nil), 201)
	if len(around.Warnings) != 2 || !strings.Contains(around.Warnings[0], "The folder of the project Shop site is inside") || !strings.Contains(around.Warnings[1], "project In ") {
		t.Errorf("the warnings of an add around: %q", around.Warnings)
	}
	apart := addedProject(t, send(e, "POST", "/api/projects", projectBody("apart", "Apart", projectFolderIn(t, s, "apart")), nil), 201)
	if len(apart.Warnings) != 0 {
		t.Errorf("the warnings of a folder apart: %q", apart.Warnings)
	}
	if got := projectsList(t, e); len(got.Items) != 4 {
		t.Errorf("%d projects, want 4", len(got.Items))
	}
}

// refusedFolder posts a folder and wants it refused with these words.
func refusedFolder(t *testing.T, e *engine, folder, says string) {
	t.Helper()
	response := send(e, "POST", "/api/projects", projectBody("no", "No", folder), nil)
	if response.Code != 422 || !strings.Contains(response.Body.String(), says) {
		t.Errorf("%s: %d %s, want 422 with %q", folder, response.Code, response.Body, says)
	}
}

// A folder in the Data folder that is in none of NightAgent's own folders can
// be a project. The Data folder itself cannot, because the others are in it.
func TestProjectsAPIFolderInDataFolder(t *testing.T) {
	data := resolvedFolder(t.TempDir())
	s := quietSettings(t, func(c config) { c["folders"]["share"] = data })
	e := idleEngine(t, s)
	code := filepath.Join(data, "code", "shop")
	must(t, os.MkdirAll(code, 0700))
	added := addedProject(t, send(e, "POST", "/api/projects", projectBody("shop", "Shop", code), nil), 201)
	if added.Path != code || len(added.Warnings) != 0 {
		t.Errorf("a project in the Data folder: %+v", added)
	}
	inbox := resolvedFolder(s.folder("inbox"))
	refusedFolder(t, e, data, "This folder contains "+filepath.Dir(projectsPath(s))+", which NightAgent uses itself.")
	site := filepath.Join(inbox, "site")
	must(t, os.Mkdir(site, 0700))
	refusedFolder(t, e, site, "This folder is inside "+inbox+", which NightAgent uses itself.")
	if got := projectsList(t, e); len(got.Items) != 1 {
		t.Errorf("%d projects, want 1", len(got.Items))
	}
}

// The folders of settings that wait for a restart are NightAgent's own too.
func TestProjectsAPIFolderOfPendingSettings(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	inbox := filepath.Join(resolvedFolder(t.TempDir()), "inbox")
	pending := quietSettings(t, func(c config) { c["folders"]["inbox"] = inbox })
	site := filepath.Join(inbox, "site")
	must(t, os.Mkdir(site, 0700))
	e.mu.Lock()
	e.pending = pending
	e.mu.Unlock()
	refusedFolder(t, e, inbox, "NightAgent uses this folder itself.")
	refusedFolder(t, e, site, "This folder is inside "+inbox+", which NightAgent uses itself.")
	e.mu.Lock()
	e.pending = s
	e.mu.Unlock()
	addedProject(t, send(e, "POST", "/api/projects", projectBody("site", "Site", site), nil), 201)
}

// A path that was stored as a link is compared where it leads: the folder it
// leads to cannot be the folder of a second project.
func TestProjectsAPIStoredLinkTakesFolder(t *testing.T) {
	s := quietSettings(t, nil)
	shop := projectFolderIn(t, s, "shop")
	link := filepath.Join(filepath.Dir(shop), "link")
	if err := os.Symlink(shop, link); err != nil {
		t.Skip("this machine cannot make a link")
	}
	old := `{"version":1,"projects":[{"id":"shop","name":"Shop site","folder":` + quotedJSON(t, link) + `,"created":"2026-05-04T03:02:01Z"}]}`
	projectsFileOf(t, s, old)
	e := idleEngine(t, s)
	for _, sent := range []string{shop, link} {
		response := send(e, "POST", "/api/projects", projectBody("second", "Second", sent), nil)
		if response.Code != 409 || !strings.Contains(response.Body.String(), `"code":"folder_taken"`) {
			t.Errorf("the folder that a stored link leads to, sent as %s: %d %s", sent, response.Code, response.Body)
		}
	}
	if projectsFile(t, s) != old {
		t.Error("the file changed")
	}
}

// A path with braces, and one of more than 1024 bytes that is there, are
// projects: only the system limits a path. A context has no such limit either.
func TestProjectsAPIPathsWithoutOldLimits(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	braced := filepath.Join(projectFolderIn(t, s, "parent"), "{site}")
	must(t, os.Mkdir(braced, 0700))
	deep := projectFolderIn(t, s, "deep")
	for len(deep) <= 1100 {
		deep = filepath.Join(deep, strings.Repeat("d", 40))
	}
	must(t, os.MkdirAll(deep, 0700))
	context := strings.Repeat("c/", 600)
	for _, c := range []struct{ body, path string }{
		{projectBody("braced", "Braced", braced), braced},
		{projectBody("deep", "Deep", deep), deep},
		{projectBodyWith("context", "Context", projectFolderIn(t, s, "ctx"), map[string]any{"context": context}), ""},
	} {
		added := addedProject(t, send(e, "POST", "/api/projects", c.body, nil), 201)
		if c.path != "" && added.Path != c.path {
			t.Errorf("the path is %q, want %q", added.Path, c.path)
		}
	}
	if got, err := readProjects(s); err != nil || len(got.Projects) != 3 || len(got.Projects[1].Path) <= 1024 || got.Projects[2].Context != context {
		t.Errorf("the stored projects: %+v, %v", got.Projects, err)
	}
}
