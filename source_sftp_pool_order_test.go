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

// sftpPoolLineResult is the end of one acquire call that a test started.
type sftpPoolLineResult struct {
	name string
	err  error
}

// acquireCall starts one acquire in the line of a class, as a Do call does, and reports to out when
// it ended. A call that got a slot reports first and gives the slot back, so the order of the
// reports is the order of service.
func (s *sftpPoolFakeSetup) acquireCall(ctx context.Context, class sftpConnClass, name string, order *uint64, again bool, out chan<- sftpPoolLineResult) {
	p := s.pool.(*sftpPool)
	go func() {
		lease, err := p.acquire(ctx, p.classes[class], func(error) {}, order, again)
		out <- sftpPoolLineResult{name, err}
		if lease != nil {
			p.giveBack(lease)
		}
	}()
}

func (s *sftpPoolFakeSetup) waiting(class sftpConnClass) int {
	state := s.pool.State()
	switch class {
	case sftpClassWrite:
		return state.Write.Waiting
	case sftpClassHealth:
		return state.Health.Waiting
	}
	return state.Read.Waiting
}

func sftpPoolLineNext(t *testing.T, out <-chan sftpPoolLineResult) sftpPoolLineResult {
	t.Helper()
	select {
	case result := <-out:
		return result
	case <-time.After(2 * time.Second):
		t.Fatal("no call ended")
	}
	return sftpPoolLineResult{}
}

// sftpPoolLineOfAGivenUpCall holds the only slot of the class, lets calls of an earlier arrival wait, then lets one call wait and give up, so
// that its arrival number is taken and its place is free: the call that comes back with that number
// is the one whose dial was refused.
func sftpPoolLineOfAGivenUpCall(t *testing.T, class sftpConnClass, before int) (s *sftpPoolFakeSetup, release chan struct{}, held chan error, out chan sftpPoolLineResult, earlier *uint64) {
	t.Helper()
	s = newSFTPPoolFake(t, sftpPoolOptions{Read: 1})
	release, held = s.hold(t, class)
	out = make(chan sftpPoolLineResult, 2*sftpPoolQueueLimit+8)
	for i := range before {
		s.acquireCall(context.Background(), class, fmt.Sprintf("earlier %d", i), new(uint64), false, out)
		sftpPoolFakeWait(t, "an earlier call waits", func() bool { return s.waiting(class) == i+1 })
	}
	earlier = new(uint64)
	ctx, giveUp := context.WithCancel(context.Background())
	s.acquireCall(ctx, class, "first try", earlier, false, out)
	sftpPoolFakeWait(t, "the first try waits", func() bool { return s.waiting(class) == before+1 })
	giveUp()
	if result := sftpPoolLineNext(t, out); !errors.Is(result.err, errSFTPPoolWait) {
		t.Fatalf("the first try ended with %v", result.err)
	}
	sftpPoolFakeWait(t, "the first try left the line", func() bool { return s.waiting(class) == before })
	return s, release, held, out, earlier
}

func TestSFTPPoolARefusedCallGoesAheadOfTheCallsThatCameAfterIt(t *testing.T) {
	s := newSFTPPoolFake(t, sftpPoolOptions{Read: 2})
	s.dial.failWith(func(n int, _ sftpConnClass) error {
		if n == 2 {
			return fmt.Errorf("open a session: %w", errSFTPSessionLimit)
		}
		return nil
	})
	release, held := s.hold(t, sftpClassRead)
	two := s.dial.holdDial(2)
	var mu sync.Mutex
	var order []string
	done := make(chan error, 3)
	call := func(name string, reached func() bool) {
		go func() {
			done <- s.pool.Do(context.Background(), sftpClassRead, func(context.Context, sftpPoolConn) error {
				mu.Lock()
				defer mu.Unlock()
				order = append(order, name)
				return nil
			})
		}()
		sftpPoolFakeWait(t, name, reached)
	}
	call("refused", func() bool { return s.pool.State().Read.Reconnecting == 1 })
	call("late one", func() bool { return s.pool.State().Read.Waiting == 1 })
	call("late two", func() bool { return s.pool.State().Read.Waiting == 2 })
	close(two) // the dial is refused while two calls that came after it already wait
	sftpPoolFakeWait(t, "the refused call waits again", func() bool {
		state := s.pool.State().Read
		return state.Reconnecting == 0 && state.Waiting == 3
	})
	close(release)
	if err := errors.Join(<-held, <-done, <-done, <-done); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(order, []string{"refused", "late one", "late two"}) || s.dial.count() != 2 {
		t.Fatalf("order %v with %d dials", order, s.dial.count())
	}
}

