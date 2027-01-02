package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// placeHarness writes the folder that it is started in to a file, one line for
// each start, and goes on as the fake harness. A session that is resumed runs
// the lines of ON_RESUME first.
const placeHarness = `#!/bin/sh
pwd -P >> "$WORKED_IN"
case " $* " in *" --resume "*) eval "$ON_RESUME" ;; esac
exec "$FAKE_HARNESS" "$@"
`

// placeHarnessAt makes the harness of placeHarness with this file name.
func placeHarnessAt(t *testing.T, name string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	must(t, os.WriteFile(path, []byte(placeHarness), 0700))
	return path
}

// placeSettings are quiet settings whose harness says where it was started.
func placeSettings(t *testing.T, extra func(config)) *settings {
	t.Helper()
	cwd, err := os.Getwd()
	must(t, err)
	t.Setenv("FAKE_HARNESS", filepath.Join(cwd, "build", "fake-claude"))
	t.Setenv("WORKED_IN", filepath.Join(t.TempDir(), "worked-in"))
	t.Setenv("ON_RESUME", "")
	harness := placeHarnessAt(t, "harness")
	return quietSettings(t, func(c config) {
		c["harness"]["command"] = []string{harness, "-p", "{prompt}"}
		if extra != nil {
			extra(c)
		}
	})
}

// workedIn are the folders that the harness was started in, in order.
func workedIn(t *testing.T) []string {
	t.Helper()
	b, err := os.ReadFile(os.Getenv("WORKED_IN"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return strings.Fields(string(b))
}

// storedProjects writes projects.json before an engine is started.
func storedProjects(t *testing.T, s *settings, list ...project) {
	t.Helper()
	must(t, writeProjects(s, projectsDisk{Version: projectsVersion, Projects: list}))
}

// shopAt is the project shop with this folder.
func shopAt(folder string) project { return newProject("shop", "Web shop", folder, time.Now()) }

// placeRun is an engine that launches nothing by itself, with the project shop
// and one run of one prompt.
type placeRun struct {
	s      *settings
	e      *engine
	folder string
	in     attemptInput
	j      job
}

func newPlaceRun(t *testing.T, raw string, extra func(config)) *placeRun {
	t.Helper()
	s := placeSettings(t, extra)
	folder := projectFolderIn(t, s, "shop")
	storedProjects(t, s, shopAt(folder))
	p := &placeRun{s: s, e: idleEngine(t, s), folder: folder}
	p.prompt(t, raw)
	return p
}

// prompt makes another run, of a prompt with this text.
func (p *placeRun) prompt(t *testing.T, raw string) {
	t.Helper()
	_, options, _ := parseMarkdown([]byte(raw))
	r, err := p.e.createRun(time.Now(), []prompt{{Name: "1a-work.md", Chain: "a", Raw: []byte(raw), Options: options}}, nil, nil, "manual")
	must(t, err)
	p.in, p.j = attemptInput{options: options, at: time.Now(), cancel: func(error) {}}, job{r.ID, r.Steps[0].Name}
}

func (p *placeRun) attempt(ctx context.Context) outcome {
	o, _ := p.e.attempt(ctx, p.j, p.s, p.in)
	return o
}

// setProjects replaces the list in memory.
func (p *placeRun) setProjects(list ...project) {
	p.e.mu.Lock()
	defer p.e.mu.Unlock()
	p.e.projects.Projects = list
}

// shortProjectLook sets the time for one look at a folder.
func shortProjectLook(t *testing.T, limit time.Duration) {
	t.Helper()
	before, pause := folderCheckTime, outputCheckPause
	folderCheckTime, outputCheckPause = limit, 5*time.Millisecond
	t.Cleanup(func() { folderCheckTime, outputCheckPause = before, pause })
}

// blockedProjectLook holds the look at the folder until the test ends or
// answers it, as a share that does not answer does.
func blockedProjectLook(t *testing.T, path, workdir string) (answers func()) {
	t.Helper()
	release, blocked := make(chan struct{}), make(chan struct{})
	answers = sync.OnceFunc(func() { close(release) })
	t.Cleanup(answers)
	go func() {
		_ = projectChecks.answer(context.Background(), projectLookKey(path, workdir), func() error { close(blocked); <-release; return nil })
	}()
	<-blocked
	return answers
}

// projectLookIs waits until the look at the folder is as ready says.
func projectLookIs(t *testing.T, path string, ready func(*folderOp) bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(time.Millisecond) {
		projectChecks.mu.Lock()
		op := projectChecks.ops[projectLookKey(path, "")]
		ok := op != nil && ready(op)
		projectChecks.mu.Unlock()
		if ok {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the look at the folder did not get there")
		}
	}
}
