package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// sftpPublishSource opens a writable source with the answers folder /answers
// and a second connection of the test to look at what the server holds.
func sftpPublishSource(t *testing.T, change func(*sourceConfig)) (*sftpSource, *sftpConn, *sftpTestServer) {
	t.Helper()
	public, private := sftpTestKey(t)
	server := startSFTPTestServer(t, public)
	keyFile := sftpTestKeyFile(t, private)
	src := sftpWriteSource(t, server, keyFile, func(config *sourceConfig) {
		config.Fields["outputs"] = "/answers"
		if change != nil {
			change(config)
		}
	})
	target := sftpTestTarget(server, keyFile)
	target.Timeout = time.Minute
	conn, err := sftpConnect(context.Background(), target)
	must(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	return src, conn, server
}

// sftpPublishLocal writes the files of a step below a new folder and returns
// them as the engine hands them over.
func sftpPublishLocal(t *testing.T, files map[string]string, folder string) outputSet {
	t.Helper()
	root := t.TempDir()
	out := outputSet{Run: "run", Step: "step", Folder: folder}
	for rel, text := range files {
		full := filepath.Join(root, filepath.FromSlash(strings.ReplaceAll(rel, "/", "_")))
		must(t, os.WriteFile(full, []byte(text), 0600))
		out.Files = append(out.Files, outputFile{Rel: rel, Path: full})
	}
	return out
}

func sftpPublishRead(t *testing.T, conn *sftpConn, name string) string {
	t.Helper()
	file, err := conn.Open(name)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	defer func() { _ = file.Close() }()
	body, err := io.ReadAll(file)
	must(t, err)
	return string(body)
}

func sftpPublishMissing(t *testing.T, conn *sftpConn, names ...string) {
	t.Helper()
	for _, name := range names {
		if _, err := conn.Lstat(name); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s: %v, want it missing", name, err)
		}
	}
}

func TestSFTPPublishCopiesFilesBelowTheAnswersFolder(t *testing.T) {
	src, conn, _ := sftpPublishSource(t, nil)
	out := sftpPublishLocal(t, map[string]string{
		"results/run/a.md": "A", "responses/run/a.html": "<p>A</p>", "results/run/step/x/y.md": "Y",
	}, "results/run/step/")
	must(t, src.Publish(context.Background(), out))
	for name, want := range map[string]string{
		"/answers/results/run/a.md": "A", "/answers/responses/run/a.html": "<p>A</p>", "/answers/results/run/step/x/y.md": "Y",
	} {
		if got := sftpPublishRead(t, conn, name); got != want {
			t.Fatalf("%s = %q, want %q", name, got, want)
		}
	}
	// A second copy replaces the files.
	out = sftpPublishLocal(t, map[string]string{"results/run/a.md": "A2"}, "")
	must(t, src.Publish(context.Background(), out))
	if got := sftpPublishRead(t, conn, "/answers/results/run/a.md"); got != "A2" {
		t.Fatalf("a.md = %q after the second copy", got)
	}
}

func TestSFTPPublishDoesNothingWithoutAnAnswersFolder(t *testing.T) {
	public, private := sftpTestKey(t)
	server := startSFTPTestServer(t, public)
	src := sftpWriteSource(t, server, sftpTestKeyFile(t, private), nil)
	out := sftpPublishLocal(t, map[string]string{"results/run/a.md": "A"}, "results/run/step/")
	must(t, src.Publish(context.Background(), out))
	readOnly := sftpTestSource(t, server, sftpTestKeyFile(t, private), "/prompts", 5*time.Second)
	must(t, readOnly.Publish(context.Background(), out))
	if n := server.Connects.Load(); n != 0 {
		t.Fatalf("the server had %d connections, want none", n)
	}
}