func TestSFTPPoolACallThatWaitsAgainStaysBehindOnlyTheTimedHealthRun(t *testing.T) {
	s, release, held, out, earlier := sftpPoolLineOfAGivenUpCall(t, sftpClassHealth, 1)
	for i, name := range []string{"later one", "later two"} {
		s.acquireCall(context.Background(), sftpClassHealth, name, new(uint64), false, out)
		sftpPoolFakeWait(t, name+" waits", func() bool { return s.waiting(sftpClassHealth) == i+2 })
	}
	s.acquireCall(context.Background(), sftpClassHealth, "timed run", nil, false, out)
	sftpPoolFakeWait(t, "the timed run waits", func() bool { return s.waiting(sftpClassHealth) == 4 })
	s.acquireCall(context.Background(), sftpClassHealth, "waits again", earlier, true, out)
	sftpPoolFakeWait(t, "the call waits again", func() bool { return s.waiting(sftpClassHealth) == 5 })
	close(release)
	if err := <-held; err != nil {
		t.Fatal(err)
	}
	var order []string
	for range 5 {
		result := sftpPoolLineNext(t, out)
		if result.err != nil {
			t.Fatalf("%s: %v", result.name, result.err)
		}
		order = append(order, result.name)
	}
	// Behind the timed run and the call that arrived before it, ahead of the two that arrived after it.
	if want := []string{"timed run", "earlier 0", "waits again", "later one", "later two"}; !slices.Equal(order, want) {
		t.Fatalf("order %v, want %v", order, want)
	}
}

func TestSFTPPoolACallThatWaitsAgainIsNeverRefusedByTheBound(t *testing.T) {
	s, release, held, out, earlier := sftpPoolLineOfAGivenUpCall(t, sftpClassRead, 0)
	for i := range sftpPoolQueueLimit {
		s.acquireCall(context.Background(), sftpClassRead, fmt.Sprintf("late %02d", i), new(uint64), false, out)
		sftpPoolFakeWait(t, "a late call waits", func() bool { return s.waiting(sftpClassRead) == i+1 })
	}
	// The line of 64 is full: a new call is refused, at once.
	s.acquireCall(context.Background(), sftpClassRead, "new", new(uint64), false, out)
	if result := sftpPoolLineNext(t, out); result.name != "new" || !errors.Is(result.err, errSFTPPoolBusy) {
		t.Fatalf("a new call at the bound: %+v", result)
	}
	s.acquireCall(context.Background(), sftpClassRead, "waits again", earlier, true, out)
	sftpPoolFakeWait(t, "the call waits again past the bound", func() bool { return s.waiting(sftpClassRead) == sftpPoolQueueLimit+1 })
	// The line is still bounded: the call that came back does not open it to new ones.
	s.acquireCall(context.Background(), sftpClassRead, "newer", new(uint64), false, out)
	if result := sftpPoolLineNext(t, out); result.name != "newer" || !errors.Is(result.err, errSFTPPoolBusy) {
		t.Fatalf("a new call after the return: %+v", result)
	}
	close(release)
	if err := <-held; err != nil {
		t.Fatal(err)
	}
	if first := sftpPoolLineNext(t, out); first.name != "waits again" || first.err != nil {
		t.Fatalf("first served: %+v", first)
	}
	for range sftpPoolQueueLimit {
		if result := sftpPoolLineNext(t, out); result.err != nil {
			t.Fatalf("%s: %v", result.name, result.err)
		}
	}
}

