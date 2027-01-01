package main

import (
	"context"
	"errors"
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

	entries, err := sftpList(conn, "/prompts")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 || entries[0].Name != "a.md" || entries[1].Name != "b.md" || entries[0].Size != int64(len("first prompt")) {
		t.Fatalf("entries = %+v, want a.md and b.md", entries)
	}

	body, entry, err := sftpRead(conn, "/prompts", "a.md", sftpMaxPromptBytes)
	if err != nil || string(body) != "first prompt" || entry.Name != "a.md" || entry.Digest != digest(body) {
		t.Fatalf("read a.md = %q, %+v, %v", body, entry, err)
	}
	if _, _, err := sftpRead(conn, "/prompts", "link.md", sftpMaxPromptBytes); err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Fatalf("a link was read or failed otherwise: %v", err)
	}
	if _, _, err := sftpRead(conn, "/prompts", "folder.md", sftpMaxPromptBytes); err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Fatalf("a folder was read or failed otherwise: %v", err)
	}
	for _, name := range []string{"../secret.md", "/secret.md", "..", ""} {
		var wrong wrongInput
		if body, _, err := sftpRead(conn, "/prompts", name, sftpMaxPromptBytes); !errors.As(err, &wrong) {
			t.Fatalf("%q: read %q, error %v, want a wrong input", name, body, err)
		}
	}
	if _, _, err := sftpRead(conn, "/prompts", "missing.md", sftpMaxPromptBytes); !errors.Is(err, errPromptGone) {
		t.Fatalf("a missing prompt: %v", err)
	}
	if _, _, err := sftpRead(conn, "/prompts", "a.md", int64(len("first prompt"))-1); err == nil || !strings.Contains(err.Error(), "is larger than") {
		t.Fatalf("a file over the limit: %v", err)
	}
	if body, _, err := sftpRead(conn, "/prompts", "a.md", int64(len("first prompt"))); err != nil || string(body) != "first prompt" {
		t.Fatalf("a file of exactly the limit: %q, %v", body, err)
	}
}
