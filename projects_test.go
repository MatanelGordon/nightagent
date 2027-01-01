package main

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestProjectsStoreMissingFileIsEmpty(t *testing.T) {
	s := quietSettings(t, nil)
	disk, tag, err := readProjects(s)
	must(t, err)
	if disk.Version != projectsVersion || disk.Projects == nil || len(disk.Projects) != 0 {
		t.Fatalf("the list without a file: %+v", disk)
	}
	if tag != `"`+digest(nil)+`"` {
		t.Errorf("the tag without a file: %s", tag)
	}
	if _, err := os.Lstat(filepath.Dir(projectsPath(s))); !os.IsNotExist(err) {
		t.Errorf("a read made the folder: %v", err)
	}
}

func TestProjectsStoreRoundTrip(t *testing.T) {
	s := quietSettings(t, nil)
	retries, cloned := 2, time.Date(2026, 5, 3, 3, 2, 1, 0, time.UTC)
	full := project{
		ID: "shop", Name: "Shop site", Machine: "", Path: "/srv/shop", Description: "The shop.", Context: "notes", Decisions: "strict",
		Defaults:   projectDefaults{Model: "m", Timeout: "1h", MaxRetries: &retries, ExtraArgs: []string{"--fast"}},
		OneAtATime: false, Managed: true, Origin: projectOrigin{Kind: "clone", URL: "https://example.com/shop.git", At: &cloned},
		Temporary: &projectTemporary{Days: 7}, State: "trashed",
		Created: time.Date(2026, 5, 4, 3, 2, 1, 0, time.UTC), Edited: time.Date(2026, 5, 5, 3, 2, 1, 0, time.UTC),
	}
	plain := newProject("docs", "Docs", "/srv/docs", time.Date(2026, 5, 6, 3, 2, 1, 0, time.UTC))
	want := projectsDisk{Version: projectsVersion, Projects: []project{full, plain}}
	must(t, writeProjects(s, want))
	if projectsPath(s) != filepath.Join(s.folder("results"), ".projects", "projects.json") {
		t.Errorf("the file is %s", projectsPath(s))
	}
	info, err := os.Stat(projectsPath(s))
	must(t, err)
	if info.Mode().Perm() != 0600 {
		t.Errorf("the mode is %v, want 0600", info.Mode().Perm())
	}
	got, tag, err := readProjects(s)
	must(t, err)
	if got.Version != 1 || !reflect.DeepEqual(got.Projects, want.Projects) {
		t.Errorf("read %+v, want %+v", got, want)
	}
	b, err := os.ReadFile(projectsPath(s))
	must(t, err)
	if tag != `"`+digest(b)+`"` {
		t.Errorf("the tag %s is not the digest of the file", tag)
	}
	// The file has the names of the spec, and every field of a plain project.
	file := string(b)
	for _, part := range []string{
		`"path": "/srv/docs"`, `"machine": ""`, `"description": ""`, `"context": ""`, `"decisions": "normal"`, `"model": ""`, `"timeout": ""`,
		`"max_retries": null`, `"extra_args": []`, `"one_at_a_time": true`, `"managed": false`, `"temporary": null`, `"state": "active"`,
		`"edited": "2026-05-06T03:02:01Z"`, `"days": 7`, `"url": "https://example.com/shop.git"`, `"at": "2026-05-03T03:02:01Z"`,
	} {
		if !strings.Contains(file, part) {
			t.Errorf("the file has no %s:\n%s", part, file)
		}
	}
	if strings.Contains(file, `"folder":`) || strings.Count(file, `"url"`) != 1 || strings.Count(file, `"at"`) != 1 {
		t.Errorf("the file has a folder key, or a url or at of a plain project:\n%s", file)
	}
}

// The first shape of the file, which no release had, is read as it is: the
// folder is the path as written, and the other fields are the defaults.
func TestProjectsStoreReadsM6File(t *testing.T) {
	s := quietSettings(t, nil)
	const content = `{
  "version": 1,
  "projects": [
    {"id": "shop", "name": "Shop site", "folder": "/srv/link/../shop", "created": "2026-05-04T03:02:01Z"},
    {"id": "docs", "name": "Docs", "folder": "/srv/docs", "created": "2026-05-05T03:02:01Z"}
  ]
}
`
	must(t, os.MkdirAll(filepath.Dir(projectsPath(s)), 0700))
	must(t, os.WriteFile(projectsPath(s), []byte(content), 0600))
	got, tag, err := readProjects(s)
	must(t, err)
	shop, docs := time.Date(2026, 5, 4, 3, 2, 1, 0, time.UTC), time.Date(2026, 5, 5, 3, 2, 1, 0, time.UTC)
	want := []project{
		{ID: "shop", Name: "Shop site", Path: "/srv/link/../shop", Decisions: "normal", Defaults: projectDefaults{ExtraArgs: []string{}},
			OneAtATime: true, Origin: projectOrigin{Kind: "folder"}, State: "active", Created: shop, Edited: shop},
		{ID: "docs", Name: "Docs", Path: "/srv/docs", Decisions: "normal", Defaults: projectDefaults{ExtraArgs: []string{}},
			OneAtATime: true, Origin: projectOrigin{Kind: "folder"}, State: "active", Created: docs, Edited: docs},
	}
	if !reflect.DeepEqual(got.Projects, want) {
		t.Errorf("read %+v, want %+v", got.Projects, want)
	}
	if tag != `"`+digest([]byte(content))+`"` {
		t.Errorf("the tag %s is not the digest of the file", tag)
	}
	after, err := os.ReadFile(projectsPath(s))
	must(t, err)
	if string(after) != content {
		t.Errorf("a read changed the file to %s", after)
	}
}