func TestSFTPPublishWithAnEmptySetDeletesNothing(t *testing.T) {
	src, conn, _ := sftpPublishSource(t, nil)
	out := sftpPublishLocal(t, map[string]string{"results/run/step/a.md": "A", "results/run/step/b.md": "B"}, "results/run/step/")
	must(t, src.Publish(context.Background(), out))
	must(t, src.Publish(context.Background(), outputSet{}))
	// Files without a folder do not clean up either.
	out = sftpPublishLocal(t, map[string]string{"results/run/step/a.md": "A"}, "")
	must(t, src.Publish(context.Background(), out))
	if got := sftpPublishRead(t, conn, "/answers/results/run/step/b.md"); got != "B" {
		t.Fatalf("b.md = %q", got)
	}
}

func TestSFTPPublishRemovesStaleFiles(t *testing.T) {
	src, conn, _ := sftpPublishSource(t, nil)
	first := sftpPublishLocal(t, map[string]string{
		"results/run/step/a.md": "A", "results/run/step/b.md": "B", "results/run/step/sub/c.md": "C", "results/run/other.md": "O",
	}, "results/run/step/")
	must(t, src.Publish(context.Background(), first))
	second := sftpPublishLocal(t, map[string]string{"results/run/step/a.md": "A2"}, "results/run/step/")
	must(t, src.Publish(context.Background(), second))
	if got := sftpPublishRead(t, conn, "/answers/results/run/step/a.md"); got != "A2" {
		t.Fatalf("a.md = %q", got)
	}
	if got := sftpPublishRead(t, conn, "/answers/results/run/other.md"); got != "O" {
		t.Fatalf("a file outside the folder of the step changed: %q", got)
	}
	sftpPublishMissing(t, conn, "/answers/results/run/step/b.md", "/answers/results/run/step/sub/c.md", "/answers/results/run/step/sub")
}

func TestSFTPPublishRefusesBadPaths(t *testing.T) {
	src, conn, _ := sftpPublishSource(t, nil)
	files := []string{
		"../evil.md", "/abs.md", "a//b.md", "a/../../c.md", ".nightagent/x.md", "bad\\name.md", "ctl\x01.md",
		strings.Repeat("n", 256) + ".md", "folder/", ".hidden/ok.md", "good.md",
	}
	local := filepath.Join(t.TempDir(), "one.txt")
	must(t, os.WriteFile(local, []byte("text"), 0600))
	var out outputSet
	for _, rel := range files {
		out.Files = append(out.Files, outputFile{Rel: rel, Path: local})
	}
	err := src.Publish(context.Background(), out)
	if err == nil {
		t.Fatal("bad paths were accepted")
	}
	// A leading dot is a name like any other, except that of the folder of NightAgent.
	for _, name := range []string{"/answers/.hidden/ok.md", "/answers/good.md"} {
		if got := sftpPublishRead(t, conn, name); got != "text" {
			t.Fatalf("%s = %q, want the other files copied", name, got)
		}
	}
	sftpPublishMissing(t, conn, "/evil.md", "/abs.md", "/answers/a/b.md", "/c.md", "/answers/.nightagent/x.md", "/answers/bad\\name.md", "/answers/ctl\x01.md")
	if strings.Contains(err.Error(), "\x01") || strings.Contains(err.Error(), "\n") {
		t.Fatalf("the error holds a control character: %q", err)
	}
}

func TestSFTPPublishRefusesMoreFilesThanItKeeps(t *testing.T) {
	src, conn, _ := sftpPublishSource(t, nil)
	out := sftpPublishLocal(t, map[string]string{"results/run/a.md": "A"}, "results/run/")
	out.Files = append(out.Files, make([]outputFile, sftpMaxOutputFiles)...)
	if err := src.Publish(context.Background(), out); err == nil {
		t.Fatal("more files than the limit were accepted")
	}
	sftpPublishMissing(t, conn, "/answers/results/run/a.md")
}

