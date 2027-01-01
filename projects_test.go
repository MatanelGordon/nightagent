package main

import (
	"bytes"
	"os"
	"path/filepath"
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
	want := projectsDisk{Version: projectsVersion, Projects: []project{
		{ID: "shop", Name: "Shop site", Folder: "/srv/shop", Created: time.Date(2026, 5, 4, 3, 2, 1, 0, time.UTC)},
	}}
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
	if got.Version != 1 || len(got.Projects) != 1 || got.Projects[0] != want.Projects[0] {
		t.Errorf("read %+v, want %+v", got, want)
	}
	b, err := os.ReadFile(projectsPath(s))
	must(t, err)
	if tag != `"`+digest(b)+`"` {
		t.Errorf("the tag %s is not the digest of the file", tag)
	}
}

// The API writes only IDs that it can address, one entry for each. A file with
// another ID was edited by hand, and is refused as it is.
func TestProjectsStoreRefusesBadIDs(t *testing.T) {
	entry := func(id string) string {
		return `{"id":"` + id + `","name":"A","folder":"/a","created":"2026-05-04T03:02:01Z"}`
	}
	for name, entries := range map[string]string{
		"an empty ID":      entry(""),
		"a malformed ID":   entry("Shop site"),
		"a repeated ID":    entry("a") + "," + entry("b") + "," + entry("a"),
		"an ID too long":   entry("a" + strings.Repeat("b", 32)),
		"no ID at all":     `{"name":"A","folder":"/a","created":"2026-05-04T03:02:01Z"}`,
		"a digit in front": entry("2shops"),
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
		"a later version": `{"version":2,"projects":[]}`,
		"no version":      `{"projects":[]}`,
		"an unknown key":  `{"version":1,"projects":[{"id":"a","name":"A","folder":"/a","created":"2026-05-04T03:02:01Z","host":"b"}]}`,
		"not JSON":        `projects: []`,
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
