package main

import (
	"context"
	"errors"
	"runtime"
	"slices"
	"strings"
	"sync"
	syncatomic "sync/atomic"
	"testing"
	"time"
	"unicode/utf8"
)

func TestSFTPPoolHealthRunsOnTimeWhileTheQueuesAreFull(t *testing.T) {
	var healthClass syncatomic.Value
	s := newSFTPPoolFake(t, sftpPoolOptions{Read: 1, Write: 1, Health: func(ctx context.Context, conn sftpPoolConn) error {
		healthClass.Store(conn.(*sftpPoolFakeConn).class)
		return conn.Ping(ctx)
	}})
	var wrong syncatomic.Int32
	var wg sync.WaitGroup
	releases := map[sftpConnClass]chan struct{}{}
	helds := map[sftpConnClass]chan error{}
	for _, class := range []sftpConnClass{sftpClassRead, sftpClassWrite} {
		releases[class], helds[class] = s.hold(t, class)
		for range sftpPoolQueueLimit {
			wg.Add(1)
			go func() {
				defer wg.Done()
				err := s.pool.Do(context.Background(), class, func(_ context.Context, conn sftpPoolConn) error {
					if conn.(*sftpPoolFakeConn).class != class {
						wrong.Add(1)
					}
					return nil
				})
				if err != nil {
					t.Errorf("%s waiter: %v", class, err)
				}
			}()
		}
	}
	sftpPoolFakeWait(t, "both lines are full", func() bool {
		state := s.pool.State()
		return state.Read.Waiting == sftpPoolQueueLimit && state.Write.Waiting == sftpPoolQueueLimit
	})
	if at, _ := s.pool.LastHealth(); !at.IsZero() {
		t.Fatalf("a health run before its time: %s", at)
	}
	s.tick(t)
	at, err := s.pool.LastHealth()
	if err != nil || !at.Equal(s.clock.Now()) || healthClass.Load() != sftpClassHealth {
		t.Fatalf("health run at %s (now %s) on %v: %v", at, s.clock.Now(), healthClass.Load(), err)
	}
	if state := s.pool.State(); state.Health.Idle != 1 || state.Read.Waiting != sftpPoolQueueLimit || s.dial.mostOpen(sftpClassHealth) != 1 {
		t.Fatalf("state after the health run: %+v", state)
	}
	s.tick(t)
	if pings := s.dial.made()[2].pings.Load(); pings != 2 || s.dial.count() != 3 {
		t.Errorf("%d pings on the health connection, %d dials", pings, s.dial.count())
	}
	close(releases[sftpClassRead])
	close(releases[sftpClassWrite])
	wg.Wait()
	if err := errors.Join(<-helds[sftpClassRead], <-helds[sftpClassWrite]); err != nil || wrong.Load() != 0 {
		t.Fatalf("%v, %d calls on a connection of another class", err, wrong.Load())
	}
}

func TestSFTPPoolTimedHealthRunGoesAheadOfHealthCalls(t *testing.T) {
	var mu sync.Mutex
	var order []string
	note := func(name string) {
		mu.Lock()
		defer mu.Unlock()
		order = append(order, name)
	}
	s := newSFTPPoolFake(t, sftpPoolOptions{Health: func(context.Context, sftpPoolConn) error { note("timer"); return nil }})
	release, held := s.hold(t, sftpClassHealth)
	called := make(chan error, 1)
	go func() {
		called <- s.pool.Do(context.Background(), sftpClassHealth, func(context.Context, sftpPoolConn) error { note("call"); return nil })
	}()
	sftpPoolFakeWait(t, "the health call waits", func() bool { return s.pool.State().Health.Waiting == 1 })
	sftpPoolFakeWait(t, "the health timer is set", func() bool { return s.clock.Timers() == 1 })
	s.clock.Advance(sftpPoolHealthEvery)
	sftpPoolFakeWait(t, "the timed run waits too", func() bool { return s.pool.State().Health.Waiting == 2 })
	close(release)
	if err := errors.Join(<-held, <-called); err != nil {
		t.Fatal(err)
	}
	sftpPoolFakeWait(t, "the timed run ended", func() bool { at, _ := s.pool.LastHealth(); return !at.IsZero() })
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(order, []string{"timer", "call"}) || s.dial.count() != 1 {
		t.Fatalf("order %v with %d dials", order, s.dial.count())
	}
}

