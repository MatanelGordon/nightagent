package main

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

// sftpPooledFake is a pool that only says what its health connection found.
type sftpPooledFake struct {
	at     time.Time
	health error
	ran    int
}

func (f *sftpPooledFake) Do(context.Context, sftpConnClass, func(context.Context, sftpPoolConn) error) error {
	f.ran++
	return nil
}
func (f *sftpPooledFake) State() sftpPoolState           { return sftpPoolState{State: "ok"} }
func (f *sftpPooledFake) LastHealth() (time.Time, error) { return f.at, f.health }
func (f *sftpPooledFake) Close(context.Context) error    { return nil }

// TestSFTPCheckReadsTheLastTimedHealthRun: a health check of a source in use
// asks the server only when the pool has no result of the last 30 seconds,
// and it blames the step that the health connection failed at.
func TestSFTPCheckReadsTheLastTimedHealthRun(t *testing.T) {
	fake := &sftpPooledFake{at: time.Now()}
	src := &sftpSource{config: sourceConfig{ID: "drop", ReadOnly: true}, target: sftpTarget{ID: "drop", Timeout: time.Second}, pool: fake}
	ctx := context.Background()
	if health := src.Check(ctx); !health.OK || len(health.Checks) != 4 || fake.ran != 0 {
		t.Fatalf("Check = %+v after %d runs", health, fake.ran)
	}

	refused := &sftpConnectError{step: sftpStepHostKey, err: fmt.Errorf("sources.drop.host_key: %w", errSFTPHostKey)}
	fake.health = fmt.Errorf("%w: %w", errSFTPPoolDown, refused)
	health := src.Check(ctx)
	if health.OK || len(health.Checks) != 2 || !health.Checks[0].OK || health.Checks[1].Name != "host key" || health.Checks[1].OK || fake.ran != 0 {
		t.Fatalf("Check after another host key = %+v after %d runs", health, fake.ran)
	}
	if detail := health.Checks[1].Detail; detail == "" || len(detail) > sftpDetailLimit {
		t.Fatalf("detail = %q", detail)
	}

	fake.health = &sftpFolderError{detail: "this is not a folder"}
	health = src.Check(ctx)
	if health.OK || len(health.Checks) != 4 || !health.Checks[2].OK || health.Checks[3].OK || health.Checks[3].Detail != "this is not a folder" {
		t.Fatalf("Check of a folder that is none = %+v", health)
	}

	fake.at, fake.health = time.Now().Add(-sftpPoolHealthEvery-time.Second), errors.New("an old result")
	if health = src.Check(ctx); !health.OK || fake.ran != 1 {
		t.Fatalf("Check with an old result = %+v after %d runs", health, fake.ran)
	}
	fake.at = time.Time{}
	if health = src.Check(ctx); !health.OK || fake.ran != 2 {
		t.Fatalf("Check with no result = %+v after %d runs", health, fake.ran)
	}
}

// TestSFTPCloseEndsACallThatHangs: a server that never answers holds neither
// Close nor the call: the call ends with the fixed sentence of a closed source.
func TestSFTPCloseEndsACallThatHangs(t *testing.T) {
	server, keyFile, _ := startHostileSFTPServer(t)
	src := sftpTestSource(t, server, keyFile, "/hang", 30*time.Second)
	result := make(chan error, 1)
	go func() {
		_, err := src.List(context.Background())
		result <- err
	}()
	for deadline := time.Now().Add(5 * time.Second); src.PoolState().Read.InUse == 0; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the call never got a connection")
		}
	}
	time.Sleep(50 * time.Millisecond) // the listing is asked for and hangs
	started := time.Now()
	must(t, src.Close(context.Background()))
	select {
	case err := <-result:
		if !errors.Is(err, errSFTPPoolClosed) || len(err.Error()) > sftpDetailLimit {
			t.Fatalf("the call ended with %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the call still hangs after Close")
	}
	if took := time.Since(started); took > 3*time.Second {
		t.Fatalf("Close and the end of the call took %s", took)
	}
	sftpTestClosed(t, server)
}
