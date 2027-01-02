package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

// sftpTestTogether runs that many calls at the same time. It returns the
// error of each, nil for a call that worked, and how long all of them took.
func sftpTestTogether(calls int, do func(number int) error) ([]error, time.Duration) {
	started := time.Now()
	failed := make([]error, calls)
	var group sync.WaitGroup
	for number := range calls {
		group.Add(1)
		go func() {
			defer group.Done()
			failed[number] = do(number)
		}()
	}
	group.Wait()
	return failed, time.Since(started)
}

// TestSFTPHostileMorePasswordIsNotSentToAnotherHostKey: a source that signs in
// with a password, and whose server shows another host key, never offers the
// password there: not the source that worked before, and not a new one.
func TestSFTPHostileMorePasswordIsNotSentToAnotherHostKey(t *testing.T) {
	password := sftpTestPassword(t)
	server := startSFTPTestServer(t, nil)
	server.SetPassword(password)
	used := sftpTestPasswordSource(t, server, password, "/", 5*time.Second)
	if _, err := used.List(context.Background()); err != nil {
		t.Fatalf("the listing with the saved host key: %v", err)
	}
	sftpTestGone(t, server)
	server.NewHostKeyAfter.Store(server.Connects.Load())
	passwords, signIns := server.Passwords.Load(), server.SignIns.Load()
	if passwords == 0 {
		t.Fatal("the first listing offered no password, so the case proves nothing")
	}

	calls := map[string]func(*sftpSource) error{
		"List": func(src *sftpSource) error {
			_, err := src.List(context.Background())
			return err
		},
		"Read": func(src *sftpSource) error {
			_, _, err := src.Read(context.Background(), sourceEntry{Name: "a.md"})
			return err
		},
	}
	texts := []string{}
	// The source that worked before connects again and meets the other key.
	for what, do := range calls {
		started := time.Now()
		err := do(used)
		if err == nil {
			t.Fatalf("%s worked at a server with another host key", what)
		}
		if took := time.Since(started); took > used.target.Timeout+2*time.Second {
			t.Fatalf("%s took %s", what, took)
		}
		sftpTestShort(t, what, err.Error())
		texts = append(texts, fmt.Sprintf("%v %+v %#v", err, err, err))
	}
	state := used.PoolState()
	sftpTestPoolIsClean(t, state)
	texts = append(texts, fmt.Sprintf("%+v", state))
	sftpTestLeft(t, server, used)

	// A source that never connected before is refused in the same place.
	for what, do := range calls {
		src := sftpTestPasswordSource(t, server, password, "/", 5*time.Second)
		err := sftpTestHeld(t, server, src, what, func() error { return do(src) })
		if !errors.Is(err, errSFTPHostKey) {
			t.Fatalf("%s of a new source: %v, want the host key refused", what, err)
		}
		texts = append(texts, fmt.Sprintf("%v %+v %#v", err, err, err))
	}
	src := sftpTestPasswordSource(t, server, password, "/", 5*time.Second)
	health := src.Check(context.Background())
	if got := sftpTestChecks(health); got != "connect ok, host key failed" || health.OK {
		t.Fatalf("checks at another host key = %q, ok = %v", got, health.OK)
	}
	texts = append(texts, fmt.Sprintf("%+v", health))
	sftpTestLeft(t, server, src)

	if server.Passwords.Load() != passwords || server.SignIns.Load() != signIns {
		t.Fatalf("a sign in was tried at another host key: %d passwords, %d keys", server.Passwords.Load()-passwords, server.SignIns.Load()-signIns)
	}
	if server.Connects.Load() < server.NewHostKeyAfter.Load()+4 {
		t.Fatalf("only %d connections met the other host key", server.Connects.Load()-server.NewHostKeyAfter.Load())
	}
	for _, text := range texts {
		if strings.Contains(text, password) {
			t.Fatal("a text of the refused host key holds the password")
		}
	}
}

