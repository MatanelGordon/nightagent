package main

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"os"
	"runtime"
	"strings"
	syncatomic "sync/atomic"
	"testing"
	"time"

	"github.com/pkg/sftp"
)

// sftpHostileLister makes the test server hostile for three folders: /endless
// has a listing that never stops, every question about /hang gets no answer
// until the test ends, and every question about /long fails with a long text.
type sftpHostileLister struct {
	inner   sftp.FileLister
	release chan struct{}
	listed  *syncatomic.Int64
}

func (l sftpHostileLister) Filelist(request *sftp.Request) (sftp.ListerAt, error) {
	switch {
	case strings.HasPrefix(request.Filepath, "/hang"):
		<-l.release
		return nil, os.ErrNotExist
	case request.Filepath == "/endless" && request.Method == "List":
		return sftpEndless{l.listed}, nil
	case strings.HasPrefix(request.Filepath, "/long"):
		return nil, errSFTPTestLong
	}
	return l.inner.Filelist(request)
}

func (l sftpHostileLister) Lstat(request *sftp.Request) (sftp.ListerAt, error) {
	if strings.HasPrefix(request.Filepath, "/hang") {
		<-l.release
		return nil, os.ErrNotExist
	}
	if strings.HasPrefix(request.Filepath, "/long") {
		return nil, errSFTPTestLong
	}
	return l.inner.(sftp.LstatFileLister).Lstat(request)
}

// errSFTPTestLong is what the hostile server answers about /long: a failure
// whose text is 250 KiB, close to the largest packet the client accepts.
var errSFTPTestLong = errors.New(strings.Repeat("long ", 50<<10))

// TestSFTPLongServerErrorIsCut: a server can make the text of each failure
// 250 KiB long. The waiting list keeps one error per file, and last_error and
// the log take it too, so what leaves the source is cut to a few hundred bytes.
func TestSFTPLongServerErrorIsCut(t *testing.T) {
	server, keyFile, _ := startHostileSFTPServer(t)
	src := sftpTestSource(t, server, keyFile, "/long", 5*time.Second)
	short := func(what string, err error) {
		t.Helper()
		if err == nil {
			t.Fatalf("%s worked", what)
		}
		if size := len(err.Error()); size > sftpDetailLimit+len("…") {
			t.Fatalf("the error of %s is %d bytes long", what, size)
		}
		if !strings.Contains(err.Error(), "long long") {
			t.Fatalf("the error of %s is not the one of the server: %v", what, err)
		}
	}
	_, err := src.List(context.Background())
	short("List", err)
	_, _, err = src.Read(context.Background(), sourceEntry{Name: "a.md"})
	short("Read", err)
	sftpTestLeft(t, server, src)
}

type sftpEndless struct{ listed *syncatomic.Int64 }

func (e sftpEndless) ListAt(to []os.FileInfo, _ int64) (int, error) {
	for i := range to {
		to[i] = sftpEndlessEntry{}
	}
	e.listed.Add(int64(len(to)))
	return len(to), nil
}

type sftpEndlessEntry struct{}

func (sftpEndlessEntry) Name() string       { return "prompt.md" }
func (sftpEndlessEntry) Size() int64        { return 1 }
func (sftpEndlessEntry) Mode() os.FileMode  { return 0644 }
func (sftpEndlessEntry) ModTime() time.Time { return time.Unix(1, 0) }
func (sftpEndlessEntry) IsDir() bool        { return false }
func (sftpEndlessEntry) Sys() any           { return nil }

// startHostileSFTPServer is the test server with the two hostile folders.
func startHostileSFTPServer(t *testing.T) (*sftpTestServer, string, *syncatomic.Int64) {
	t.Helper()
	public, private := sftpTestKey(t)
	server := startSFTPTestServer(t, public)
	hostile := sftpHostileLister{inner: server.handlers.FileList, release: make(chan struct{}), listed: &syncatomic.Int64{}}
	server.handlers.FileList = hostile
	t.Cleanup(func() { close(hostile.release) }) // before the server waits for its handlers
	return server, sftpTestKeyFile(t, private), hostile.listed
}

