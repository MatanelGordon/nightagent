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
	if len(listed.Items) != 1 || !reflect.DeepEqual(listed.Items[0], added.projectItem) || listed.ETag != response.Header().Get("ETag") {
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