// TestSFTPHostileMoreServerRefusesFromTheNth: a server that served one
// connection and refuses every later one, or opens no session on a later one,
// does not hold a call past its time limit, is not blamed for its host key,
// and nothing stays open: also not the connections that got no session.
func TestSFTPHostileMoreServerRefusesFromTheNth(t *testing.T) {
	for what, refuse := range map[string]func(server *sftpTestServer, from int32){
		"connection": func(server *sftpTestServer, from int32) { server.RefuseConnFrom.Store(from) },
		"session":    func(server *sftpTestServer, from int32) { server.RefuseSessionFrom.Store(from) },
	} {
		t.Run(what, func(t *testing.T) {
			server, keyFile, _ := startSFTPHostileFiles(t)
			src := sftpTestSource(t, server, keyFile, "/names", 3*time.Second)
			must(t, sftpTestReadGood(src))
			refuse(server, server.Connects.Load()+1)

			const calls = 8
			failed, took := sftpTestTogether(calls, func(int) error { return sftpTestReadGood(src) })
			if limit := src.target.Timeout + 2*time.Second; took > limit {
				t.Fatalf("%d reads took %s, the limit is %s", calls, took, limit)
			}
			worked := 0
			for _, err := range failed {
				if err == nil {
					worked++
					continue
				}
				sftpTestShort(t, "a failed read", err.Error())
				if errors.Is(err, errSFTPHostKey) {
					t.Fatalf("a read blames the host key: %v", err)
				}
			}
			t.Logf("%d of %d reads worked at a server that refuses every new %s", worked, calls, what)
			sftpTestPoolIsClean(t, src.PoolState())
			sftpTestLeft(t, server, src)
		})
	}
}

// TestSFTPHostileMoreManyCallsAtAServerThatHangs: more calls than the source
// has connections, at a server that answers nothing after the sign in, all
// end at the time limit. None waits for the one before it.
func TestSFTPHostileMoreManyCallsAtAServerThatHangs(t *testing.T) {
	public, private := sftpTestKey(t)
	server := startSFTPTestServer(t, public)
	server.Hang.Store(true)
	src := sftpTestSource(t, server, sftpTestKeyFile(t, private), "/prompts", time.Second)

	const calls = 10
	failed, took := sftpTestTogether(calls, func(number int) error {
		if number%2 == 0 {
			_, err := src.List(context.Background())
			return err
		}
		_, _, err := src.Read(context.Background(), sourceEntry{Name: "a.md"})
		return err
	})
	if limit := src.target.Timeout + 2*time.Second; took > limit {
		t.Fatalf("%d calls took %s, the limit is %s", calls, took, limit)
	}
	for number, err := range failed {
		if err == nil {
			t.Fatalf("call %d worked at a server that answers nothing", number)
		}
		sftpTestShort(t, "a call at the hanging server", err.Error())
		if errors.Is(err, errSFTPHostKey) {
			t.Fatalf("call %d blames the host key: %v", number, err)
		}
	}
	sftpTestPoolIsClean(t, src.PoolState())
	sftpTestLeft(t, server, src)
	if server.SignIns.Load() == 0 {
		t.Fatal("no sign in reached the server, so the case proves nothing")
	}
}

// TestSFTPHostileMoreCloseWhileAServerHangs: a source that is closed while a
// call waits for a server that answers nothing ends that call, closes within
// its own limit and leaves no connection.
func TestSFTPHostileMoreCloseWhileAServerHangs(t *testing.T) {
	public, private := sftpTestKey(t)
	server := startSFTPTestServer(t, public)
	server.Hang.Store(true)
	src := sftpTestSource(t, server, sftpTestKeyFile(t, private), "/prompts", 2*time.Second)

	started := time.Now()
	ended := make(chan error, 1)
	go func() {
		_, err := src.List(context.Background())
		ended <- err
	}()
	for deadline := time.Now().Add(time.Second); server.Connects.Load() == 0 && time.Now().Before(deadline); {
		time.Sleep(10 * time.Millisecond)
	}
	if server.Connects.Load() == 0 {
		t.Fatal("the call never reached the server, so the case proves nothing")
	}
	sftpTestLeft(t, server, src)
	select {
	case err := <-ended:
		if err == nil {
			t.Fatal("the listing worked at a server that answers nothing")
		}
		sftpTestShort(t, "the call that was closed", err.Error())
	case <-time.After(src.target.Timeout + 2*time.Second):
		t.Fatal("the call did not end after its source was closed")
	}
	if took, limit := time.Since(started), src.target.Timeout+2*time.Second; took > limit {
		t.Fatalf("the call and the close took %s, the limit is %s", took, limit)
	}
	sftpTestClosed(t, server)
}

