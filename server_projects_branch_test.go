package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// gitHead makes a folder with a .git folder whose HEAD has content.
func gitHead(t *testing.T, folder, content string) {
	t.Helper()
	must(t, os.MkdirAll(filepath.Join(folder, ".git"), 0700))
	write(t, filepath.Join(folder, ".git", "HEAD"), content)
}

// folderStatusOf reads GET /api/projects/{id} and returns the raw status object.
func folderStatusOf(t *testing.T, e *engine, id string) map[string]any {
	t.Helper()
	response := send(e, "GET", "/api/projects/"+id, "", nil)
	var item struct {
		Status map[string]any `json:"status"`
	}
	must(t, json.Unmarshal(response.Body.Bytes(), &item))
	return item.Status
}

func TestProjectsBranchByKind(t *testing.T) {
	long := "ref: refs/heads/" + strings.Repeat("x", 2000) + "\n"
	cases := []struct {
		name string
		make func(t *testing.T, folder string)
		want string // "" means no branch key
	}{
		{"a plain branch", func(t *testing.T, f string) { gitHead(t, f, "ref: refs/heads/main\n") }, "main"},
		{"no newline at the end", func(t *testing.T, f string) { gitHead(t, f, "ref: refs/heads/dev") }, "dev"},
		{"a name with slashes", func(t *testing.T, f string) { gitHead(t, f, "ref: refs/heads/feat/ui/one\n") }, "feat/ui/one"},
		{"a detached head", func(t *testing.T, f string) { gitHead(t, f, "0123456789abcdef0123456789abcdef01234567\n") }, ""},
		{"no .git", func(t *testing.T, f string) {}, ""},
		{"a .git file of a worktree", func(t *testing.T, f string) { write(t, filepath.Join(f, ".git"), "gitdir: /elsewhere\n") }, ""},
		{"garbage", func(t *testing.T, f string) { gitHead(t, f, "\x00\x01 nonsense") }, ""},
		{"an empty name", func(t *testing.T, f string) { gitHead(t, f, "ref: refs/heads/\n") }, ""},
		{"another kind of ref", func(t *testing.T, f string) { gitHead(t, f, "ref: refs/remotes/origin/main\n") }, ""},
		{"a control character", func(t *testing.T, f string) { gitHead(t, f, "ref: refs/heads/a\x1bb\n") }, ""},
		{"a line break inside", func(t *testing.T, f string) { gitHead(t, f, "ref: refs/heads/a\nb\n") }, ""},
		{"invalid UTF-8", func(t *testing.T, f string) { gitHead(t, f, "ref: refs/heads/a\xffb\n") }, ""},
		{"more than 1 KB", func(t *testing.T, f string) { gitHead(t, f, long) }, ""},
		{"no HEAD", func(t *testing.T, f string) { must(t, os.MkdirAll(filepath.Join(f, ".git"), 0700)) }, ""},
		{"HEAD is a folder", func(t *testing.T, f string) { must(t, os.MkdirAll(filepath.Join(f, ".git", "HEAD"), 0700)) }, ""},
	}
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	for i, c := range cases {
		folder := projectFolderIn(t, s, "f")
		c.make(t, folder)
		id := "p" + string(rune('a'+i))
		addTestProject(t, e, id, id, folder)
		status := folderStatusOf(t, e, id)
		got, has := status["branch"]
		if c.want == "" && has || c.want != "" && got != c.want {
			t.Errorf("%s: status %v, want branch %q", c.name, status, c.want)
		}
		if status["folder"] != "ok" {
			t.Errorf("%s: status %v", c.name, status)
		}
	}
}

