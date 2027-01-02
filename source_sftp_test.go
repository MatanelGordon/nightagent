package main

import (
	"bytes"
	"context"
	"encoding/pem"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"crypto/ed25519"
	"crypto/rand"

	"golang.org/x/crypto/ssh"
)

func sftpTestTarget(server *sftpTestServer, keyFile string) sftpTarget {
	return sftpTarget{ID: "drop", Address: server.Address, User: "night", HostKey: server.HostKey, KeyFile: keyFile, Timeout: 5 * time.Second}
}

func TestSFTPConnectUsesOnlyTheSubsystem(t *testing.T) {
	public, private := sftpTestKey(t)
	server := startSFTPTestServer(t, public)
	conn, err := sftpConnect(context.Background(), sftpTestTarget(server, sftpTestKeyFile(t, private)))
	if err != nil {
		t.Fatal(err)
	}
	file, err := conn.Create("/first.md")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = file.Write([]byte("hello")); err != nil {
		t.Fatal(err)
	}
	if err = file.Close(); err != nil {
		t.Fatal(err)
	}
	if err = conn.Close(); err != nil {
		t.Fatal(err)
	}
	again, err := sftpConnect(context.Background(), sftpTestTarget(server, sftpTestKeyFile(t, private)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = again.Close() })
	stored, err := again.Open("/first.md")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = stored.Close() })
	content, err := io.ReadAll(stored)
	if err != nil || string(content) != "hello" {
		t.Fatalf("content = %q, %v", content, err)
	}
	if other := server.NotSFTP.Load(); other != 0 {
		t.Fatalf("the client asked for %d things other than the sftp subsystem", other)
	}
}

func TestSFTPWrongHostKeyFailsBeforeSignIn(t *testing.T) {
	public, private := sftpTestKey(t)
	server := startSFTPTestServer(t, public)
	other, _ := sftpTestKey(t)
	target := sftpTestTarget(server, sftpTestKeyFile(t, private))
	target.HostKey = other
	_, err := sftpConnect(context.Background(), target)
	if !errors.Is(err, errSFTPHostKey) || !strings.Contains(err.Error(), "sources.drop.host_key") {
		t.Fatalf("error = %v, want the host key error of sources.drop.host_key", err)
	}
	if offers := server.SignIns.Load(); offers != 0 {
		t.Fatalf("the client offered its key %d times to a server with another host key", offers)
	}
}

func TestSFTPUnknownClientKeyIsRefused(t *testing.T) {
	allowed, _ := sftpTestKey(t)
	_, private := sftpTestKey(t)
	server := startSFTPTestServer(t, allowed)
	_, err := sftpConnect(context.Background(), sftpTestTarget(server, sftpTestKeyFile(t, private)))
	if err == nil || errors.Is(err, errSFTPHostKey) || !strings.Contains(err.Error(), "sign in failed") {
		t.Fatalf("error = %v, want a sign in failure", err)
	}
}