func TestSFTPPoolClosesIdleConnectionsAfterTwoMinutes(t *testing.T) {
	s := newSFTPPoolFake(t, sftpPoolOptions{})
	for _, class := range []sftpConnClass{sftpClassRead, sftpClassWrite} {
		if err := s.pool.Do(context.Background(), class, sftpPoolFakeNothing); err != nil {
			t.Fatal(err)
		}
	}
	for range 3 {
		s.tick(t)
	}
	if state := s.pool.State(); state.Read.Idle != 1 || state.Write.Idle != 1 || state.Health.Idle != 1 {
		t.Fatalf("after 90 s: %+v", state)
	}
	s.tick(t)
	state := s.pool.State()
	if state.Read.Idle != 0 || state.Write.Idle != 0 || state.Health.Idle != 1 || state.State != "ok" {
		t.Fatalf("after 2 min: %+v", state)
	}
	if s.dial.openNow(sftpClassRead) != 0 || s.dial.openNow(sftpClassWrite) != 0 || s.dial.openNow(sftpClassHealth) != 1 {
		t.Fatalf("idle connections stayed open")
	}
}

func TestSFTPPoolCloseEndsEveryCallAndGoroutine(t *testing.T) {
	start := runtime.NumGoroutine()
	dial, clock := newSFTPPoolFakeDial(), newSFTPPoolFakeClock()
	pool := newSFTPPool(sftpPoolOptions{Dial: dial.Dial, Clock: clock, Read: 1, CallTimeout: 5 * time.Second})
	if state := pool.State(); state.State != "idle" || runtime.NumGoroutine() > start {
		t.Fatalf("a pool that was never used: %+v", state)
	}
	s := &sftpPoolFakeSetup{pool: pool, dial: dial, clock: clock}
	_, held := s.hold(t, sftpClassRead) // never released: only Close ends it
	if err := pool.Do(context.Background(), sftpClassWrite, sftpPoolFakeNothing); err != nil {
		t.Fatal(err)
	}
	waiters := make(chan error, 5)
	for range 5 {
		go func() { waiters <- pool.Do(context.Background(), sftpClassRead, sftpPoolFakeNothing) }()
	}
	sftpPoolFakeWait(t, "five calls wait", func() bool { return pool.State().Read.Waiting == 5 })
	if err := pool.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	for range 5 {
		if err := <-waiters; !errors.Is(err, errSFTPPoolClosed) {
			t.Errorf("a waiter at Close: %v", err)
		}
	}
	if err := <-held; !errors.Is(err, errSFTPPoolClosed) {
		t.Errorf("the running call at Close: %v", err)
	}
	for i, conn := range dial.made() {
		if !conn.isClosed() {
			t.Errorf("connection %d (%s) stayed open", i, conn.class)
		}
	}
	sftpPoolFakeWait(t, "every goroutine ended", func() bool { return runtime.NumGoroutine() <= start })
	if err := pool.Close(context.Background()); err != nil {
		t.Errorf("second Close: %v", err)
	}
	if err := pool.Do(context.Background(), sftpClassRead, sftpPoolFakeNothing); !errors.Is(err, errSFTPPoolClosed) {
		t.Errorf("Do after Close: %v", err)
	}
	if dial.count() != 2 || clock.Timers() != 0 {
		t.Errorf("%d dials, %d timers left", dial.count(), clock.Timers())
	}
}

func TestSFTPPoolStateHoldsOnlyCountsAndShortText(t *testing.T) {
	long := strings.Repeat("é", 400)
	for name, scrub := range map[string]func(error) string{
		"own scrub":     func(error) string { return long },
		"default scrub": nil,
	} {
		t.Run(name, func(t *testing.T) {
			s := newSFTPPoolFake(t, sftpPoolOptions{Scrub: scrub})
			s.dial.failWith(func(int, sftpConnClass) error { return errors.New(long) })
			if err := s.pool.Do(context.Background(), sftpClassRead, sftpPoolFakeNothing); err == nil {
				t.Fatal("the dial did not fail")
			}
			state := s.pool.State()
			text := state.Read.LastError
			if text == "" || len(text) > 300 || !utf8.ValidString(text) {
				t.Fatalf("last error of %d bytes, valid %v", len(text), utf8.ValidString(text))
			}
			if state.State != "down" || state.Read.Reconnecting != 0 || state.Read.InUse != 0 || state.Write.LastError != "" {
				t.Fatalf("state: %+v", state)
			}
		})
	}
}