func TestProjectsBranchFifoIsNotRead(t *testing.T) {
	folder := projectFolderIn(t, nil, "f")
	head := filepath.Join(folder, ".git", "HEAD")
	must(t, os.MkdirAll(filepath.Dir(head), 0700))
	if err := syscall.Mkfifo(head, 0600); err != nil {
		t.Skip("no fifo here:", err)
	}
	// It is called without the time limit of lookAtBranch, which would hide a
	// call that waits for a writer.
	read := func(kind string) {
		t.Helper()
		done := make(chan string, 1)
		go func() { done <- gitBranch(folder) }()
		select {
		case branch := <-done:
			if branch != "" {
				t.Errorf("%s gave the branch %q", kind, branch)
			}
		case <-time.After(time.Second):
			t.Fatalf("%s made the look wait", kind)
		}
	}
	read("a fifo without a writer")
	writer, err := os.OpenFile(head, os.O_RDWR, 0)
	must(t, err)
	defer func() { _ = writer.Close() }()
	_, err = writer.WriteString("ref: refs/heads/main\n")
	must(t, err)
	read("a fifo with the text of a branch")
}

// A change of one project does not wait for the .git/HEAD of another one.
func TestProjectsBranchOfAnotherIsNotReadByAnAdd(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	shop, docs := projectFolderIn(t, s, "shop"), projectFolderIn(t, s, "docs")
	gitHead(t, shop, "ref: refs/heads/main\n")
	addTestProject(t, e, "shop", "Shop", shop)
	release, blocked := make(chan struct{}), make(chan struct{})
	defer close(release)
	go func() {
		_ = projectChecks.answer(context.Background(), gitHeadFile(shop), func() error { close(blocked); <-release; return nil })
	}()
	<-blocked
	started := time.Now()
	if response := send(e, "POST", "/api/projects", projectBody("docs", "Docs", docs), nil); response.Code != 201 {
		t.Fatalf("add: %d %s", response.Code, response.Body)
	}
	if took := time.Since(started); took >= folderCheckTime {
		t.Errorf("the add took %s, so it waited for the branch of another project", took)
	}
}

func TestProjectsBranchMissingFolderAndAnswers(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	folder := projectFolderIn(t, s, "f")
	gitHead(t, folder, "ref: refs/heads/main\n")
	response := send(e, "POST", "/api/projects", projectBody("a", "A", folder), nil)
	if !strings.Contains(response.Body.String(), `"branch":"main"`) {
		t.Errorf("POST has no branch: %s", response.Body)
	}
	if list := send(e, "GET", "/api/projects", "", nil); !strings.Contains(list.Body.String(), `"branch":"main"`) {
		t.Errorf("the list has no branch: %s", list.Body)
	}
	before := projectTagOf(t, e, "a")
	gitHead(t, folder, "ref: refs/heads/other\n")
	if projectTagOf(t, e, "a") != before {
		t.Error("a checkout changed the tag")
	}
	if folderStatusOf(t, e, "a")["branch"] != "other" {
		t.Error("the new branch is not shown")
	}
	if strings.Contains(projectsFile(t, s), "branch") {
		t.Error("the branch is stored")
	}
	must(t, os.RemoveAll(folder))
	status := folderStatusOf(t, e, "a")
	if _, has := status["branch"]; has || status["folder"] != "missing" {
		t.Errorf("missing folder: %v", status)
	}
}

// A .git/HEAD that does not answer, such as a link into a dead share, leaves
// out the branch and nothing else, in every answer.
func TestProjectsBranchWithoutAnswerLeavesFolderOK(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	folder := projectFolderIn(t, s, "f")
	gitHead(t, folder, "ref: refs/heads/main\n")
	limit := folderCheckTime
	t.Cleanup(func() { folderCheckTime = limit })
	folderCheckTime = 200 * time.Millisecond
	release, blocked := make(chan struct{}), make(chan struct{})
	defer close(release)
	go func() {
		_ = projectChecks.answer(context.Background(), gitHeadFile(folder), func() error { close(blocked); <-release; return nil })
	}()
	<-blocked
	added := send(e, "POST", "/api/projects", projectBody("a", "A", folder), nil)
	if added.Code != 201 || strings.Contains(added.Body.String(), `"branch"`) || !strings.Contains(added.Body.String(), `"folder":"ok"`) {
		t.Errorf("an add beside a HEAD that does not answer: %d %s", added.Code, added.Body)
	}
	if status := folderStatusOf(t, e, "a"); status["folder"] != "ok" || status["branch"] != nil {
		t.Errorf("the status of a folder whose HEAD does not answer: %v", status)
	}
}
