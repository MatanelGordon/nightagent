package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"
)

// sftpPoolSignIns notes when the fake server refused a sign-in, from the start of the test.
type sftpPoolSignIns struct {
	mu sync.Mutex
	at []time.Duration
}

func (r *sftpPoolSignIns) times() []time.Duration {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.at)
}

// refuse makes the server refuse every sign-in but the dials of other, which end as it says.
func (s *sftpPoolFakeSetup) refuse(other map[int]error) *sftpPoolSignIns {
	noted, began := &sftpPoolSignIns{}, s.clock.Now()
	s.dial.failWith(func(n int, _ sftpConnClass) error {
		if err, ok := other[n]; ok {
			return err
		}
		noted.mu.Lock()
		defer noted.mu.Unlock()
		noted.at = append(noted.at, s.clock.Now().Sub(began))
		return fmt.Errorf("sources.drop: %w", errSFTPSignIn)
	})
	return noted
}

// sftpPoolRefusedBeside holds the first dial, a read, while the server refuses the sign-in of a write.
func sftpPoolRefusedBeside(t *testing.T, held error) (s *sftpPoolFakeSetup, noted *sftpPoolSignIns, release chan struct{}, read chan error) {
	t.Helper()
	s = newSFTPPoolFake(t, sftpPoolOptions{})
	release = s.dial.holdDial(1)
	noted = s.refuse(map[int]error{1: held})
	read = make(chan error, 1)
	go func() { read <- s.pool.Do(context.Background(), sftpClassRead, sftpPoolFakeNothing) }()
	sftpPoolFakeWait(t, "the first dial is on its way", func() bool { return s.pool.State().Read.Reconnecting == 1 })
	if err := s.pool.Do(context.Background(), sftpClassWrite, sftpPoolFakeNothing); !errors.Is(err, errSFTPSignIn) {
		t.Errorf("the write with a refused sign-in: %v", err)
	}
	state := s.pool.State()
	if want := s.clock.Now().Add(sftpPoolRefusedFirst); state.State != "down" || !state.Write.RetryAt.Equal(want) {
		t.Errorf("a refused sign-in beside a dial on its way: retry at %s, want %s, state %q", state.Write.RetryAt, want, state.State)
	}
	s.settle(t) // the health timer counts from this moment, before the test moves the clock
	return s, noted, release, read
}

// A stalled dial does not make a wrong password cheap: the sign-ins keep the long waits.
func TestSFTPPoolRefusedSignInBesideAStalledDialWaitsLong(t *testing.T) {
	s, noted, release, read := sftpPoolRefusedBeside(t, errors.New("connection reset"))
	for range 8 * 60 {
		s.clock.Advance(time.Second)
		s.settle(t) // the timed health run signs in like a call does
		if err := s.pool.Do(context.Background(), sftpClassWrite, sftpPoolFakeNothing); !errors.Is(err, errSFTPSignIn) {
			t.Fatalf("a write with a refused sign-in: %v", err)
		}
	}
	sec := time.Second
	if got, want := noted.times(), []time.Duration{0, 30 * sec, 90 * sec, 210 * sec, 450 * sec}; !slices.Equal(got, want) {
		t.Errorf("sign-ins at %v, want %v", got, want)
	}
	close(release)
	if err := <-read; err == nil {
		t.Error("the stalled dial gave a connection")
	}
}

// The dial on its way signs in after all: the refusal was about places, so the wait is over.
func TestSFTPPoolSignInThatSucceedsOpensTheGateOfARefusedOne(t *testing.T) {
	s, _, release, read := sftpPoolRefusedBeside(t, nil)
	close(release)
	if err := <-read; err != nil {
		t.Fatalf("the call whose dial signed in: %v", err)
	}
	state := s.pool.State()
	if state.State != "ok" || state.Read.Idle != 1 || s.dial.made()[0].isClosed() {
		t.Fatalf("the connection that signed in was not kept: %+v", state)
	}
	for _, class := range []sftpPoolClassState{state.Read, state.Write, state.Health} {
		if class.LastError != "" || !class.LastErrorAt.IsZero() || !class.RetryAt.IsZero() {
			t.Fatalf("the refusal is still shown: %+v", class)
		}
	}
	s.dial.failWith(nil)
	dials := s.dial.count()
	if err := s.pool.Do(context.Background(), sftpClassWrite, sftpPoolFakeNothing); err != nil || s.dial.count() != dials+1 {
		t.Fatalf("the next write: %v, %d dials", err, s.dial.count()-dials)
	}
}