// TestSFTPHostileMoreHostKeyFetchOffersNoSignIn: fetching the host key of a
// server never signs in there, whatever the server is like: one that would
// hang after the sign in, one that shows another key, one that closes at
// once. It leaves no connection, and its refusal is a short text.
func TestSFTPHostileMoreHostKeyFetchOffersNoSignIn(t *testing.T) {
	public, _ := sftpTestKey(t)
	server := startSFTPTestServer(t, public)
	server.SetPassword(sftpTestPassword(t))
	server.Hang.Store(true)
	host, port, err := net.SplitHostPort(server.Address)
	must(t, err)
	e := sourcesAPIEngine(t, "")
	fetch := func(what string) (int, map[string]any, string) {
		t.Helper()
		started := time.Now()
		status, _, answer, raw := sourceRequest(t, e, http.MethodPost, "/api/sources/host-key", fmt.Sprintf(`{"host":%q,"port":%s}`, host, port), "")
		if took := time.Since(started); took > 12*time.Second {
			t.Fatalf("%s: the fetch took %s", what, took)
		}
		return status, answer, raw
	}
	keyOf := func(key ssh.PublicKey) string { return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key))) }

	status, answer, _ := fetch("the saved key")
	if got, _ := answer["host_key"].(string); status != http.StatusOK || got != keyOf(server.HostKey) {
		t.Fatalf("the fetch answered %d: %v", status, answer)
	}
	// Another key is shown as what it is: the user compares its fingerprint.
	server.NewHostKeyAfter.Store(server.Connects.Load())
	status, answer, _ = fetch("another key")
	if got, _ := answer["host_key"].(string); status != http.StatusOK || got != keyOf(server.OtherHostKey) {
		t.Fatalf("the fetch of another key answered %d: %v", status, answer)
	}
	server.RefuseConnFrom.Store(1)
	status, answer, raw := fetch("a server that closes at once")
	if _, has := answer["host_key"]; status == http.StatusOK || has || strings.Contains(raw, "ssh-ed25519 ") {
		t.Fatalf("the fetch at a server that closes at once answered %d: %v", status, answer)
	}
	if size := len(raw); size > sftpDetailLimit+300 {
		t.Fatalf("the refusal of the fetch is %d bytes long", size)
	}

	if server.Connects.Load() < 3 {
		t.Fatalf("only %d connections reached the server", server.Connects.Load())
	}
	if server.SignIns.Load() != 0 || server.Passwords.Load() != 0 {
		t.Fatalf("the fetch of a host key offered %d keys and %d passwords", server.SignIns.Load(), server.Passwords.Load())
	}
	sftpTestClosed(t, server)
}

// TestSFTPHostileMoreEndlessBodyStaysSmall measures what the refused read of
// a file that never ends costs. The number holds the client and the server of
// the test together, so it only shows that the reading stops near the size a
// prompt may have, and does not go on until the time limit.
func TestSFTPHostileMoreEndlessBodyStaysSmall(t *testing.T) {
	server, keyFile, files := startSFTPHostileFiles(t)
	src := sftpTestSource(t, server, keyFile, "/lie", 10*time.Second)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	started := time.Now()
	body, _, err := src.Read(context.Background(), sourceEntry{Name: "small.md"})
	took := time.Since(started)
	runtime.ReadMemStats(&after)
	if err == nil || len(body) != 0 {
		t.Fatalf("the file that never ends gave %d bytes, %v", len(body), err)
	}
	sftpTestShort(t, "the refusal", err.Error())
	used := (after.TotalAlloc - before.TotalAlloc) >> 20
	t.Logf("the refused read allocated %d MiB in %s, the server handed out %d bytes", used, took, files.Sent.Load())
	if most := uint64(32 * sftpMaxPromptBytes >> 20); used > most {
		t.Errorf("the refused read allocated %d MiB, more than %d", used, most)
	}
	if took > 5*time.Second {
		t.Errorf("the refused read took %s, so it did not stop at the size of a prompt", took)
	}
	sftpTestLeft(t, server, src)
}
