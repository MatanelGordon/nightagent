package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// sftpContractSource is an SFTP source on a test server with b.md and a.md in
// its folder, a folder and a link beside them, and a file outside.
func sftpContractSource(t *testing.T) (*sftpSource, func(do func(*sftpConn))) {
	t.Helper()
	public, private := sftpTestKey(t)
	server := startSFTPTestServer(t, public)
	keyFile := sftpTestKeyFile(t, private)
	onServer := func(do func(*sftpConn)) {
		t.Helper()
		conn, err := sftpConnect(context.Background(), sftpTestTarget(server, keyFile))
		must(t, err)
		do(conn)
		must(t, conn.Close())
	}
	onServer(func(conn *sftpConn) {
		must(t, conn.MkdirAll("/prompts/folder.md"))
		sftpTestPut(t, conn, "/outside.md", "outside the folder")
		sftpTestPut(t, conn, "/prompts/b.md", "second")
		sftpTestPut(t, conn, "/prompts/a.md", "first")
		must(t, conn.Symlink("/outside.md", "/prompts/link.md"))
	})
	return sftpTestSource(t, server, keyFile, "/prompts", 5*time.Second), onServer
}

// runReadOnlySourceContract is the contract of a source that only reads: it
// lists and reads as every source does, a start takes every prompt and leaves
// it where it is, and nothing is ever written to the server.
func runReadOnlySourceContract(t *testing.T, src *sftpSource, onServer func(do func(*sftpConn))) {
	t.Helper()
	ctx := context.Background()
	names := func() (all string) {
		onServer(func(conn *sftpConn) { all = sftpTestNames(t, conn, "/prompts") + " | " + sftpTestNames(t, conn, "/") })
		return all
	}
	before := names()

	entries, err := src.List(ctx)
	must(t, err)
	if len(entries) != 2 || entries[0].Name != "a.md" || entries[1].Name != "b.md" {
		t.Fatalf("List = %+v", entries)
	}
	raw, current, err := src.Read(ctx, entries[0])
	must(t, err)
	if string(raw) != "first" || current.Digest != digest(raw) || current.Size != int64(len(raw)) || current.Version == "" {
		t.Fatalf("Read = %q, %+v", raw, current)
	}
	onServer(func(conn *sftpConn) {
		must(t, conn.Remove("/prompts/a.md"))
		sftpTestPut(t, conn, "/prompts/a.md", "changed")
	})
	raw, current, err = src.Read(ctx, entries[0])
	must(t, err)
	if string(raw) != "changed" || current.Digest != digest(raw) {
		t.Fatalf("changed Read = %q, %+v", raw, current)
	}
	for _, name := range []string{"link.md", "folder.md"} {
		if body, _, err := src.Read(ctx, sourceEntry{Name: name}); err == nil || !strings.Contains(err.Error(), "not a regular file") {
			t.Fatalf("Read of %s = %q, %v", name, body, err)
		}
	}
	for _, name := range []string{"../outside.md", "/outside.md", "..", "", ".hidden.md", "a/b.md"} {
		var wrong wrongInput
		if body, _, err := src.Read(ctx, sourceEntry{Name: name}); !errors.As(err, &wrong) {
			t.Fatalf("Read of %q = %q, %v; want a wrong input", name, body, err)
		}
	}
	if _, _, err := src.Read(ctx, sourceEntry{Name: "missing.md"}); !errors.Is(err, errPromptGone) {
		t.Fatalf("a missing prompt: %v", err)
	}

	// A start takes every prompt, and the prompts stay where they are.
	lease, err := src.Begin(ctx, sourceStart{Token: "night", Instance: "one"})
	must(t, err)
	if lost, err := src.Claim(ctx, lease, entries); err != nil || len(lost) != 0 {
		t.Fatalf("Claim lost %+v, %v", lost, err)
	}
	if left := src.Finish(ctx, lease, true, entries); len(left) != 0 {
		t.Fatalf("Finish left %+v", left)
	}

	// Nothing writes.
	local := filepath.Join(t.TempDir(), "answer.md")
	must(t, os.WriteFile(local, []byte("the answer"), 0600))
	writes := map[string]error{
		"Put":         src.Put(ctx, "new.md", []byte("new"), true),
		"Remove":      src.Remove(ctx, "a.md"),
		"PutFile":     src.PutFile(ctx, "a.md", "data.txt", strings.NewReader("x"), 10),
		"RemoveFiles": src.RemoveFiles(ctx, "a.md", "data.txt"),
		"MoveFiles":   src.MoveFiles(ctx, "a.md", "c.md"),
	}
	for name, err := range writes {
		if !errors.Is(err, errSFTPReadOnly) {
			t.Errorf("%s = %v, want the read-only error", name, err)
		}
	}
	must(t, src.Publish(ctx, outputSet{Run: "run", Step: "a", Files: []outputFile{{Rel: "answer.md", Path: local}}}))
	if src.HasFiles("a.md") {
		t.Error("a prompt has files")
	}
	if manifest, err := src.CopyFiles(ctx, "a.md", filepath.Join(t.TempDir(), "files"), filesLimits{}); manifest != nil || err != nil {
		t.Errorf("CopyFiles = %+v, %v", manifest, err)
	}
	if after := names(); after != before {
		t.Fatalf("the server has %q, before it had %q", after, before)
	}
}
