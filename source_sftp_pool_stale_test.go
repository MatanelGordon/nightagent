package main

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestSFTPPoolCloseWaitsForADialInFlight(t *testing.T) {
	start := runtime.NumGoroutine()
	dial, clock := newSFTPPoolFakeDial(), newSFTPPoolFakeClock()
	release := dial.holdDial(1)
	pool := newSFTPPool(sftpPoolOptions{Dial: dial.Dial, Clock: clock, CallTimeout: 5 * time.Second})
	called := make(chan error, 1)
	go func() { called <- pool.Do(context.Background(), sftpClassRead, sftpPoolFakeNothing) }()
	sftpPoolFakeWait(t, "the dial is on its way", func() bool { return pool.State().Read.Reconnecting == 1 })

	short, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if err := pool.Close(short); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Close returned while a dial was still on its way: %v", err)
	}
	closed := make(chan error, 1)
	go func() { closed <- pool.Close(context.Background()) }()
	select {
	case err := <-closed:
		t.Fatalf("the second Close did not wait for the dial: %v", err)
	case <-time.After(30 * time.Millisecond):
	}
	close(release)
	if err := <-closed; err != nil {
		t.Fatalf("Close after the dial ended: %v", err)
	}
	// Close returned, so the call is over and its late connection is closed, not kept.
	select {
	case err := <-called:
		if !errors.Is(err, errSFTPPoolClosed) {
			t.Fatalf("the call whose dial ended after Close: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Close returned before the call ended")
	}
	conns := dial.made()
	state := pool.State()
	if len(conns) != 1 || !conns[0].isClosed() || state.Read.Idle+state.Read.InUse+state.Read.Reconnecting != 0 {
		t.Fatalf("%d connections, state %+v", len(conns), state)
	}
	sftpPoolFakeWait(t, "every goroutine ended", func() bool { return runtime.NumGoroutine() <= start })
}

func TestSFTPPoolDropsADialThatEndsAfterTheHostKeyChanged(t *testing.T) {
	s := newSFTPPoolFake(t, sftpPoolOptions{})
	release := s.dial.holdDial(1)
	s.dial.failWith(func(n int, _ sftpConnClass) error {
		if n == 2 {
			return fmt.Errorf("sources.drop.host_key: %w", errSFTPHostKey)
		}
		return nil
	})
	first := make(chan error, 1)
	go func() { first <- s.pool.Do(context.Background(), sftpClassRead, sftpPoolFakeNothing) }()
	sftpPoolFakeWait(t, "the first dial is on its way", func() bool { return s.pool.State().Read.Reconnecting == 1 })
	if err := s.pool.Do(context.Background(), sftpClassWrite, sftpPoolFakeNothing); !errors.Is(err, errSFTPHostKey) {
		t.Fatalf("the dial that met another host key: %v", err)
	}
	close(release)
	if err := <-first; !errors.Is(err, errSFTPPoolDown) || !errors.Is(err, errSFTPHostKey) {
		t.Fatalf("the call whose dial began before the host key changed: %v", err)
	}
	state := s.pool.State()
	if !s.dial.made()[0].isClosed() || state.State != "down" || state.Read.Idle+state.Read.InUse != 0 {
		t.Fatalf("the connection of the old dial was kept: %+v", state)
	}
	if want := s.clock.Now().Add(sftpPoolRefusedFirst); !state.Read.RetryAt.Equal(want) {
		t.Fatalf("the gate was opened by the old dial: retry at %s, want %s", state.Read.RetryAt, want)
	}
	dials := s.dial.count()
	err := s.pool.Do(context.Background(), sftpClassRead, sftpPoolFakeNothing)
	if !errors.Is(err, errSFTPPoolDown) || s.dial.count() != dials {
		t.Fatalf("a read inside the wait of the gate: %v, %d dials", err, s.dial.count()-dials)
	}
	// Only the one dial after the wait opens the gate again.
	s.dial.failWith(nil)
	s.tick(t) // the wait of the gate and the health timer are both 30 s: the timed run is that dial
	if at, healthErr := s.pool.LastHealth(); healthErr != nil || s.dial.count() != dials+1 {
		t.Fatalf("the timed run after the wait at %s: %v, %d dials", at, healthErr, s.dial.count()-dials)
	}
	if err = s.pool.Do(context.Background(), sftpClassRead, sftpPoolFakeNothing); err != nil || s.pool.State().State != "ok" {
		t.Fatalf("the dial after the wait: %v, %+v", err, s.pool.State())
	}
}

// The old dial ends after another one already showed the saved key and opened the gate: nothing is
// left of the mismatch but the error, which still says what happened.
func TestSFTPPoolNamesTheHostKeyForADialThatEndsAfterTheGateOpened(t *testing.T) {
	s := newSFTPPoolFake(t, sftpPoolOptions{})
	release := s.dial.holdDial(1)
	s.dial.failWith(func(n int, _ sftpConnClass) error {
		if n == 2 {
			return fmt.Errorf("sources.drop.host_key: %w", errSFTPHostKey)
		}
		return nil
	})
	first := make(chan error, 1)
	go func() { first <- s.pool.Do(context.Background(), sftpClassRead, sftpPoolFakeNothing) }()
	sftpPoolFakeWait(t, "the first dial is on its way", func() bool { return s.pool.State().Read.Reconnecting == 1 })
	if err := s.pool.Do(context.Background(), sftpClassWrite, sftpPoolFakeNothing); !errors.Is(err, errSFTPHostKey) {
		t.Fatalf("the dial that met another host key: %v", err)
	}
	s.tick(t) // the timed health run is the dial after the wait, and it works
	if _, err := s.pool.LastHealth(); err != nil {
		t.Fatal(err)
	}
	close(release)
	err := <-first
	if !errors.Is(err, errSFTPPoolDown) || !errors.Is(err, errSFTPHostKey) || strings.Contains(err.Error(), "%!") {
		t.Fatalf("the call whose dial began before the host key changed: %v", err)
	}
	if state := s.pool.State(); state.State != "ok" || state.Read.Idle != 0 || state.Health.Idle != 1 {
		t.Fatalf("state after the old dial: %+v", state)
	}
}
