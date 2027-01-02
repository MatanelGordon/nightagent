package main

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

// allow makes the fake server refuse a connection past total open ones, with the error cause.
func (d *sftpPoolFakeDial) allow(total int, cause error) {
	d.failWith(func(int, sftpConnClass) error {
		open := 0
		for _, n := range d.open { // failWith's function runs under the mutex of the dial
			open += n
		}
		if open >= total {
			return fmt.Errorf("sources.drop: %w", cause)
		}
		return nil
	})
}

func TestSFTPPoolHealthGivesWayToACallWithNothingOpen(t *testing.T) {
	for _, class := range []sftpConnClass{sftpClassRead, sftpClassWrite} {
		t.Run(string(class), func(t *testing.T) {
			s := newSFTPPoolFake(t, sftpPoolOptions{})
			s.dial.allow(1, errSFTPSessionLimit)
			if err := s.pool.Do(context.Background(), sftpClassHealth, sftpPoolFakeNothing); err != nil {
				t.Fatal(err)
			}
			var used sftpConnClass
			err := s.pool.Do(context.Background(), class, func(_ context.Context, conn sftpPoolConn) error {
				used = conn.(*sftpPoolFakeConn).class
				return nil
			})
			if err != nil || used != class {
				t.Fatalf("the call at a server that allows one connection: %v on a %q connection", err, used)
			}
			// One health dial, one refused dial, one dial after the health connection was closed.
			if !s.dial.made()[0].isClosed() || s.dial.count() != 3 || s.dial.openNow(sftpClassHealth) != 0 {
				t.Fatalf("the health connection stayed open, or %d dials", s.dial.count())
			}
			state := s.pool.State()
			if state.State != "limited" || sftpPoolFakeLimit(state.Health) != 0 || state.Health.Idle != 0 || state.Health.LastError == "" {
				t.Fatalf("state after the health connection gave way: %+v", state)
			}
			if want := s.clock.Now().Add(time.Minute); !state.Health.RetryAt.Equal(want) {
				t.Errorf("the health class tries again at %s, want %s", state.Health.RetryAt, want)
			}
			// The timed run has no connection: it reports that, with its own time, not an old good run.
			s.tick(t)
			at, err := s.pool.LastHealth()
			if !errors.Is(err, errSFTPSessionLimit) || !at.Equal(s.clock.Now()) || s.dial.count() != 3 {
				t.Fatalf("health at %s (now %s): %v, %d dials", at, s.clock.Now(), err, s.dial.count())
			}
		})
	}
}

func TestSFTPPoolHealthInARunDoesNotGiveWay(t *testing.T) {
	s := newSFTPPoolFake(t, sftpPoolOptions{})
	s.dial.allow(1, errSFTPSessionLimit)
	release, held := s.hold(t, sftpClassHealth)
	if err := s.pool.Do(context.Background(), sftpClassRead, sftpPoolFakeNothing); !errors.Is(err, errSFTPSessionLimit) {
		t.Fatalf("a read while the health run holds the only connection: %v", err)
	}
	if s.dial.made()[0].isClosed() || s.dial.count() != 2 {
		t.Fatalf("the health connection was closed under its run, or %d dials", s.dial.count())
	}
	close(release)
	if err := <-held; err != nil {
		t.Fatal(err)
	}
	// The health connection is idle now: the limited read class does not wait for its growth time.
	if err := s.pool.Do(context.Background(), sftpClassRead, sftpPoolFakeNothing); err != nil {
		t.Fatalf("a read after the health run ended: %v", err)
	}
	if state := s.pool.State(); state.Read.Idle != 1 || state.Health.Idle != 0 || s.dial.count() != 4 {
		t.Fatalf("state %+v after %d dials", state, s.dial.count())
	}
}

func TestSFTPPoolAtAServerThatAllowsOneConnection(t *testing.T) {
	s := newSFTPPoolFake(t, sftpPoolOptions{})
	s.dial.allow(1, errSFTPSessionLimit)
	reads, healthy := 0, 0
	for i := range 64 { // 32 minutes of health timer, with a read every 3.5 minutes (past the idle close)
		if i%7 == 0 {
			if err := s.pool.Do(context.Background(), sftpClassRead, sftpPoolFakeNothing); err != nil {
				t.Fatalf("read %d after %d s: %v", reads, i*30, err)
			}
			reads++
		}
		s.tick(t)
		if at, err := s.pool.LastHealth(); err == nil {
			healthy++
		} else if !errors.Is(err, errSFTPSessionLimit) || !at.Equal(s.clock.Now()) {
			t.Fatalf("health after %d s at %s: %v", i*30, at, err)
		}
		if open := s.dial.openNow(sftpClassRead) + s.dial.openNow(sftpClassHealth); open > 1 {
			t.Fatalf("%d connections open at a server that allows one", open)
		}
	}
	// Every read costs at most a refused dial and a good one; the health class dials on its growth
	// timer, at most once a minute.
	if dials := s.dial.count(); dials > 2*reads+32 || healthy == 0 {
		t.Fatalf("%d dials for %d reads in 32 minutes, %d good health runs", dials, reads, healthy)
	}
	if state := s.pool.State(); state.State != "limited" && state.State != "ok" {
		t.Fatalf("state at the end: %+v", state)
	}
}

