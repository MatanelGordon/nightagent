package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// projectsVersion is the version of projects.json. A change of what a field
// means raises it, so that a release that does not know it refuses the file.
const projectsVersion = 1

// project is a named folder of this machine that prompts can work in.
type project struct {
	ID      string    `json:"id"` // fixed once made
	Name    string    `json:"name"`
	Folder  string    `json:"folder"` // absolute, cleaned, as typed (links not resolved)
	Created time.Time `json:"created"`
}

type projectsDisk struct {
	Version  int       `json:"version"`
	Projects []project `json:"projects"`
}

// projectsPath is the file of the projects. It is beside the queue, in a
// folder that run loading skips because its name starts with a dot.
func projectsPath(s *settings) string {
	return filepath.Join(s.folder("results"), ".projects", "projects.json")
}

// readProjects returns the projects and the tag of the file. A missing file is
// an empty list, and a read makes neither the file nor its folder. A file of
// another version or with an unknown key is an error and stays as it is.
func readProjects(s *settings) (projectsDisk, string, error) {
	empty := projectsDisk{Version: projectsVersion, Projects: []project{}}
	b, err := os.ReadFile(projectsPath(s))
	if errors.Is(err, fs.ErrNotExist) {
		return empty, projectsTag(nil), nil
	}
	if err != nil {
		return empty, "", err
	}
	var disk projectsDisk
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err = dec.Decode(&disk); err != nil {
		return empty, "", err
	}
	if disk.Version != projectsVersion {
		return empty, "", fmt.Errorf("unsupported projects version %d", disk.Version)
	}
	if disk.Projects == nil {
		disk.Projects = []project{}
	}
	return disk, projectsTag(b), nil
}

// writeProjects replaces the file. The caller holds projectSaves.
func writeProjects(s *settings, disk projectsDisk) error {
	if err := os.MkdirAll(filepath.Dir(projectsPath(s)), 0700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(disk, "", "  ")
	if err != nil {
		return err
	}
	return atomic(projectsPath(s), b, 0600)
}

// projectsTag is the ETag of the bytes of the file, so a hand edit changes it.
func projectsTag(b []byte) string { return `"` + digest(b) + `"` }