func TestSFTPPublishFollowsNoLink(t *testing.T) {
	src, conn, _ := sftpPublishSource(t, nil)
	for _, dir := range []string{"/elsewhere", "/answers", "/answers/results", "/answers/results/run"} {
		must(t, conn.Mkdir(dir))
	}
	must(t, conn.Symlink("/elsewhere", "/answers/results/run/linked"))
	// A file whose folder is a link fails; the others are copied.
	out := sftpPublishLocal(t, map[string]string{"results/run/linked/a.md": "A", "results/run/ok.md": "B"}, "")
	if err := src.Publish(context.Background(), out); err == nil || !strings.Contains(err.Error(), "linked") {
		t.Fatalf("error = %v, want the file in the linked folder named", err)
	}
	sftpPublishMissing(t, conn, "/elsewhere/a.md")
	if got := sftpPublishRead(t, conn, "/answers/results/run/ok.md"); got != "B" {
		t.Fatalf("ok.md = %q", got)
	}
}

func TestSFTPPublishRemovesLinksAndNeverFollowsThem(t *testing.T) {
	src, conn, _ := sftpPublishSource(t, nil)
	for _, dir := range []string{"/elsewhere", "/answers", "/answers/results", "/answers/results/run", "/answers/results/run/step"} {
		must(t, conn.Mkdir(dir))
	}
	sftpTestPut(t, conn, "/elsewhere/keep.md", "kept")
	must(t, conn.Symlink("/elsewhere", "/answers/results/run/step/out"))
	must(t, conn.Symlink("/answers/results/run/step", "/answers/results/run/step/loop"))
	out := sftpPublishLocal(t, map[string]string{"results/run/step/a.md": "A"}, "results/run/step/")
	must(t, src.Publish(context.Background(), out))
	sftpPublishMissing(t, conn, "/answers/results/run/step/out", "/answers/results/run/step/loop")
	if got := sftpPublishRead(t, conn, "/elsewhere/keep.md"); got != "kept" {
		t.Fatalf("keep.md = %q: a link was followed", got)
	}
	// The folder of the step itself may not be a link.
	must(t, conn.Symlink("/elsewhere", "/answers/results/run/linked"))
	err := src.Publish(context.Background(), outputSet{Folder: "results/run/linked/"})
	if !errors.Is(err, errSFTPNotFolder) {
		t.Fatalf("error = %v, want %v", err, errSFTPNotFolder)
	}
	if got := sftpPublishRead(t, conn, "/elsewhere/keep.md"); got != "kept" {
		t.Fatalf("keep.md = %q", got)
	}
}

func TestSFTPPublishEndsAtAClosedSource(t *testing.T) {
	src, _, _ := sftpPublishSource(t, nil)
	out := sftpPublishLocal(t, map[string]string{"results/run/a.md": "A", "results/run/b.md": "B", "results/run/c.md": "C"}, "")
	must(t, src.Close(context.Background()))
	err := src.Publish(context.Background(), out)
	if !errors.Is(err, errSFTPPoolClosed) {
		t.Fatalf("error = %v, want %v", err, errSFTPPoolClosed)
	}
	if n := strings.Count(err.Error(), "is closed"); n != 1 {
		t.Fatalf("the closed source is named %d times in %q, want once: the rest is not tried", n, err)
	}
}

func TestSFTPPublishEndsWithACanceledContext(t *testing.T) {
	src, conn, _ := sftpPublishSource(t, nil)
	out := sftpPublishLocal(t, map[string]string{"results/run/a.md": "A"}, "")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := src.Publish(ctx, out); err == nil {
		t.Fatal("a canceled copy succeeded")
	}
	sftpPublishMissing(t, conn, "/answers/results/run/a.md")
}

