package main

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
	syncatomic "sync/atomic"
	"testing"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// sftpPooledSource is a source on a test server with a.md and b.md in
// /prompts. The server has no connection when it returns, and the source is
// closed with the test.
func sftpPooledSource(t *testing.T, folder string, timeout time.Duration) (*sftpSource, *sftpTestServer) {
	t.Helper()
	public, private := sftpTestKey(t)
	server := startSFTPTestServer(t, public)
	keyFile := sftpTestKeyFile(t, private)
	setup, err := sftpConnect(context.Background(), sftpTestTarget(server, keyFile))
	must(t, err)
	must(t, setup.Mkdir("/prompts"))
	sftpTestPut(t, setup, "/prompts/a.md", "first")
	sftpTestPut(t, setup, "/prompts/b.md", "second")
	must(t, setup.Close())
	sftpTestClosed(t, server)
	src := sftpTestSource(t, server, keyFile, folder, timeout)
	t.Cleanup(func() { _ = src.Close(context.Background()) })
	return src, server
}

// sftpPooledMade is how many connections the server accepted so far.
func sftpPooledMade(server *sftpTestServer) int {
	server.mu.Lock()
	defer server.mu.Unlock()
	return len(server.conns)
}

// TestSFTPReadsShareTheConnectionsOfThePool: 60 lists and reads of one source
// from ten callers make at most the three read connections, not one each.
func TestSFTPReadsShareTheConnectionsOfThePool(t *testing.T) {
	src, server := sftpPooledSource(t, "/prompts", 10*time.Second)
	before := sftpPooledMade(server)
	failures := make(chan error, 60)
	var callers sync.WaitGroup
	for range 10 {
		callers.Add(1)
		go func() {
			defer callers.Done()
			entries, err := src.List(context.Background())
			if err != nil || len(entries) != 2 {
				failures <- fmt.Errorf("List = %+v, %w", entries, err)
				return
			}
			for i := range 5 {
				if body, _, err := src.Read(context.Background(), entries[i%2]); err != nil || len(body) == 0 {
					failures <- fmt.Errorf("Read = %q, %w", body, err)
				}
			}
		}()
	}
	callers.Wait()
	close(failures)
	for err := range failures {
		t.Error(err)
	}
	if made := sftpPooledMade(server) - before; made < 1 || made > sftpPoolReadDefault {
		t.Fatalf("60 calls made %d connections, want 1 to %d", made, sftpPoolReadDefault)
	}
	if state := src.PoolState(); state.State != "ok" || state.Read.InUse != 0 {
		t.Fatalf("the pool after the calls = %+v", state)
	}
}

// TestSFTPOpenAndTheFirstCheckKeepNothingOpen: a source that was not used has
// no pool. Its health check makes one connection and closes it.
func TestSFTPOpenAndTheFirstCheckKeepNothingOpen(t *testing.T) {
	src, server := sftpPooledSource(t, "/prompts", 5*time.Second)
	before := sftpPooledMade(server)
	state := src.PoolState()
	if state.State != "idle" || state.Read.Size != 3 || state.Write.Size != 2 || state.Health.Size != 1 {
		t.Fatalf("the pool of an unused source = %+v", state)
	}
	if health := src.Check(context.Background()); !health.OK || len(health.Checks) != 4 {
		t.Fatalf("Check = %+v", health)
	}
	sftpTestClosed(t, server)
	if made := sftpPooledMade(server) - before; made != 1 {
		t.Fatalf("the check made %d connections, want 1", made)
	}
	if src.startedPool() != nil {
		t.Fatal("the health check started the pool")
	}
}

// TestSFTPCheckOfAUsedSourceAsksTheHealthConnection: after the first read the
// checks come from the health connection, which is opened once and kept.
func TestSFTPCheckOfAUsedSourceAsksTheHealthConnection(t *testing.T) {
	src, server := sftpPooledSource(t, "/prompts", 5*time.Second)
	_, err := src.List(context.Background())
	must(t, err)
	before := sftpPooledMade(server)
	for range 3 {
		health := src.Check(context.Background())
		if !health.OK || len(health.Checks) != 4 || health.Checks[3].Name != "folder" {
			t.Fatalf("Check = %+v", health)
		}
	}
	if made := sftpPooledMade(server) - before; made > 1 {
		t.Fatalf("three checks made %d connections, want the health connection alone", made)
	}

	missing, _ := sftpPooledSource(t, "/missing", 5*time.Second)
	if _, err := missing.List(context.Background()); err == nil {
		t.Fatal("a folder that is not there was listed")
	}
	health := missing.Check(context.Background())
	if health.OK || len(health.Checks) != 4 || !health.Checks[2].OK || health.Checks[3].OK || health.Checks[3].Detail == "" {
		t.Fatalf("Check of a missing folder = %+v", health)
	}
}