func TestSFTPPoolAtAServerThatAllowsTwoConnections(t *testing.T) {
	for _, order := range [][]sftpConnClass{
		{sftpClassRead, sftpClassHealth, sftpClassWrite},
		{sftpClassWrite, sftpClassHealth, sftpClassRead},
		{sftpClassRead, sftpClassWrite, sftpClassRead},
	} {
		t.Run(fmt.Sprint(order), func(t *testing.T) {
			s := newSFTPPoolFake(t, sftpPoolOptions{})
			s.dial.allow(2, errSFTPSessionLimit)
			for _, class := range order {
				if err := s.pool.Do(context.Background(), class, sftpPoolFakeNothing); err != nil {
					t.Fatalf("%s: %v", class, err)
				}
			}
			s.tick(t) // the health class finds both places taken and must leave them alone
			state := s.pool.State()
			if state.Read.Idle != 1 || state.Write.Idle != 1 || state.Health.Idle != 0 || state.State != "limited" {
				t.Fatalf("state: %+v", state)
			}
			for _, class := range []sftpConnClass{sftpClassRead, sftpClassWrite} {
				if err := s.pool.Do(context.Background(), class, sftpPoolFakeNothing); err != nil {
					t.Fatalf("%s on its open connection: %v", class, err)
				}
			}
		})
	}
}

func TestSFTPPoolRefusedSignInWithAConnectionOpenIsASessionLimit(t *testing.T) {
	s := newSFTPPoolFake(t, sftpPoolOptions{})
	s.dial.allow(1, errSFTPSignIn)
	release, held := s.hold(t, sftpClassRead)
	err := s.pool.Do(context.Background(), sftpClassWrite, sftpPoolFakeNothing)
	if !errors.Is(err, errSFTPSignIn) {
		t.Fatalf("the write past the limit: %v", err)
	}
	state := s.pool.State()
	if want := s.clock.Now().Add(time.Minute); state.State != "limited" || sftpPoolFakeLimit(state.Write) != 0 || !state.Write.RetryAt.Equal(want) {
		t.Fatalf("a refused sign in beside an open connection: %+v", state)
	}
	if !state.Read.RetryAt.IsZero() {
		t.Fatalf("the gate of the pool is shut while a connection works: %+v", state.Read)
	}
	// Inside the growth wait the class does not sign in again.
	dials := s.dial.count()
	if err = s.pool.Do(context.Background(), sftpClassWrite, sftpPoolFakeNothing); !errors.Is(err, errSFTPPoolDown) || s.dial.count() != dials {
		t.Fatalf("a write inside the growth wait: %v, %d dials", err, s.dial.count()-dials)
	}
	// The read class is not held back by a gate: a second read dials at once.
	s.dial.failWith(nil)
	if err = s.pool.Do(context.Background(), sftpClassRead, sftpPoolFakeNothing); err != nil || s.dial.count() != dials+1 {
		t.Fatalf("a read beside the limited write class: %v, %d dials", err, s.dial.count()-dials)
	}
	// One sign-in of a class per growth wait: after 1, 2, 4 and 8 minutes, then every 10. The write
	// and the health class each sign in at most 9 times in the first hour.
	s.dial.allow(1, errSFTPSignIn)
	dials = s.dial.count()
	for range 120 {
		s.tick(t)
		for range 3 {
			if err = s.pool.Do(context.Background(), sftpClassWrite, sftpPoolFakeNothing); !errors.Is(err, errSFTPSignIn) {
				t.Fatalf("a write with a refused sign in: %v", err)
			}
		}
	}
	if got := s.dial.count() - dials; got > 18 {
		t.Fatalf("%d sign-ins in one hour beside an open connection", got)
	}
	if state := s.pool.State(); state.State != "limited" || !state.Read.RetryAt.IsZero() {
		t.Fatalf("after the hour: %+v", state)
	}
	close(release)
	if err = <-held; err != nil {
		t.Fatal(err)
	}
}