// A refusal of the server with the password in its text must not reach the error.
func TestSFTPPublishHidesThePassword(t *testing.T) {
	password := sftpTestPassword(t)
	public, _ := sftpTestKey(t)
	server := startSFTPTestServer(t, public)
	server.SetPassword(password)
	server.SetRefusal("no session for " + password)
	server.RefuseSessionFrom.Store(1)
	host, port, err := net.SplitHostPort(server.Address)
	must(t, err)
	number, err := strconv.Atoi(port)
	must(t, err)
	config := sourceConfig{ID: "drop", Kind: "sftp", Name: "Drop", Enabled: true, Snapshot: "move", Timeout: 5 * time.Second, Fields: map[string]any{
		"host": host, "port": number, "user": "night", "path": "/prompts", "auth": "password", "password": password, "key_file": "", "key_env": "", "outputs": "/answers",
		"host_key": strings.TrimSpace(string(ssh.MarshalAuthorizedKey(server.HostKey))),
	}}
	opened, err := openSFTPSource(config, sourceEnv{})
	must(t, err)
	src := sftpTestEnds(t, opened.(*sftpSource))
	out := sftpPublishLocal(t, map[string]string{"results/run/a.md": "A"}, "results/run/")
	err = src.Publish(context.Background(), out)
	if err == nil {
		t.Fatal("a copy to a server that opens no session succeeded")
	}
	if strings.Contains(err.Error(), password) || strings.Contains(strings.Join(strings.Fields(sftpDetail(err)), " "), password) {
		t.Fatalf("the error holds the password: %v", err)
	}
}

func TestSFTPPublishRefusesAnAlias(t *testing.T) {
	src, conn, server := sftpPublishSource(t, func(config *sourceConfig) { config.Fields["outputs"] = "/alias" })
	sftpProbeResolve(server, map[string]string{"/alias": "/prompts"})
	must(t, conn.Mkdir("/prompts"))
	must(t, conn.Mkdir("/alias"))
	out := sftpPublishLocal(t, map[string]string{"results/run/a.md": "A"}, "")
	err := src.Publish(context.Background(), out)
	if err == nil || !strings.Contains(err.Error(), "same place") {
		t.Fatalf("error = %v, want the alias refused", err)
	}
	sftpPublishMissing(t, conn, "/prompts/results/run/a.md", "/alias/results/run/a.md")
}

func TestSFTPPublishMakesTheLastElementOfTheAnswersFolderOnly(t *testing.T) {
	src, conn, _ := sftpPublishSource(t, func(config *sourceConfig) { config.Fields["outputs"] = "/missing/deep/answers" })
	out := sftpPublishLocal(t, map[string]string{"results/run/a.md": "A"}, "")
	if err := src.Publish(context.Background(), out); err == nil {
		t.Fatal("two missing elements were made")
	}
	sftpPublishMissing(t, conn, "/missing")
	must(t, conn.Mkdir("/missing"))
	must(t, conn.Mkdir("/missing/deep"))
	must(t, src.Publish(context.Background(), out))
	if got := sftpPublishRead(t, conn, "/missing/deep/answers/results/run/a.md"); got != "A" {
		t.Fatalf("a.md = %q", got)
	}
}

func TestSFTPPublishStopsOnlyForAnEndOfTheConnection(t *testing.T) {
	for _, stops := range []error{
		errSFTPPoolClosed, errSFTPLate, errSFTPTooMuch, errSFTPUncertain, errSFTPSessionLimit, errSFTPHostKey, sftp.ErrSSHFxConnectionLost,
		io.EOF, io.ErrUnexpectedEOF, net.ErrClosed, context.Canceled, context.DeadlineExceeded, &sftpConnectError{step: sftpStepSignIn, err: errors.New("x")},
	} {
		if !sftpPublishStops(fmt.Errorf("file: %w", stops)) {
			t.Errorf("%v does not stop the copy", stops)
		}
	}
	for _, goes := range []error{fs.ErrExist, fs.ErrPermission, errSFTPNotFolder, errSFTPShortWrite, errors.New("a folder")} {
		if sftpPublishStops(fmt.Errorf("file: %w", goes)) {
			t.Errorf("%v stops the copy", goes)
		}
	}
}