func TestSFTPKeyFromEnvironment(t *testing.T) {
	public, private := sftpTestKey(t)
	server := startSFTPTestServer(t, public)
	t.Setenv("NIGHTAGENT_TEST_SFTP_KEY", string(private))
	target := sftpTestTarget(server, "")
	target.KeyEnv = "NIGHTAGENT_TEST_SFTP_KEY"
	conn, err := sftpConnect(context.Background(), target)
	if err != nil {
		t.Fatal(err)
	}
	if err = conn.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestSFTPKeyErrorsNameTheFieldAndNeverTheKey(t *testing.T) {
	_, private := sftpTestKey(t)
	_, lockedKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	lockedBlock, err := ssh.MarshalPrivateKeyWithPassphrase(lockedKey, "", []byte("throwaway"))
	if err != nil {
		t.Fatal(err)
	}
	locked := pem.EncodeToMemory(lockedBlock)
	broken := bytes.Replace(private, []byte("AAAA"), []byte("!!!!"), 1)
	t.Setenv("NIGHTAGENT_TEST_SFTP_BROKEN", string(broken))
	var secrets []string
	for _, key := range [][]byte{private, locked, broken} {
		secrets = append(secrets, sftpTestSecrets(t, key)...)
	}
	fifo := filepath.Join(t.TempDir(), "pipe")
	must(t, syscall.Mkfifo(fifo, 0600))
	link := filepath.Join(t.TempDir(), "link")
	must(t, os.Symlink(fifo, link))
	cases := []struct {
		name, file, env, want string
		reason                error
	}{
		{"both", sftpTestKeyFile(t, private), "NIGHTAGENT_TEST_SFTP_BROKEN", "sources.drop.key_file and key_env cannot both be set", nil},
		{"neither", "", "", "sources.drop.key_file or key_env must be set", nil},
		{"a named pipe", fifo, "", "sources.drop.key_file", errSFTPKeyRead},
		{"a link to a named pipe", link, "", "sources.drop.key_file", errSFTPKeyRead},
		{"a relative path", "key", "", "sources.drop.key_file must be a full path", nil},
		{"missing file", sftpTestKeyFile(t, private) + "-absent", "", "sources.drop.key_file", errSFTPKeyRead},
		{"a folder", t.TempDir(), "", "sources.drop.key_file", errSFTPKeyRead},
		{"too large", sftpTestKeyFile(t, bytes.Repeat(private, 1+sftpKeyFileLimit/len(private))), "", "sources.drop.key_file", errSFTPKeyLarge},
		{"encrypted", sftpTestKeyFile(t, locked), "", "sources.drop.key_file", errSFTPPassphrase},
		{"broken file", sftpTestKeyFile(t, broken), "", "sources.drop.key_file", errSFTPKeyInvalid},
		{"broken variable", "", "NIGHTAGENT_TEST_SFTP_BROKEN", "sources.drop.key_env", errSFTPKeyInvalid},
		{"unset variable", "", "NIGHTAGENT_TEST_SFTP_UNSET", "sources.drop.key_env", errSFTPKeyUnset},
		{"bad variable name", "", "lower-case", "sources.drop.key_env must match", nil},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			// A named pipe without a writer would hold an open that waits.
			type result struct{ err error }
			done := make(chan result, 1)
			go func() {
				_, err := sftpSigner("drop", test.file, test.env)
				done <- result{err}
			}()
			var err error
			select {
			case got := <-done:
				err = got.err
			case <-time.After(5 * time.Second):
				t.Fatal("reading the key did not end")
			}
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("error = %v, want %q", err, test.want)
			}
			if test.reason != nil && !errors.Is(err, test.reason) {
				t.Fatalf("error = %v, want %v", err, test.reason)
			}
			sftpTestNoKey(t, "the error", err.Error(), secrets)
		})
	}
}

func TestSFTPHostKeyLine(t *testing.T) {
	public, _ := sftpTestKey(t)
	line := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(public)))
	parsed, err := sftpHostKey("drop", line)
	if err != nil || !bytes.Equal(parsed.Marshal(), public.Marshal()) {
		t.Fatalf("parsed = %v, %v", parsed, err)
	}
	if algorithms := sftpHostKeyAlgorithms(parsed); len(algorithms) != 1 || algorithms[0] != ssh.KeyAlgoED25519 {
		t.Fatalf("algorithms = %v", algorithms)
	}
	for _, bad := range []string{"", "not a key", line + "\n" + line} {
		if _, err = sftpHostKey("drop", bad); err == nil || !strings.Contains(err.Error(), "sources.drop.host_key") {
			t.Fatalf("host key %q: error = %v", bad, err)
		}
	}
}

func TestSFTPSilentServerEndsWithTheTimeout(t *testing.T) {
	_, private := sftpTestKey(t)
	host, _ := sftpTestKey(t)
	target := sftpTarget{ID: "drop", Address: startSilentServer(t), User: "night", HostKey: host, KeyFile: sftpTestKeyFile(t, private), Timeout: 300 * time.Millisecond}
	started := time.Now()
	_, err := sftpConnect(context.Background(), target)
	if err == nil || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("error = %v, want the deadline", err)
	}
	if took := time.Since(started); took > 5*time.Second {
		t.Fatalf("the connection attempt took %s", took)
	}
}

func TestSFTPConnectionClosesWhenTheContextEnds(t *testing.T) {
	public, private := sftpTestKey(t)
	server := startSFTPTestServer(t, public)
	ctx, cancel := context.WithCancel(context.Background())
	conn, err := sftpConnect(ctx, sftpTestTarget(server, sftpTestKeyFile(t, private)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	cancel()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err = conn.ReadDir("/"); err != nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the connection still works after its context ended")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