// TestSFTPCloseEndsEveryConnection: Close leaves no connection on the server
// and no goroutine, and the source opens nothing afterwards.
func TestSFTPCloseEndsEveryConnection(t *testing.T) {
	src, server := sftpPooledSource(t, "/prompts", 5*time.Second)
	unused, _ := sftpPooledSource(t, "/prompts", 5*time.Second)
	goroutines := runtime.NumGoroutine()
	_, err := src.List(context.Background())
	must(t, err)
	if health := src.Check(context.Background()); !health.OK {
		t.Fatalf("Check = %+v", health)
	}
	if server.Open.Load() == 0 {
		t.Fatal("the pool kept no connection")
	}
	must(t, src.Close(context.Background()))
	must(t, src.Close(context.Background()))
	sftpTestClosed(t, server)
	if unused.Close(context.Background()) != nil || unused.Check(context.Background()).OK {
		t.Fatal("a source that was closed before its first use still checks the server")
	}
	before := sftpPooledMade(server)
	_, err = src.List(context.Background())
	if !errors.Is(err, errSFTPPoolClosed) || !strings.HasPrefix(err.Error(), "sources.drop: ") {
		t.Fatalf("List after Close = %v", err)
	}
	if health := src.Check(context.Background()); health.OK {
		t.Fatalf("Check after Close = %+v", health)
	}
	if made := sftpPooledMade(server) - before; made != 0 {
		t.Fatalf("a closed source made %d connections", made)
	}
	if err := src.Put(context.Background(), "a.md", nil, false); !errors.Is(err, errSFTPReadOnly) {
		t.Fatalf("Put = %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for runtime.NumGoroutine() > goroutines {
		if time.Now().After(deadline) {
			t.Fatalf("%d goroutines before, %d after", goroutines, runtime.NumGoroutine())
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// TestSFTPEveryCallHasItsOwnTime: a connection outlives the time limit of the
// call that opened it, and a call that runs past its own limit ends with the
// fixed text and takes its connection with it.
func TestSFTPEveryCallHasItsOwnTime(t *testing.T) {
	src, server := sftpPooledSource(t, "/prompts", 400*time.Millisecond)
	before := sftpPooledMade(server)
	for range 3 {
		_, err := src.List(context.Background())
		must(t, err)
		time.Sleep(250 * time.Millisecond)
	}
	if made := sftpPooledMade(server) - before; made != 1 {
		t.Fatalf("three calls over 750 ms made %d connections, want 1", made)
	}

	hostile, keyFile, _ := startHostileSFTPServer(t)
	hanging := sftpTestSource(t, hostile, keyFile, "/hang", 300*time.Millisecond)
	t.Cleanup(func() { _ = hanging.Close(context.Background()) })
	started := time.Now()
	_, err := hanging.List(context.Background())
	if !errors.Is(err, errSFTPLate) || len(err.Error()) > sftpDetailLimit+len("…") {
		t.Fatalf("List of a folder that hangs = %v", err)
	}
	if took := time.Since(started); took > 3*time.Second {
		t.Fatalf("the call took %s", took)
	}
	sftpTestClosed(t, hostile)
}

// TestSFTPDialNamesTheKindOfFailure: the pool waits by the kind of a failed
// dial. Every dial compares the host key before it signs in.
func TestSFTPDialNamesTheKindOfFailure(t *testing.T) {
	public, private := sftpTestKey(t)
	server := startSFTPTestServer(t, public)
	good := sftpTestTarget(server, sftpTestKeyFile(t, private))
	ctx := context.Background()

	conn, err := sftpDialer(good)(ctx, sftpClassRead)
	must(t, err)
	if conn.Dead() {
		t.Fatal("a new connection is dead")
	}
	must(t, conn.Ping(ctx))
	must(t, conn.Close())
	for deadline := time.Now().Add(5 * time.Second); !conn.Dead(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("a closed connection is not dead")
		}
	}
	if conn.Ping(ctx) == nil {
		t.Fatal("a closed connection answered")
	}

	otherHost := good
	otherHost.HostKey, _ = sftpTestKey(t)
	signIns := server.SignIns.Load()
	if _, err = sftpDialer(otherHost)(ctx, sftpClassRead); !errors.Is(err, errSFTPHostKey) || errors.Is(err, errSFTPSignIn) {
		t.Fatalf("dial with another host key = %v", err)
	}
	if server.SignIns.Load() != signIns {
		t.Fatal("the dial signed in at a server with another host key")
	}
	_, unknown := sftpTestKey(t)
	otherKey := good
	otherKey.KeyFile = sftpTestKeyFile(t, unknown)
	if _, err = sftpDialer(otherKey)(ctx, sftpClassRead); !errors.Is(err, errSFTPSignIn) {
		t.Fatalf("dial with an unknown key = %v", err)
	}
	var failure *sftpConnectError
	if !errors.As(err, &failure) || failure.step != sftpStepSignIn || err.Error() != failure.Error() {
		t.Fatalf("the failed dial lost its step or changed its text: %v", err)
	}
	full := sftpDialProblem(&sftpConnectError{step: sftpStepStart, err: fmt.Errorf("sources.drop: the server did not start SFTP: %w", &ssh.OpenChannelError{Reason: ssh.ResourceShortage, Message: "no more sessions"})})
	if !errors.Is(full, errSFTPSessionLimit) {
		t.Fatalf("a refused session = %v", full)
	}
	slow := sftpDialProblem(&sftpConnectError{step: sftpStepSignIn, err: fmt.Errorf("sources.drop: %w", errSFTPLate)})
	if errors.Is(slow, errSFTPSignIn) || errors.Is(slow, errSFTPSessionLimit) {
		t.Fatalf("a slow server counts as a refusal: %v", slow)
	}
	sftpTestClosed(t, server)
}

// TestSFTPPoolErrorsNameTheSource: what the pool itself says leaves the source
// as one fixed sentence with the ID, whatever text it carries.
func TestSFTPPoolErrorsNameTheSource(t *testing.T) {
	src := &sftpSource{config: sourceConfig{ID: "drop"}}
	long := errors.New(strings.Repeat("server text ", 100))
	for _, test := range []struct{ err, is error }{
		{errSFTPPoolClosed, errSFTPPoolClosed},
		{errSFTPPoolBusy, errSFTPPoolBusy},
		{fmt.Errorf("%w: %w", errSFTPPoolWait, context.DeadlineExceeded), context.DeadlineExceeded},
		{fmt.Errorf("%w: %w", errSFTPPoolDown, long), errSFTPPoolDown},
	} {
		got := src.poolProblem(test.err)
		if !errors.Is(got, test.is) || !strings.HasPrefix(got.Error(), "sources.drop: ") || strings.Contains(got.Error(), "server text") || len(got.Error()) > 120 {
			t.Fatalf("poolProblem(%v) = %v", test.is, got)
		}
	}
	if got := src.poolProblem(long); !errors.Is(got, long) || len(got.Error()) > sftpDetailLimit+len("…") {
		t.Fatalf("a long error left the source with %d bytes", len(got.Error()))
	}
	if src.poolProblem(nil) != nil {
		t.Fatal("no error became one")
	}
	if text := sftpPoolScrub(long); len(text) > sftpDetailLimit {
		t.Fatalf("the state of the pool holds %d bytes of an error", len(text))
	}
}

// sftpCountingLister counts the requests for names and listings.
type sftpCountingLister struct {
	inner sftp.FileLister
	count *syncatomic.Int64
}

func (l sftpCountingLister) Filelist(request *sftp.Request) (sftp.ListerAt, error) {
	l.count.Add(1)
	return l.inner.Filelist(request)
}

func (l sftpCountingLister) Lstat(request *sftp.Request) (sftp.ListerAt, error) {
	l.count.Add(1)
	return l.inner.(sftp.LstatFileLister).Lstat(request)
}

// TestSFTPEngineKeepsTheListingAndClosesSources: the engine keeps a listing
// for refresh_interval, shows the pool on the health row of this kind alone,
// and closes a source that the settings no longer have, and all at its end.
func TestSFTPEngineKeepsTheListingAndClosesSources(t *testing.T) {
	src, server := sftpPooledSource(t, "/prompts", 5*time.Second)
	var requests syncatomic.Int64
	server.handlers.FileList = sftpCountingLister{inner: server.handlers.FileList, count: &requests}
	src.config.Fields["refresh_interval"] = "1m"
	s := quietSettings(t, func(c config) { c["folders"]["schedule_by_name"] = false })
	memory := newMemorySource(sourceConfig{ID: "plain", Kind: "memory", Enabled: true, Timeout: 30 * time.Second})
	e := withSources(t, s, src, memory)
	ctx := context.Background()

	first, _, err := e.listSourceEntries(ctx, "drop", src, false)
	must(t, err)
	asked, made := requests.Load(), sftpPooledMade(server)
	second, _, err := e.listSourceEntries(ctx, "drop", src, false)
	must(t, err)
	if len(first) != 2 || len(second) != 2 || asked == 0 || requests.Load() != asked || sftpPooledMade(server) != made {
		t.Fatalf("the second listing asked the server: %d then %d requests, %d then %d connections", asked, requests.Load(), made, sftpPooledMade(server))
	}

	pool, ok := sourceHealthStatus(t, e, src.Config())["pool"].(sftpPoolState)
	if !ok || pool.State != "ok" || pool.Read.Size < 1 {
		t.Fatalf("status.pool = %+v, %v", pool, ok)
	}
	if other, ok := sourceHealthStatus(t, e, memory.Config())["pool"]; ok {
		t.Fatalf("a source of another kind has status.pool = %v", other)
	}

	// The settings have no source "drop", so a reload removes it.
	must(t, e.reopenSources(s))
	sftpTestClosed(t, server)
	if _, err = src.List(ctx); !errors.Is(err, errSFTPPoolClosed) {
		t.Fatalf("List of a removed source = %v", err)
	}

	again, server := sftpPooledSource(t, "/prompts", 5*time.Second)
	e.sources.Store(&sourceSet{list: []source{again}, byID: map[string]source{"drop": again}})
	_, err = again.List(ctx)
	must(t, err)
	must(t, e.closeAllSources())
	sftpTestClosed(t, server)
}
