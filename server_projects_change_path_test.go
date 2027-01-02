package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProjectsAPIChangePathStoredResolved(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	addTestProject(t, e, "shop", "Shop", projectFolderIn(t, s, "shop"))
	target := projectFolderIn(t, s, "target")
	link := filepath.Join(filepath.Dir(target), "link")
	if os.Symlink(target, link) != nil {
		t.Skip("no links here")
	}
	answer := changedProject(t, putProject(t, e, "shop", changeBody("Shop", link, nil)))
	if answer.Path != target {
		t.Errorf("stored path %q, want %q", answer.Path, target)
	}
	if !strings.Contains(projectsFile(t, s), `"path": "`+target+`"`) {
		t.Error("the file has no resolved path")
	}
}

func TestProjectsAPIChangePathRefusals(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	shop := projectFolderIn(t, s, "shop")
	dir := filepath.Dir(shop)
	other := projectFolderIn(t, s, "other")
	addTestProject(t, e, "shop", "Shop", shop)
	addTestProject(t, e, "other", "Other", other)
	write(t, filepath.Join(dir, "file.txt"), "a file")
	cases := map[string]struct{ path, says string }{
		"relative":     {"shop", "full path"},
		"dots":         {shop + "/../x", ".."},
		"missing":      {filepath.Join(dir, "nothing"), "does not exist"},
		"a file":       {filepath.Join(dir, "file.txt"), "file, not a folder"},
		"our own":      {s.folder("inbox"), "NightAgent uses"},
		"taken":        {other, "already has this folder"},
		"the disk":     {"/", "whole disk"},
		"control char": {shop + "\a", "control character"},
	}
	before := projectsFile(t, s)
	for name, c := range cases {
		response := putProject(t, e, "shop", changeBody("Shop", c.path, nil))
		if name == "taken" {
			wantProjectsCode(t, response, 409, "folder_taken")
		} else {
			wantFieldRefused(t, response, "path", c.says)
		}
		if !strings.Contains(response.Body.String(), c.says) {
			t.Errorf("%s: %s", name, response.Body)
		}
	}
	if projectsFile(t, s) != before {
		t.Error("a refused path changed the file")
	}
	// Its own folder is no conflict with itself.
	changedProject(t, putProject(t, e, "shop", changeBody("Shop", shop+"/", nil)))
}

func TestProjectsAPIChangePathNestedWarns(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	shop := projectFolderIn(t, s, "shop")
	inner := filepath.Join(shop, "inner")
	must(t, os.MkdirAll(inner, 0700))
	addTestProject(t, e, "other", "Other", projectFolderIn(t, s, "other"))
	addTestProject(t, e, "shop", "Shop", shop)
	answer := changedProject(t, putProject(t, e, "other", changeBody("Other", inner, nil)))
	if len(answer.Warnings) != 1 || !strings.Contains(answer.Warnings[0], "inside the folder of the project Shop") {
		t.Errorf("warnings %v", answer.Warnings)
	}
}

func TestProjectsAPIChangeMissingFolderStillEditable(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	folder := projectFolderIn(t, s, "shop")
	addTestProject(t, e, "shop", "Shop", folder)
	must(t, os.RemoveAll(folder))
	answer := changedProject(t, putProject(t, e, "shop", changeBody("Renamed", folder, map[string]any{"description": "now"})))
	if answer.Name != "Renamed" || answer.Status.Folder != "missing" || answer.Path != folder {
		t.Errorf("a missing folder: %+v", answer)
	}
	// Another path is looked at, so a missing one is refused.
	wantFieldRefused(t, putProject(t, e, "shop", changeBody("Renamed", filepath.Join(filepath.Dir(folder), "no"), nil)), "path", "does not exist")
}

func TestProjectsAPIChangeLeavesFolderAlone(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	folder := projectFolderIn(t, s, "shop")
	write(t, filepath.Join(folder, "keep.txt"), "kept")
	addTestProject(t, e, "shop", "Shop", folder)
	changedProject(t, putProject(t, e, "shop", changeBody("Shop 2", folder, nil)))
	names, err := os.ReadDir(folder)
	must(t, err)
	if b, _ := os.ReadFile(filepath.Join(folder, "keep.txt")); len(names) != 1 || string(b) != "kept" {
		t.Errorf("the folder changed: %v", names)
	}
}