func TestSFTPPoolACallThatGivesUpWhileItWaitsAgainLeavesTheOthersInPlace(t *testing.T) {
	s, release, held, out, earlier := sftpPoolLineOfAGivenUpCall(t, sftpClassRead, 0)
	for i, name := range []string{"later one", "later two"} {
		s.acquireCall(context.Background(), sftpClassRead, name, new(uint64), false, out)
		sftpPoolFakeWait(t, name+" waits", func() bool { return s.waiting(sftpClassRead) == i+1 })
	}
	ctx, giveUp := context.WithCancelCause(context.Background())
	s.acquireCall(ctx, sftpClassRead, "waits again", earlier, true, out)
	sftpPoolFakeWait(t, "the call waits again", func() bool { return s.waiting(sftpClassRead) == 3 })
	giveUp(errors.New("the time of the call ended"))
	result := sftpPoolLineNext(t, out)
	if result.name != "waits again" || !errors.Is(result.err, errSFTPPoolWait) {
		t.Fatalf("the call that gave up: %+v", result)
	}
	sftpPoolFakeWait(t, "the line has two calls", func() bool { return s.waiting(sftpClassRead) == 2 })
	close(release)
	if err := <-held; err != nil {
		t.Fatal(err)
	}
	var order []string
	for range 2 {
		served := sftpPoolLineNext(t, out)
		if served.err != nil {
			t.Fatalf("%s: %v", served.name, served.err)
		}
		order = append(order, served.name)
	}
	if !slices.Equal(order, []string{"later one", "later two"}) {
		t.Fatalf("order %v", order)
	}
}