// projectRest is every field of a stored project but its ID.
const projectRest = `"name":"A","machine":"","path":"/a","description":"","context":"","decisions":"normal",` +
	`"defaults":{"model":"","timeout":"","max_retries":null,"extra_args":[]},"one_at_a_time":true,"managed":false,` +
	`"origin":{"kind":"folder"},"temporary":null,"state":"active","created":"2026-05-04T03:02:01Z","edited":"2026-05-04T03:02:01Z"`

// The API writes only IDs that it can address, one entry for each. A file with
// another ID was edited by hand, and is refused as it is.
func TestProjectsStoreRefusesBadIDs(t *testing.T) {
	entry := func(id string) string {
		return `{"id":"` + id + `",` + projectRest + `}`
	}
	for name, entries := range map[string]string{
		"an empty ID":                 entry(""),
		"a malformed ID":              entry("Shop site"),
		"a repeated ID":               entry("a") + "," + entry("b") + "," + entry("a"),
		"an ID too long":              entry("a" + strings.Repeat("b", 32)),
		"no ID at all":                `{` + projectRest + `}`,
		"a digit in front":            entry("2shops"),
		"a bad ID of the first shape": `{"id":"Shop site","name":"A","folder":"/a","created":"2026-05-04T03:02:01Z"}`,
	} {
		t.Run(name, func(t *testing.T) {
			s := quietSettings(t, nil)
			content := `{"version":1,"projects":[` + entries + `]}`
			must(t, os.MkdirAll(filepath.Dir(projectsPath(s)), 0700))
			must(t, os.WriteFile(projectsPath(s), []byte(content), 0600))
			if disk, _, err := readProjects(s); err == nil {
				t.Fatalf("the file was read: %+v", disk.Projects)
			}
			after, err := os.ReadFile(projectsPath(s))
			must(t, err)
			if !bytes.Equal(after, []byte(content)) {
				t.Errorf("the file changed to %s", after)
			}
		})
	}
}

func TestProjectsStoreRefusesUnknownVersionAndKeys(t *testing.T) {
	for name, content := range map[string]string{
		"a later version":                 `{"version":2,"projects":[]}`,
		"no version":                      `{"projects":[]}`,
		"an unknown key":                  `{"version":1,"projects":[{"id":"a","name":"A","folder":"/a","created":"2026-05-04T03:02:01Z","host":"b"}]}`,
		"not JSON":                        `projects: []`,
		"an unknown key in the new shape": `{"version":1,"projects":[{"id":"a",` + projectRest + `,"host":"b"}]}`,
		"both folder and path":            `{"version":1,"projects":[{"id":"a","folder":"/a",` + projectRest + `}]}`,
		"folder and a later field":        `{"version":1,"projects":[{"id":"a","name":"A","folder":"/a","created":"2026-05-04T03:02:01Z","description":"ask first","state":"trashed"}]}`,
		"an unknown state":                `{"version":1,"projects":[{"id":"a",` + strings.Replace(projectRest, `"state":"active"`, `"state":"asleep"`, 1) + `}]}`,
		"no state":                        `{"version":1,"projects":[{"id":"a",` + strings.Replace(projectRest, `"state":"active",`, ``, 1) + `}]}`,
		"an unknown decisions":            `{"version":1,"projects":[{"id":"a",` + strings.Replace(projectRest, `"decisions":"normal"`, `"decisions":"bold"`, 1) + `}]}`,
		"an unknown origin":               `{"version":1,"projects":[{"id":"a",` + strings.Replace(projectRest, `"kind":"folder"`, `"kind":"tape"`, 1) + `}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			s := quietSettings(t, nil)
			must(t, os.MkdirAll(filepath.Dir(projectsPath(s)), 0700))
			must(t, os.WriteFile(projectsPath(s), []byte(content), 0600))
			if _, _, err := readProjects(s); err == nil {
				t.Fatal("the file was read")
			}
			after, err := os.ReadFile(projectsPath(s))
			must(t, err)
			if !bytes.Equal(after, []byte(content)) {
				t.Errorf("the file changed to %s", after)
			}
		})
	}
}
