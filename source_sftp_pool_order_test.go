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

func TestSFTPPoolACallKeepsItsPlaceAfterARefusedDial(t *testing.T) {
	s := newSFTPPoolFake(t, sftpPoolOptions{Read: 3})
	s.dial.failWith(func(n int, _ sftpConnClass) error {
		if n == 2 || n == 3 {
			return fmt.Errorf("open a session: %w", errSFTPSessionLimit)
		}
		return nil
	})
	release, held := s.hold(t, sftpClassRead)
	two, three := s.dial.holdDial(2), s.dial.holdDial(3)
	var mu sync.Mutex
	var order []string
	done := make(chan error, 2)
	call := func(name string, dialling int) {
		go func() {
			done <- s.pool.Do(context.Background(), sftpClassRead, func(context.Context, sftpPoolConn) error {
				mu.Lock()
				defer mu.Unlock()
				order = append(order, name)
				return nil
			})
		}()
		sftpPoolFakeWait(t, name+" dials", func() bool { return s.pool.State().Read.Reconnecting == dialling })
	}
	call("first", 1)
	call("second", 2)
	close(two) // the dial of the earlier call is refused first
	sftpPoolFakeWait(t, "the first call waits", func() bool { return s.pool.State().Read.Waiting == 1 })
	close(three)
	sftpPoolFakeWait(t, "both calls wait", func() bool { return s.pool.State().Read.Waiting == 2 })
	close(release)
	if err := errors.Join(<-held, <-done, <-done); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(order, []string{"first", "second"}) || s.dial.count() != 3 {
		t.Fatalf("order %v with %d dials", order, s.dial.count())
	}
}

func TestSFTPPoolACallThatDialsHoldsAPlaceInTheLine(t *testing.T) {
	s := newSFTPPoolFake(t, sftpPoolOptions{Read: 2})
	s.dial.failWith(func(n int, _ sftpConnClass) error {
		if n == 2 {
			return fmt.Errorf("open a session: %w", errSFTPSessionLimit)
		}
		return nil
	})
	release, held := s.hold(t, sftpClassRead)
	two := s.dial.holdDial(2)
	dialler := make(chan error, 1)
	go func() { dialler <- s.pool.Do(context.Background(), sftpClassRead, sftpPoolFakeNothing) }()
	sftpPoolFakeWait(t, "the second call dials", func() bool { return s.pool.State().Read.Reconnecting == 1 })
	results := make(chan error, sftpPoolQueueLimit)
	for i := range sftpPoolQueueLimit {
		go func() { results <- s.pool.Do(context.Background(), sftpClassRead, sftpPoolFakeNothing) }()
		if i < sftpPoolQueueLimit-1 {
			sftpPoolFakeWait(t, "the next call waits", func() bool { return s.pool.State().Read.Waiting == i+1 })
		}
	}
	// 63 calls wait and one dials: the line of 64 is full.
	select {
	case err := <-results:
		if !errors.Is(err, errSFTPPoolBusy) {
			t.Fatalf("the call past the bound: %v", err)
		}
	case <-time.After(1500 * time.Millisecond):
		t.Fatalf("the call past the bound was let into the line: %+v", s.pool.State().Read)
	}
	close(two)
	sftpPoolFakeWait(t, "the refused call is back in the line", func() bool {
		state := s.pool.State().Read
		return state.Reconnecting == 0 && state.Waiting == sftpPoolQueueLimit
	})
	close(release)
	if err := errors.Join(<-held, <-dialler); err != nil {
		t.Fatal(err)
	}
	for range sftpPoolQueueLimit - 1 {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	if state := s.pool.State(); state.Read.Waiting != 0 || s.dial.count() != 2 {
		t.Fatalf("state %+v after %d dials", state, s.dial.count())
	}
}