func TestSFTPPoolACallThatWaitsAgainKeepsItsOwnTimeLimit(t *testing.T) {
	dial, clock := newSFTPPoolFakeDial(), newSFTPPoolFakeClock()
	var mu sync.Mutex
	var limits []time.Time
	note := func(ctx context.Context) {
		limit, ok := ctx.Deadline()
		if !ok {
			t.Error("a context without a time limit")
		}
		mu.Lock()
		defer mu.Unlock()
		limits = append(limits, limit)
	}
	s := &sftpPoolFakeSetup{dial: dial, clock: clock}
	s.pool = newSFTPPool(sftpPoolOptions{
		Read: 2, CallTimeout: time.Minute, Clock: clock,
		Dial: func(ctx context.Context, class sftpConnClass) (sftpPoolConn, error) {
			note(ctx)
			return dial.Dial(ctx, class)
		},
	})
	t.Cleanup(func() {
		if err := s.pool.Close(context.Background()); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	dial.failWith(func(n int, _ sftpConnClass) error {
		if n == 2 {
			return fmt.Errorf("open a session: %w", errSFTPSessionLimit)
		}
		return nil
	})
	release, held := s.hold(t, sftpClassRead)
	two := dial.holdDial(2)
	done := make(chan error, 1)
	go func() {
		done <- s.pool.Do(context.Background(), sftpClassRead, func(ctx context.Context, _ sftpPoolConn) error {
			note(ctx)
			return nil
		})
	}()
	sftpPoolFakeWait(t, "the call dials", func() bool { return s.pool.State().Read.Reconnecting == 1 })
	close(two)
	sftpPoolFakeWait(t, "the call waits again", func() bool { return s.pool.State().Read.Waiting == 1 })
	close(release)
	if err := errors.Join(<-held, <-done); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	// The dial of the holder, the refused dial of the call, and the call itself after it waited again.
	if len(limits) != 3 || !limits[1].Equal(limits[2]) {
		t.Fatalf("time limits %v: the call got a new one after it waited again", limits)
	}
}

// sftpPoolSlowCloseConn is a fake connection whose Close returns only when wait is closed, after
// the connection itself is closed. The pool closes a connection that gave way with no lock held, so
// the call that caused it is held in the short time between its refused dial and its return to the line.
type sftpPoolSlowCloseConn struct {
	*sftpPoolFakeConn
	wait <-chan struct{}
}

func (c *sftpPoolSlowCloseConn) Close() error {
	err := c.sftpPoolFakeConn.Close()
	<-c.wait
	return err
}

// The line counts the dialling call, so 64 calls that wait can meet a call that comes back only in
// the time between its refused dial and its return: there it no longer counts as dialling, and one
// more call is let in. Do must then ask for the exception (attempt > 0), or the call loses its place.
func TestSFTPPoolACallThatComesBackThroughDoIsNeverRefusedByTheBound(t *testing.T) {
	dial, clock := newSFTPPoolFakeDial(), newSFTPPoolFakeClock()
	closeHealth := make(chan struct{})
	s := &sftpPoolFakeSetup{dial: dial, clock: clock}
	s.pool = newSFTPPool(sftpPoolOptions{
		Read: 1, CallTimeout: 30 * time.Second, Clock: clock,
		Dial: func(ctx context.Context, class sftpConnClass) (sftpPoolConn, error) {
			conn, err := dial.Dial(ctx, class)
			if err != nil || class != sftpClassHealth {
				return conn, err
			}
			return &sftpPoolSlowCloseConn{sftpPoolFakeConn: conn.(*sftpPoolFakeConn), wait: closeHealth}, nil
		},
	})
	t.Cleanup(func() {
		if err := s.pool.Close(context.Background()); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	dial.allow(1, errSFTPSessionLimit)
	if err := s.pool.Do(context.Background(), sftpClassHealth, sftpPoolFakeNothing); err != nil {
		t.Fatal(err)
	}
	// The read of the call is refused while the health connection holds the only place: the health
	// connection gives way, and the call waits again.
	refused, three := dial.holdDial(2), dial.holdDial(3)
	// A failed test must not leave the held dials and the held close behind: Close would wait for them.
	t.Cleanup(func() {
		for _, held := range []chan struct{}{refused, three, closeHealth} {
			select {
			case <-held:
			default:
				close(held)
			}
		}
	})
	var mu sync.Mutex
	var order []string
	done := make(chan sftpPoolLineResult, sftpPoolQueueLimit+2)
	call := func(name string) {
		go func() {
			err := s.pool.Do(context.Background(), sftpClassRead, func(context.Context, sftpPoolConn) error {
				mu.Lock()
				defer mu.Unlock()
				order = append(order, name)
				return nil
			})
			done <- sftpPoolLineResult{name, err}
		}()
	}
	call("back")
	sftpPoolFakeWait(t, "the call dials", func() bool { return s.pool.State().Read.Reconnecting == 1 })
	for i := range sftpPoolQueueLimit - 1 {
		call(fmt.Sprintf("late %02d", i))
		sftpPoolFakeWait(t, "a late call waits", func() bool { return s.pool.State().Read.Waiting == i+1 })
	}
	call("refused")
	if result := sftpPoolLineNext(t, done); result.name != "refused" || !errors.Is(result.err, errSFTPPoolBusy) {
		t.Fatalf("a call at the bound: %+v", result)
	}
	close(refused)
	// The first late call dials now, and the call that came back is held in the close of the health
	// connection: the line has room for one call, and this one takes it.
	sftpPoolFakeWait(t, "a late call dials", func() bool { return dial.count() == 3 })
	sftpPoolFakeWait(t, "the line has room", func() bool {
		state := s.pool.State().Read
		return state.Reconnecting == 1 && state.Waiting == sftpPoolQueueLimit-2
	})
	call("extra")
	sftpPoolFakeWait(t, "the extra call waits", func() bool { return s.pool.State().Read.Waiting == sftpPoolQueueLimit-1 })
	close(closeHealth)
	sftpPoolFakeWait(t, "the call that came back waits again", func() bool {
		select {
		case result := <-done:
			t.Fatalf("the call that came back ended at once: %+v", result)
		default:
		}
		return s.pool.State().Read.Waiting == sftpPoolQueueLimit
	})
	close(three)
	for range sftpPoolQueueLimit + 1 {
		if result := sftpPoolLineNext(t, done); result.err != nil {
			t.Fatalf("%s: %v", result.name, result.err)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if len(order) != sftpPoolQueueLimit+1 || order[0] != "late 00" || order[1] != "back" || dial.count() != 3 {
		t.Fatalf("order %v with %d dials", order[:min(len(order), 3)], dial.count())
	}
}