// The dial on its way fails for another reason: that says nothing about the refused sign-in.
func TestSFTPPoolOrdinaryFailureDoesNotShortenTheWaitOfARefusedSignIn(t *testing.T) {
	s, noted, release, read := sftpPoolRefusedBeside(t, errors.New("connection reset"))
	retry := s.pool.State().Write.RetryAt
	close(release)
	if err := <-read; err == nil || errors.Is(err, errSFTPSignIn) {
		t.Fatalf("the held dial: %v", err)
	}
	if got := s.pool.State().Write.RetryAt; !got.Equal(retry) {
		t.Fatalf("the wait ends at %s, want %s as before", got, retry)
	}
	for range 30 {
		s.clock.Advance(time.Second)
		s.settle(t)
		if err := s.pool.Do(context.Background(), sftpClassWrite, sftpPoolFakeNothing); !errors.Is(err, errSFTPPoolDown) {
			t.Fatalf("a write inside the wait: %v", err)
		}
	}
	if got, want := noted.times(), []time.Duration{0, 30 * time.Second}; !slices.Equal(got, want) {
		t.Fatalf("sign-ins at %v, want %v", got, want)
	}
}

// sftpPoolYielded is a pool whose idle health connection just gave way to a read, and whose second
// dial for that read ended with redial too.
func sftpPoolYielded(t *testing.T, redial error, later map[int]error) *sftpPoolFakeSetup {
	t.Helper()
	s := newSFTPPoolFake(t, sftpPoolOptions{})
	if err := s.pool.Do(context.Background(), sftpClassHealth, sftpPoolFakeNothing); err != nil {
		t.Fatal(err)
	}
	ends := map[int]error{3: redial}
	for n, err := range later {
		ends[n] = err
	}
	s.refuse(ends)
	if err := s.pool.Do(context.Background(), sftpClassRead, sftpPoolFakeNothing); !errors.Is(err, redial) {
		t.Fatalf("the read whose second dial failed too: %v", err)
	}
	if !s.dial.made()[0].isClosed() || s.dial.count() != 3 {
		t.Fatalf("the health connection did not give way, or %d dials", s.dial.count())
	}
	return s
}

// A server that frees the place of the health connection slowly refuses the next sign-in too. That
// is no wrong password yet, so the source is back after a second and not after half a minute.
func TestSFTPPoolRedialAfterTheHealthConnectionGaveWay(t *testing.T) {
	refused := fmt.Errorf("sources.drop: %w", errSFTPSignIn)
	t.Run("the place is free a second later", func(t *testing.T) {
		s := sftpPoolYielded(t, refused, map[int]error{4: nil})
		if got, want := s.pool.State().Read.RetryAt, s.clock.Now().Add(time.Second); !got.Equal(want) {
			t.Fatalf("retry at %s, want %s", got, want)
		}
		s.clock.Advance(time.Second)
		s.settle(t)
		if err := s.pool.Do(context.Background(), sftpClassRead, sftpPoolFakeNothing); err != nil {
			t.Fatalf("the read after the second: %v", err)
		}
		if state := s.pool.State(); state.State == "down" || state.Read.Idle != 1 || s.dial.count() != 4 {
			t.Fatalf("after the read: %+v, %d dials", state, s.dial.count())
		}
	})
	t.Run("the password is wrong", func(t *testing.T) {
		s := sftpPoolYielded(t, refused, nil)
		s.clock.Advance(time.Second)
		s.settle(t)
		if err := s.pool.Do(context.Background(), sftpClassRead, sftpPoolFakeNothing); !errors.Is(err, errSFTPSignIn) || s.dial.count() != 4 {
			t.Fatalf("the read after the second: %v, %d dials", err, s.dial.count())
		}
		if got, want := s.pool.State().Read.RetryAt, s.clock.Now().Add(sftpPoolRefusedFirst); !got.Equal(want) {
			t.Fatalf("retry at %s, want %s", got, want)
		}
	})
	t.Run("another host key", func(t *testing.T) {
		s := sftpPoolYielded(t, fmt.Errorf("sources.drop.host_key: %w", errSFTPHostKey), nil)
		if got, want := s.pool.State().Read.RetryAt, s.clock.Now().Add(sftpPoolRefusedFirst); !got.Equal(want) {
			t.Fatalf("retry at %s, want %s", got, want)
		}
	})
}
