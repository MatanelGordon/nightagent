package main

import (
	"context"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A file with a token that NightAgent does not write is refused as it is, and
// the error does not show the token. A list without a box keeps its bytes.
func TestProjectBoxStored(t *testing.T) {
	s := quietSettings(t, nil)
	entry := func(box string) string {
		return `{"version":1,"projects":[{"id":"a",` + strings.Replace(projectRest, `"state":"active"`, `"state":"active","box":`+box, 1) + `}]}`
	}
	projectsFileOf(t, s, entry(`{"token":"`+testRootID+`","inode":18446744073709551615}`))
	disk, err := readProjects(s)
	must(t, err)
	if box := disk.Projects[0].Box; box == nil || box.Token != testRootID || box.Inode != 18446744073709551615 {
		t.Errorf("the box is %+v", box)
	}
	must(t, writeProjects(s, disk))
	if again, err := readProjects(s); err != nil || *again.Projects[0].Box != *disk.Projects[0].Box {
		t.Errorf("read again %+v, %v", again, err)
	}
	for _, bad := range []string{`{}`, `{"token":""}`, `{"token":"` + testRootID[1:] + `"}`, `{"token":"` + strings.ToUpper(testRootID) + `"}`, `{"token":"` + testRootID + `0"}`, `{"token":"` + testRootID + `","owner":"me"}`} {
		write(t, projectsPath(s), entry(bad))
		_, err := readProjects(s)
		if err == nil {
			t.Errorf("the box %s was read", bad)
		} else if strings.Contains(strings.ToLower(err.Error()), testRootID[1:]) {
			t.Errorf("the error shows the token: %v", err)
		}
		if projectsFile(t, s) != entry(bad) {
			t.Error("the file changed")
		}
	}
	plain := newProject("a", "A", "/a", time.Now())
	must(t, writeProjects(s, projectsDisk{Version: projectsVersion, Projects: []project{plain}}))
	if file := projectsFile(t, s); strings.Contains(file, "box") || strings.Contains(file, "managed_root_id") {
		t.Errorf("a list without a managed project is %s", file)
	}
}

// boxRoot is a projects folder to make boxes in.
func boxRoot(t *testing.T) (*os.Root, string) {
	t.Helper()
	folder := resolvedFolder(t.TempDir())
	root, err := os.OpenRoot(folder)
	must(t, err)
	t.Cleanup(func() { _ = root.Close() })
	return root, folder
}

// What is at the place of the box already is taken when it has the token, and
// else it stays as it is.
func TestProjectBoxThere(t *testing.T) {
	whole := func(t *testing.T, box string) {
		must(t, os.MkdirAll(filepath.Join(box, "work", "src"), 0750))
		write(t, filepath.Join(box, ".nightagent-project"), testRootID+"\n")
	}
	for name, c := range map[string]struct {
		prepare func(t *testing.T, box string)
		taken   bool
	}{
		"the finished box": {whole, true},
		"an empty folder":  {func(t *testing.T, box string) { must(t, os.Mkdir(box, 0750)) }, false},
		"a file":           {func(t *testing.T, box string) { write(t, box, "mine") }, false},
		"a link to a good one": {func(t *testing.T, box string) {
			whole(t, box+"-real")
			must(t, os.Symlink(box+"-real", box))
		}, false},
		"another token": {func(t *testing.T, box string) {
			whole(t, box)
			write(t, filepath.Join(box, ".nightagent-project"), strings.Repeat("a", 32)+"\n")
		}, false},
		"a damaged token": {func(t *testing.T, box string) {
			whole(t, box)
			write(t, filepath.Join(box, ".nightagent-project"), testRootID)
		}, false},
		"a pipe as the token": {func(t *testing.T, box string) {
			must(t, os.MkdirAll(filepath.Join(box, "work"), 0750))
			must(t, syscall.Mkfifo(filepath.Join(box, ".nightagent-project"), 0600))
		}, false},
		"no work": {func(t *testing.T, box string) {
			whole(t, box)
			must(t, os.RemoveAll(filepath.Join(box, "work")))
		}, false},
		"a link as work": {func(t *testing.T, box string) {
			whole(t, box)
			must(t, os.RemoveAll(filepath.Join(box, "work")))
			must(t, os.Mkdir(filepath.Join(box, "else"), 0750))
			must(t, os.Symlink("else", filepath.Join(box, "work")))
		}, false},
	} {
		t.Run(name, func(t *testing.T) {
			root, folder := boxRoot(t)
			c.prepare(t, filepath.Join(folder, "shop"))
			before := exactTree(t, folder)
			var inode uint64
			var err error
			soon(t, func() { inode, err = makeBox(root, "shop", testRootID) })
			if c.taken && (err != nil || inode != inodeAt(t, filepath.Join(folder, "shop", "work"))) || !c.taken && !errors.Is(err, errBoxOther) {
				t.Errorf("inode %d, error %v", inode, err)
			}
			if after := exactTree(t, folder); !maps.Equal(before, after) {
				t.Errorf("%v changed to %v", before, after)
			}
		})
	}
	t.Run("a folder that appears before the rename", func(t *testing.T) {
		root, folder := boxRoot(t)
		atBoxStep(t, func(stage string) error {
			if stage == "context" {
				must(t, os.Mkdir(filepath.Join(folder, "shop"), 0700))
			}
			return nil
		})
		if _, err := makeBox(root, "shop", testRootID); !errors.Is(err, errBoxOther) {
			t.Errorf("error %v", err)
		}
		if names, err := fs.Glob(os.DirFS(folder), "*"); err != nil || !slices.Equal(names, []string{"shop"}) {
			t.Errorf("the folder has %v, %v", names, err)
		}
		if entries, err := os.ReadDir(filepath.Join(folder, "shop")); err != nil || len(entries) != 0 {
			t.Errorf("the folder of the user has %v, %v", entries, err)
		}
	})
}

// Only the staging folder of this project is removed, and only what NightAgent
// puts in one.
func TestProjectBoxStaging(t *testing.T) {
	staging := ".staging-" + digest([]byte(testRootID))[:16]
	if strings.Contains(staging, testRootID[:8]) || stagingOf(testRootID) != staging {
		t.Errorf("the staging folder is %s, want %s", stagingOf(testRootID), staging)
	}
	half := func(t *testing.T, folder string) {
		must(t, os.MkdirAll(filepath.Join(folder, staging, "work"), 0750))
		write(t, filepath.Join(folder, staging, ".nightagent-project"), "0123")
		must(t, os.MkdirAll(filepath.Join(folder, ".staging-other", "work"), 0750))
	}
	t.Run("left by an earlier try", func(t *testing.T) {
		root, folder := boxRoot(t)
		half(t, folder)
		if _, err := makeBox(root, "shop", testRootID); err != nil {
			t.Fatal(err)
		}
		if names := namesIn(t, folder); !slices.Equal(names, []string{".staging-other", "shop"}) {
			t.Errorf("the folder has %v", names)
		}
	})
	for name, unknown := range map[string]string{"an unknown file": "mine.txt", "a file in work": "work/mine.txt"} {
		t.Run(name, func(t *testing.T) {
			root, folder := boxRoot(t)
			half(t, folder)
			mine := filepath.Join(folder, staging, unknown)
			write(t, mine, "mine")
			_, err := makeBox(root, "shop", testRootID)
			if !errors.Is(err, errStagingUsed) || string(mustRead(t, mine)) != "mine" {
				t.Errorf("error %v", err)
			}
			if names := namesIn(t, folder); !slices.Equal(names, []string{staging, ".staging-other"}) {
				t.Errorf("the folder has %v", names)
			}
		})
	}
	t.Run("a link in its place", func(t *testing.T) {
		root, folder := boxRoot(t)
		must(t, os.MkdirAll(filepath.Join(folder, "mine", "work"), 0750))
		must(t, os.Symlink("mine", filepath.Join(folder, staging)))
		before := exactTree(t, folder)
		if _, err := makeBox(root, "shop", testRootID); !errors.Is(err, errStagingUsed) {
			t.Errorf("error %v", err)
		}
		if after := exactTree(t, folder); !maps.Equal(before, after) {
			t.Errorf("%v changed to %v", before, after)
		}
	})
	t.Run("a file that appears during the create", func(t *testing.T) {
		root, folder := boxRoot(t)
		atBoxStep(t, func(stage string) error {
			if stage != "work" {
				return nil
			}
			write(t, filepath.Join(folder, staging, "mine.txt"), "mine")
			return syscall.EIO
		})
		_, err := makeBox(root, "shop", testRootID)
		if !errors.Is(err, syscall.EIO) || !errors.Is(err, errStagingUsed) || stageOf(err) != "work" {
			t.Errorf("error %v at %s", err, stageOf(err))
		}
		if names := namesIn(t, filepath.Join(folder, staging)); !slices.Equal(names, []string{"mine.txt"}) {
			t.Errorf("the staging folder has %v", names)
		}
	})
}

func namesIn(t *testing.T, folder string) []string {
	t.Helper()
	entries, err := os.ReadDir(folder)
	must(t, err)
	names := []string{}
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	slices.Sort(names)
	return names
}

// managedNight is a limitedNight in a project that NightAgent made.
func managedNight(t *testing.T, extra func(config)) *limitedNight {
	t.Helper()
	got := captureEvents(t)
	s, seen := seeingSettings(t, func(c config) {
		c["budget"]["retry_minutes"] = 60.0
		if extra != nil {
			extra(c)
		}
	})
	first, err := newEngine(s)
	must(t, err)
	work := addEmptyProject(t, first, "shop").Path
	first.close()
	return limitedNightIn(t, s, got, seen, work)
}

// A step in a managed project works only in the folder that NightAgent made.
// For any other folder its attempt ends, and its session stays.
func TestProjectManagedReplaced(t *testing.T) {
	token := func(work string) string { return filepath.Join(filepath.Dir(work), ".nightagent-project") }
	entry := func(change func(p *project)) func(*testing.T, *limitedNight) {
		return func(t *testing.T, n *limitedNight) {
			n.e.mu.Lock()
			defer n.e.mu.Unlock()
			list := slices.Clone(n.e.projects.Projects)
			change(&list[0])
			n.e.projects.Projects = list
		}
	}
	for name, c := range map[string]struct {
		why, status string // status "" is not asked
		change      func(t *testing.T, n *limitedNight)
	}{
		"another folder in its place": {"replaced", "replaced", func(t *testing.T, n *limitedNight) { replaceFolder(t, n.folder) }},
		"made again": {"replaced", "replaced", func(t *testing.T, n *limitedNight) {
			must(t, os.Rename(n.folder, n.folder+"-old")) // so that the inode is not used again
			must(t, os.Mkdir(n.folder, 0750))
			must(t, os.RemoveAll(n.folder+"-old"))
		}},
		"a copy of the whole box": {"replaced", "replaced", func(t *testing.T, n *limitedNight) {
			box := filepath.Dir(n.folder)
			must(t, os.Rename(box, box+"-old"))
			must(t, os.CopyFS(box, os.DirFS(box+"-old")))
			must(t, os.Chmod(token(n.folder), 0600))
		}},
		"a link to it": {"moved", "replaced", func(t *testing.T, n *limitedNight) {
			must(t, os.Rename(n.folder, n.folder+"-real"))
			linkOrSkip(t, n.folder+"-real", n.folder)
		}},
		"gone":                 {"missing", "missing", func(t *testing.T, n *limitedNight) { must(t, os.Rename(n.folder, n.folder+"-away")) }},
		"no token":             {"replaced", "replaced", func(t *testing.T, n *limitedNight) { must(t, os.Remove(token(n.folder))) }},
		"another token":        {"replaced", "replaced", func(t *testing.T, n *limitedNight) { write(t, token(n.folder), testRootID+"\n") }},
		"a broken token":       {"replaced", "replaced", func(t *testing.T, n *limitedNight) { write(t, token(n.folder), "x") }},
		"no box in the list":   {"replaced", "replaced", entry(func(p *project) { p.Box = nil })},
		"no inode in the list": {"replaced", "replaced", entry(func(p *project) { p.Box = &projectBox{Token: p.Box.Token} })},
		"a token on a broken disk": {"denied", "unreadable", func(t *testing.T, _ *limitedNight) {
			before := readBoxToken
			t.Cleanup(func() { readBoxToken = before })
			readBoxToken = func(*os.Root) (string, error) { return "", errors.New("the cause: the disk broke") }
		}},
		"a token of another account": {"denied", "unreadable", func(t *testing.T, n *limitedNight) {
			if os.Geteuid() == 0 {
				t.Skip("root opens everything")
			}
			must(t, os.Chmod(token(n.folder), 0))
		}},
	} {
		t.Run(name, func(t *testing.T) {
			n := managedNight(t, nil)
			c.change(t, n)
			if status := projectsList(t, n.e).Items[0].Status; status.Folder != c.status || status.Branch != "" {
				t.Errorf("the status is %+v, want %s", status, c.status)
			}
			n.goOn()
			r := finish(t, n.e, n.id, ended)
			if p := r.Steps[0]; p.Status != "failed" || p.Session != n.session {
				t.Errorf("the step is %s with the session %q, want %q", p.Status, p.Session, n.session)
			}
			failed := oneAbout(t, n.got, "project.unavailable", limitedStep)
			says := map[string]string{"replaced": "is not the one that NightAgent made", "denied": "could not check"}[c.why]
			text := fieldText(failed.Data["err"])
			if !is(failed, "why", c.why) || !strings.Contains(text, says) {
				t.Errorf("the event: %+v", failed)
			}
			if c.why == "denied" && !strings.Contains(text, "the cause: the disk broke") && !strings.Contains(text, "permission denied") {
				t.Errorf("the event does not have the cause: %s", text)
			}
			if got := workedIn(t); !slices.Equal(got, []string{n.folder}) {
				t.Errorf("the harness worked in %v", got)
			}
			if lost := n.got.named("step.session_lost"); len(lost) != 0 {
				t.Errorf("the session is reported as lost: %+v", lost)
			}
		})
	}
}

// The projects folder can be in the configuration folder, as by default, or
// apart from it. A step works in both, and goes on with its session.
func TestProjectManagedWorks(t *testing.T) {
	for name, extra := range map[string]func(t *testing.T, c config){
		"in the configuration folder": func(*testing.T, config) {},
		"elsewhere": func(t *testing.T, c config) {
			c["folders"]["projects"] = filepath.Join(resolvedFolder(t.TempDir()), "code")
		},
	} {
		t.Run(name, func(t *testing.T) {
			n := managedNight(t, func(c config) { extra(t, c) })
			if status := projectsList(t, n.e).Items[0].Status; status.Folder != "ok" {
				t.Errorf("the status is %+v", status)
			}
			n.goOn()
			r := finish(t, n.e, n.id, ended)
			if p := r.Steps[0]; p.Status != "done" || p.Session != n.session {
				t.Errorf("the step is %s with the session %q, want %q", p.Status, p.Session, n.session)
			}
			if got := workedIn(t); !slices.Equal(got, []string{n.folder, n.folder}) {
				t.Errorf("the harness worked in %v, want twice %s", got, n.folder)
			}
			wantPin(t, "the step", r.Steps[0].Project, stepProject{ID: "shop", Name: "Shop shop", Path: n.folder, Inode: inodeAt(t, n.folder)})
		})
	}
}

// A managed project can be in the configuration folder, and nowhere else among
// the folders of NightAgent, in either direction.
func TestProjectManagedOwnFolders(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	addEmptyProject(t, e, "shop")
	p := savedProject(t, s, "shop")
	if _, problem := checkedProjectFolder(s, p, ""); problem != nil {
		t.Fatalf("the folder that NightAgent made: %+v", problem)
	}
	for name, path := range map[string]string{
		"in the inbox": filepath.Join(s.folder("inbox"), "shop", "work"), "the results": s.folder("results"), "around the configuration": filepath.Dir(configFolder(s)),
	} {
		q := p
		q.Path = resolvedFolder(path)
		must(t, os.MkdirAll(q.Path, 0750))
		if _, problem := checkedProjectFolder(s, q, ""); problem == nil || problem.why != "own_folder" {
			t.Errorf("%s: %+v", name, problem)
		}
	}
	other := p
	other.Path = filepath.Join(filepath.Dir(p.Path), "context")
	if _, problem := checkedProjectFolder(s, other, ""); problem == nil || problem.why != "replaced" {
		t.Errorf("another folder of the box: %+v", problem)
	}
	plain := p
	plain.Managed = false
	if _, problem := checkedProjectFolder(s, plain, ""); problem == nil || problem.why != "own_folder" {
		t.Errorf("a project that NightAgent did not make, in the projects folder: %+v", problem)
	}
}

// The look at the box of a folder that does not answer has the time limit of
// every look.
func TestProjectManagedNoAnswer(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	work := addEmptyProject(t, e, "shop").Path
	shortProjectLook(t, 50*time.Millisecond)
	release, blocked := make(chan struct{}), make(chan struct{})
	defer close(release)
	go func() {
		_ = projectChecks.answer(context.Background(), work, func() error { close(blocked); <-release; return nil })
	}()
	<-blocked
	if status := projectsList(t, e).Items[0].Status; status.Folder != "unchecked" {
		t.Errorf("the status is %+v", status)
	}
}
