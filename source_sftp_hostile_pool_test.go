package main

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

// sftpTestPoolOf returns the state of the pool of a source, and skips the
// test while the source has none.
func sftpTestPoolOf(t *testing.T, src *sftpSource) func() sftpPoolState {
	t.Helper()
	pooled, ok := any(src).(interface{ PoolState() sftpPoolState })
	if !ok {
		t.Skip("the SFTP source has no connection pool in this tree")
	}
	return pooled.PoolState
}

// sftpTestPoolIsClean fails when the state of a pool holds a long text.
func sftpTestPoolIsClean(t *testing.T, state sftpPoolState) {
	t.Helper()
	for _, class := range []sftpPoolClassState{state.Read, state.Write, state.Health} {
		sftpTestShort(t, "the last error of the pool", class.LastError)
	}
}

// sftpTestGone waits until the server has closed what it dropped and the
// client had the time to see it.
func sftpTestGone(t *testing.T, server *sftpTestServer) {
	t.Helper()
	server.Drop()
	sftpTestClosed(t, server)
	time.Sleep(200 * time.Millisecond)
}

func sftpTestReadGood(src *sftpSource) error {
	body, _, err := src.Read(context.Background(), sourceEntry{Name: "good.md"})
	if err == nil && string(body) != "good" {
		return errors.New("good.md has another content")
	}
	return err
}

// TestSFTPReadsAgainAfterTheServerClosedEverything: connections that the
// server closed are not used again. The next call signs in anew and works.
func TestSFTPReadsAgainAfterTheServerClosedEverything(t *testing.T) {
	server, keyFile, _ := startSFTPHostileFiles(t)
	src := sftpTestSource(t, server, keyFile, "/names", 5*time.Second)
	must(t, sftpTestReadGood(src))
	for range 3 {
		connects, signIns := server.Connects.Load(), server.SignIns.Load()
		sftpTestGone(t, server)
		if err := sftpTestReadGood(src); err != nil {
			t.Fatalf("the read after the server closed every connection: %v", err)
		}
		if server.Connects.Load() == connects || server.SignIns.Load() == signIns {
			t.Fatal("the read after the close made no new connection with a sign in")
		}
	}
	sftpTestLeft(t, server, src)
}

// TestSFTPReconnectMeetsAnotherHostKey: a source that worked, and whose server
// shows another host key when it connects again, is refused there before any
// sign in, and a second call tries no sign in either.
func TestSFTPReconnectMeetsAnotherHostKey(t *testing.T) {
	server, keyFile, _ := startSFTPHostileFiles(t)
	src := sftpTestSource(t, server, keyFile, "/names", 5*time.Second)
	must(t, sftpTestReadGood(src))
	sftpTestGone(t, server)
	server.NewHostKeyAfter.Store(server.Connects.Load())
	signIns, passwords := server.SignIns.Load(), server.Passwords.Load()

	started := time.Now()
	err := sftpTestReadGood(src)
	if !errors.Is(err, errSFTPHostKey) {
		t.Fatalf("the read after the host key changed: %v, want the host key refused", err)
	}
	sftpTestShort(t, "the refusal", err.Error())
	if err := sftpTestReadGood(src); err == nil {
		t.Fatal("the second read after the host key changed worked")
	} else {
		sftpTestShort(t, "the second refusal", err.Error())
	}
	if _, err := src.List(context.Background()); err == nil {
		t.Fatal("the listing after the host key changed worked")
	}
	if took := time.Since(started); took > 7*time.Second {
		t.Fatalf("the three refusals took %s", took)
	}
	if server.SignIns.Load() != signIns || server.Passwords.Load() != passwords {
		t.Fatalf("a sign in was tried after the host key changed: %d keys, %d passwords", server.SignIns.Load()-signIns, server.Passwords.Load()-passwords)
	}
	if pooled, ok := any(src).(interface{ PoolState() sftpPoolState }); ok {
		state := pooled.PoolState()
		sftpTestPoolIsClean(t, state)
		if state.State == "ok" {
			t.Fatalf("the pool says %q after the host key was refused", state.State)
		}
	}
	sftpTestLeft(t, server, src)
}

