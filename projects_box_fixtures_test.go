package main

import (
	"errors"
	"io/fs"
	"maps"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

// boxStages are the points of a create in their order. The first is before the
// project is saved, and all others are after that.
var boxStages = []string{"mark", "root", "staging", "token", "work", "context", "rename", "sync", "check"}

// emptyBody is the body of an add of a project with a new empty folder.
func emptyBody(id, name string, more map[string]any) string {
	body := map[string]any{"from": map[string]any{"kind": "empty"}}
	maps.Copy(body, more)
	return projectBodyWith(id, name, "", body)
}

// addEmptyProject makes a project over the API, or fails the test.
func addEmptyProject(t *testing.T, e *engine, id string) projectAnswer {
	t.Helper()
	return addedProject(t, send(e, "POST", "/api/projects", emptyBody(id, "Shop "+id, nil), nil), 201)
}

// retryOf presses Try again with the tag that the project has now.
func retryOf(t *testing.T, e *engine, id string) *httptest.ResponseRecorder {
	t.Helper()
	return send(e, "POST", "/api/projects/"+id+"/retry", "{}", ifMatch(projectTagOf(t, e, id)))
}

// servedAgain is restarted as the service does it.
func servedAgain(t *testing.T, e *engine, s *settings) *engine {
	t.Helper()
	e = restarted(t, e, s)
	e.finishProjects()
	return e
}

// atBoxStep runs do at each point of a create until the test ends.
func atBoxStep(t *testing.T, do func(stage string) error) {
	t.Helper()
	before := boxStep
	boxStep = do
	t.Cleanup(func() { boxStep = before })
}

// failAtBoxStep makes the create fail at one point, until the function that it
// returns is called.
func failAtBoxStep(t *testing.T, at string) (works func()) {
	t.Helper()
	before := boxStep
	atBoxStep(t, func(stage string) error {
		if stage == at {
			return errors.New("the disk broke")
		}
		return nil
	})
	return func() { boxStep = before }
}

// shortBoxTime sets how long a create may take.
func shortBoxTime(t *testing.T, limit time.Duration) {
	t.Helper()
	before := boxTime
	boxTime = limit
	t.Cleanup(func() { boxTime = before })
}

// boxFree waits until nothing works on the box of the project any more.
func boxFree(t *testing.T, s *settings, id string) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		folderWork.mu.Lock()
		op := folderWork.ops[boxKey(s, id)]
		folderWork.mu.Unlock()
		if op == nil {
			return
		}
	}
	t.Fatal("the work on the box does not end")
}

// savedProject is the project as projects.json has it.
func savedProject(t *testing.T, s *settings, id string) project {
	t.Helper()
	disk, err := readProjects(s)
	must(t, err)
	i := slices.IndexFunc(disk.Projects, func(p project) bool { return p.ID == id })
	if i < 0 {
		t.Fatalf("no project %s in the file: %+v", id, disk.Projects)
	}
	return disk.Projects[i]
}

// inProjects are the names in the projects folder, without the mark.
func inProjects(t *testing.T, s *settings) []string {
	t.Helper()
	entries, err := os.ReadDir(s.folder("projects"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	names := []string{}
	for _, entry := range entries {
		if entry.Name() != projectsMark {
			names = append(names, entry.Name())
		}
	}
	return names
}

// wantMade fails unless the file says that the project is active and its box is
// whole and is the one of the file.
func wantMade(t *testing.T, s *settings, id string) project {
	t.Helper()
	p := savedProject(t, s, id)
	box := filepath.Join(resolvedFolder(s.folder("projects")), id)
	if p.State != projectActive || !p.Managed || p.Origin.Kind != "empty" || p.Path != filepath.Join(box, "work") || p.Box == nil {
		t.Fatalf("the project is %+v", p)
	}
	if !regexp.MustCompile(`^[0-9a-f]{32}$`).MatchString(p.Box.Token) || p.Box.Inode != inodeAt(t, p.Path) {
		t.Errorf("the box of the file is %+v, the folder has the inode %d", p.Box, inodeAt(t, p.Path))
	}
	if got := string(mustRead(t, filepath.Join(box, ".nightagent-project"))); got != p.Box.Token+"\n" {
		t.Errorf("the token file holds %q, the list %q", got, p.Box.Token)
	}
	names := []string{}
	entries, err := os.ReadDir(box)
	must(t, err)
	for _, entry := range entries {
		info, err := entry.Info()
		must(t, err)
		if names = append(names, entry.Name()); entry.Name() == ".nightagent-project" && info.Mode() != 0600 || entry.Name() != ".nightagent-project" && (!info.IsDir() || info.Mode().Perm()&^0750 != 0) {
			t.Errorf("%s has the mode %v", entry.Name(), info.Mode())
		}
	}
	if !slices.Equal(names, []string{".nightagent-project", "context", "work"}) {
		t.Errorf("the box has %v", names)
	}
	wantNoStaging(t, s)
	return p
}

// wantNotMade fails unless the file says that the project failed and nothing of
// it is in the projects folder.
func wantNotMade(t *testing.T, s *settings, id string) {
	t.Helper()
	if p := savedProject(t, s, id); p.State != "failed" || p.Box == nil || p.Box.Inode != 0 {
		t.Errorf("the project is %+v with %+v", p, p.Box)
	}
	if slices.Contains(inProjects(t, s), id) {
		t.Errorf("the folder of a failed project is there: %v", inProjects(t, s))
	}
	wantNoStaging(t, s)
}

func wantNoStaging(t *testing.T, s *settings) {
	t.Helper()
	for _, name := range inProjects(t, s) {
		if strings.HasPrefix(name, ".staging-") && name != ".staging-other" {
			t.Errorf("a staging folder is left: %s", name)
		}
	}
}

// stoppedCopy copies the list and the projects folder as they are now, which is
// what a service finds that stopped at this moment. The inodes are others.
func stoppedCopy(t *testing.T, s *settings) *settings {
	t.Helper()
	next := quietSettings(t, nil)
	for _, folder := range []func(*settings) string{
		func(s *settings) string { return filepath.Dir(projectsPath(s)) },
		func(s *settings) string { return s.folder("projects") },
	} {
		if _, err := os.Stat(folder(s)); errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if out, err := exec.Command("cp", "-a", folder(s), folder(next)).CombinedOutput(); err != nil {
			t.Fatalf("cp: %v %s", err, out)
		}
	}
	if file := projectsFile(t, next); file != "" {
		write(t, projectsPath(next), strings.ReplaceAll(file, resolvedFolder(s.folder("projects")), resolvedFolder(next.folder("projects"))))
	}
	return next
}