// sftpTestClosed waits until the server has no connection left.
func sftpTestClosed(t *testing.T, server *sftpTestServer) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for server.Open.Load() != 0 {
		if time.Now().After(deadline) {
			t.Fatalf("%d connections are still open", server.Open.Load())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestSFTPEndlessListingIsCut: a listing that never ends is stopped while it
// is read, by the bytes it may have, and the connection closes.
func TestSFTPEndlessListingIsCut(t *testing.T) {
	server, keyFile, listed := startHostileSFTPServer(t)
	src := sftpTestSource(t, server, keyFile, "/endless", 30*time.Second)
	started := time.Now()
	entries, err := src.List(context.Background())
	if err == nil || !strings.Contains(err.Error(), "its listing is larger than") {
		t.Fatalf("List = %d entries, %v; want the listing refused", len(entries), err)
	}
	if took := time.Since(started); took > 10*time.Second {
		t.Fatalf("the listing took %s: it was not cut by its size", took)
	}
	sftpTestLeft(t, server, src)
	// Every entry takes some 80 bytes, so the limit of 4 MiB is far below this.
	if sent := listed.Load(); sent > 40*sftpMaxEntries {
		t.Fatalf("the server could send %d entries before the listing was cut", sent)
	}
}

// TestSFTPSilentAfterSignInEndsWithTheTimeout: a server that signs in and then
// answers nothing holds no operation for longer than the timeout, also when
// the caller gave no deadline, and no connection is left.
func TestSFTPSilentAfterSignInEndsWithTheTimeout(t *testing.T) {
	server, keyFile, _ := startHostileSFTPServer(t)
	src := sftpTestSource(t, server, keyFile, "/hang", time.Second)
	ended := func(what string, started time.Time) {
		t.Helper()
		if took := time.Since(started); took > 5*time.Second {
			t.Fatalf("%s took %s", what, took)
		}
		// A source that keeps its connections is closed before they are
		// counted, and the next operation takes a new one.
		sftpTestLeft(t, server, src)
		src = sftpTestSource(t, server, keyFile, "/hang", time.Second)
	}

	started := time.Now()
	if _, err := src.List(context.Background()); !errors.Is(err, errSFTPLate) {
		t.Fatalf("List: %v, want the timeout", err)
	}
	ended("List", started)

	started = time.Now()
	if _, _, err := src.Read(context.Background(), sourceEntry{Name: "a.md"}); !errors.Is(err, errSFTPLate) {
		t.Fatalf("Read: %v, want the timeout", err)
	}
	ended("Read", started)

	started = time.Now()
	health := src.Check(context.Background())
	if got := sftpTestChecks(health); got != "connect ok, host key ok, sign in ok, folder failed" || health.OK {
		t.Fatalf("checks = %q, ok = %v", got, health.OK)
	}
	if detail := health.Checks[3].Detail; !strings.Contains(detail, errSFTPLate.Error()) {
		t.Fatalf("the folder check says %q", detail)
	}
	ended("Check", started)
}

// TestSFTPCheckLeavesNothing: after Check, List and Read no connection and no
// goroutine is left, once a source that keeps its connections is closed.
func TestSFTPCheckLeavesNothing(t *testing.T) {
	public, private := sftpTestKey(t)
	server := startSFTPTestServer(t, public)
	keyFile := sftpTestKeyFile(t, private)
	setup, err := sftpConnect(context.Background(), sftpTestTarget(server, keyFile))
	must(t, err)
	must(t, setup.Mkdir("/prompts"))
	sftpTestPut(t, setup, "/prompts/a.md", "first")
	must(t, setup.Close())
	sftpTestClosed(t, server)

	use := func() {
		src := sftpTestSource(t, server, keyFile, "/prompts", 5*time.Second)
		defer sftpTestLeft(t, server, src)
		if health := src.Check(context.Background()); !health.OK || len(health.Warnings) != 0 {
			t.Fatalf("Check = %+v", health)
		}
		entries, err := src.List(context.Background())
		if err != nil || len(entries) != 1 {
			t.Fatalf("List = %+v, %v", entries, err)
		}
		if body, _, err := src.Read(context.Background(), entries[0]); err != nil || string(body) != "first" {
			t.Fatalf("Read = %q, %v", body, err)
		}
	}
	use() // what starts once, such as a resolver, is there before the count
	sftpTestClosed(t, server)
	before := runtime.NumGoroutine()
	for range 5 {
		use()
	}
	sftpTestClosed(t, server)
	deadline := time.Now().Add(5 * time.Second)
	for runtime.NumGoroutine() > before {
		if time.Now().After(deadline) {
			t.Fatalf("%d goroutines before, %d after", before, runtime.NumGoroutine())
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// startDisconnectingServer answers every connection with the SSH greeting and
// then a disconnect whose text is chosen by the test, before any key is shown.
func startDisconnectingServer(t *testing.T, message string) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	must(t, err)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			// SSH_MSG_DISCONNECT: the type, a reason, the text and an empty language tag.
			payload := []byte{1, 0, 0, 0, 2}
			payload = binary.BigEndian.AppendUint32(payload, uint32(len(message)))
			payload = append(payload, message...)
			payload = append(payload, 0, 0, 0, 0)
			padding := 8 - (5+len(payload))%8
			if padding < 4 {
				padding += 8
			}
			packet := binary.BigEndian.AppendUint32(nil, uint32(1+len(payload)+padding))
			packet = append(packet, byte(padding))
			packet = append(packet, payload...)
			packet = append(packet, make([]byte, padding)...)
			_, _ = conn.Write(append([]byte("SSH-2.0-test\r\n"), packet...))
			_, _ = io.Copy(io.Discard, bufio.NewReader(conn)) // until the client leaves
			_ = conn.Close()
		}
	}()
	t.Cleanup(func() {
		_ = listener.Close()
		<-done
	})
	return listener.Addr().String()
}

// TestSFTPHostKeyCheckIgnoresWhatTheServerSays: "host key" passes only when
// NightAgent compared the key. A text from the server that reads like a failed
// sign in does not make it pass.
func TestSFTPHostKeyCheckIgnoresWhatTheServerSays(t *testing.T) {
	host, private := sftpTestKey(t)
	for _, message := range []string{"unable to authenticate", "ssh: unable to authenticate, the server did not start SFTP", "sign in failed"} {
		target := sftpTarget{ID: "drop", Address: startDisconnectingServer(t, message), User: "night", HostKey: host, KeyFile: sftpTestKeyFile(t, private), Timeout: 5 * time.Second}
		health := sftpCheck(context.Background(), target, "/prompts")
		if got := sftpTestChecks(health); got != "connect ok, host key failed" || health.OK {
			t.Fatalf("%q: checks = %q, want the host key check to fail", message, got)
		}
		// An error without a step, whatever it says, passes no check at all.
		for _, check := range sftpFailedChecks(errors.New(message), 0) {
			if check.OK {
				t.Fatalf("%q: the check %q passed by the text of an error", message, check.Name)
			}
		}
	}
}

// TestSFTPAccountWithoutSFTP: a server that lets the key in and refuses the
// sftp subsystem fails the check "sign in", and the folder is not blamed.
func TestSFTPAccountWithoutSFTP(t *testing.T) {
	public, private := sftpTestKey(t)
	server := startSFTPTestServer(t, public)
	server.NoSFTP.Store(true)
	src := sftpTestSource(t, server, sftpTestKeyFile(t, private), "/prompts", 5*time.Second)
	health := src.Check(context.Background())
	if got := sftpTestChecks(health); got != "connect ok, host key ok, sign in failed" || health.OK {
		t.Fatalf("checks = %q, ok = %v", got, health.OK)
	}
	if detail := health.Checks[2].Detail; !strings.Contains(detail, "the server did not start SFTP") {
		t.Fatalf("the sign in check says %q", detail)
	}
	if _, err := src.List(context.Background()); err == nil {
		t.Fatal("a listing worked without SFTP")
	}
	sftpTestLeft(t, server, src)
}