// TestSFTPPoolAtAServerWithFewConnections: a server that allows fewer
// connections than the pool has does not fail the source. Calls are served by
// the connections that opened, and the pool does not keep knocking.
func TestSFTPPoolAtAServerWithFewConnections(t *testing.T) {
	server, keyFile, _ := startSFTPHostileFiles(t)
	src := sftpTestSource(t, server, keyFile, "/names", 5*time.Second)
	state := sftpTestPoolOf(t, src)
	server.MaxOpen.Store(2)
	must(t, sftpTestReadGood(src))

	const calls = 12
	started := time.Now()
	failures := make(chan error, calls)
	var group sync.WaitGroup
	for range calls {
		group.Add(1)
		go func() {
			defer group.Done()
			if err := sftpTestReadGood(src); err != nil {
				failures <- err
			}
		}()
	}
	group.Wait()
	close(failures)
	if took := time.Since(started); took > 7*time.Second {
		t.Fatalf("%d reads took %s", calls, took)
	}
	for err := range failures {
		sftpTestShort(t, "a failed read", err.Error())
		t.Errorf("a read failed at a server that allows two connections: %v", err)
	}
	after := state()
	sftpTestPoolIsClean(t, after)
	if after.State == "down" {
		t.Fatalf("the pool is down while connections work: %+v", after)
	}
	if limited := after.Read.LimitedTo; limited < 0 || limited > 2 {
		t.Fatalf("the read connections are limited to %d at a server that allows two", limited)
	}
	// One connection for the first read, and at most one attempt of each call.
	if connects := server.Connects.Load(); connects > 1+calls {
		t.Fatalf("%d connections were tried for %d reads", connects, calls)
	}
	must(t, sftpTestReadGood(src))
	sftpTestLeft(t, server, src)
}

// TestSFTPPoolWaitsAfterARefusedPassword: after the server refused the
// password, further calls fail without another offer, so a wrong password is
// not tried again and again at the server.
func TestSFTPPoolWaitsAfterARefusedPassword(t *testing.T) {
	sftpTestNeedsPassword(t)
	server := startSFTPTestServer(t, nil)
	server.SetPassword(sftpTestPassword(t))
	wrong := sftpTestPassword(t)
	src := sftpTestPasswordSource(t, server, wrong, "/", 5*time.Second)
	state := sftpTestPoolOf(t, src)

	started := time.Now()
	for range 6 {
		_, err := src.List(context.Background())
		if !errors.Is(err, errSFTPSignIn) {
			t.Fatalf("List with a wrong password: %v, want the sign in refused", err)
		}
		sftpTestShort(t, "the refusal", err.Error())
		if strings.Contains(err.Error(), wrong) {
			t.Fatal("the refusal holds the password")
		}
	}
	if took := time.Since(started); took > 7*time.Second {
		t.Fatalf("six refusals took %s", took)
	}
	// The call that met the refusal offered once; the health connection may
	// have offered once at the same moment.
	if offers := server.Passwords.Load(); offers < 1 || offers > 2 {
		t.Fatalf("the server saw %d passwords for six calls", offers)
	}
	after := state()
	sftpTestPoolIsClean(t, after)
	for _, text := range []string{after.Read.LastError, after.Write.LastError, after.Health.LastError} {
		if strings.Contains(text, wrong) {
			t.Fatal("the state of the pool holds the password")
		}
	}
	if after.State != "down" || after.Read.RetryAt.IsZero() && after.Health.RetryAt.IsZero() {
		t.Fatalf("the pool after a refused password: %+v", after)
	}
	sftpTestLeft(t, server, src)
}
