package main

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
)

func sftpTestConn(t *testing.T) *sftpConn {
	t.Helper()
	public, private := sftpTestKey(t)
	server := startSFTPTestServer(t, public)
	conn, err := sftpConnect(context.Background(), sftpTestTarget(server, sftpTestKeyFile(t, private)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func sftpTestPut(t *testing.T, conn *sftpConn, name, body string) {
	t.Helper()
	file, err := conn.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.Write([]byte(body)); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
}

func sftpTestNames(t *testing.T, conn *sftpConn, dir string) string {
	t.Helper()
	infos, err := conn.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(infos))
	for _, info := range infos {
		names = append(names, info.Name())
	}
	return strings.Join(names, " ")
}

func TestSFTPListAndReadTakeOnlyRegularFilesOfTheFolder(t *testing.T) {
	conn := sftpTestConn(t)
	ctx := context.Background()
	for _, dir := range []string{"/prompts", "/prompts/folder.md"} {
		if err := conn.Mkdir(dir); err != nil {
			t.Fatal(err)
		}
	}
	sftpTestPut(t, conn, "/secret.md", "outside the folder")
	sftpTestPut(t, conn, "/prompts/b.md", "second")
	sftpTestPut(t, conn, "/prompts/a.md", "first prompt")
	sftpTestPut(t, conn, "/prompts/notes.txt", "no prompt")
	sftpTestPut(t, conn, "/prompts/.hidden.md", "hidden")
	if err := conn.Symlink("/secret.md", "/prompts/link.md"); err != nil {
		t.Fatal(err)
	}

	entries, err := sftpList(ctx, conn, "/prompts")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 || entries[0].Name != "a.md" || entries[1].Name != "b.md" || entries[0].Size != int64(len("first prompt")) {
		t.Fatalf("entries = %+v, want a.md and b.md", entries)
	}

	body, entry, err := sftpRead(ctx, conn, "/prompts", "a.md", sftpMaxPromptBytes)
	if err != nil || string(body) != "first prompt" || entry.Name != "a.md" || entry.Digest != digest(body) {
		t.Fatalf("read a.md = %q, %+v, %v", body, entry, err)
	}
	if _, _, err := sftpRead(ctx, conn, "/prompts", "link.md", sftpMaxPromptBytes); err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Fatalf("a link was read or failed otherwise: %v", err)
	}
	if _, _, err := sftpRead(ctx, conn, "/prompts", "folder.md", sftpMaxPromptBytes); err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Fatalf("a folder was read or failed otherwise: %v", err)
	}
	for _, name := range []string{"../secret.md", "/secret.md", "..", ""} {
		var wrong wrongInput
		if body, _, err := sftpRead(ctx, conn, "/prompts", name, sftpMaxPromptBytes); !errors.As(err, &wrong) {
			t.Fatalf("%q: read %q, error %v, want a wrong input", name, body, err)
		}
	}
	if _, _, err := sftpRead(ctx, conn, "/prompts", "missing.md", sftpMaxPromptBytes); !errors.Is(err, errPromptGone) {
		t.Fatalf("a missing prompt: %v", err)
	}
	if _, _, err := sftpRead(ctx, conn, "/prompts", "a.md", int64(len("first prompt"))-1); err == nil || !strings.Contains(err.Error(), "is larger than") {
		t.Fatalf("a file over the limit: %v", err)
	}
	if body, _, err := sftpRead(ctx, conn, "/prompts", "a.md", int64(len("first prompt"))); err != nil || string(body) != "first prompt" {
		t.Fatalf("a file of exactly the limit: %q, %v", body, err)
	}
}

func TestSFTPWriteGoesThroughATemporaryNameAndNeverOnReadOnly(t *testing.T) {
	conn := sftpTestConn(t)
	ctx := context.Background()
	if err := conn.MkdirAll("/prompts/answers"); err != nil {
		t.Fatal(err)
	}
	if err := sftpWriteFile(ctx, conn, true, "/prompts/answers", "run.md", strings.NewReader("no")); !errors.Is(err, errSFTPReadOnly) {
		t.Fatalf("a read-only write: %v", err)
	}
	if names := sftpTestNames(t, conn, "/prompts/answers"); names != "" {
		t.Fatalf("a read-only source wrote: %s", names)
	}
	for _, body := range []string{"the answer", "the second answer"} {
		if err := sftpWriteFile(ctx, conn, false, "/prompts/answers", "run.md", strings.NewReader(body)); err != nil {
			t.Fatal(err)
		}
		file, err := conn.Open("/prompts/answers/run.md")
		if err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(file)
		if err != nil || string(got) != body {
			t.Fatalf("on the server: %q, %v; want %q", got, err, body)
		}
		if err := file.Close(); err != nil {
			t.Fatal(err)
		}
		if names := sftpTestNames(t, conn, "/prompts/answers"); names != "run.md" {
			t.Fatalf("the folder has %q, want only run.md", names)
		}
	}
	var wrong wrongInput
	if err := sftpWriteFile(ctx, conn, false, "/prompts/answers", "../a.md", strings.NewReader("x")); !errors.As(err, &wrong) {
		t.Fatalf("a name that leaves the folder: %v", err)
	}
	if names := sftpTestNames(t, conn, "/prompts"); names != "answers" {
		t.Fatalf("the folder above has %q, want only answers", names)
	}
}
