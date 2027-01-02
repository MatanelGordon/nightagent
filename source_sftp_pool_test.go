package main

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"sync"
	syncatomic "sync/atomic"
	"testing"
	"time"
)

func TestSFTPPoolKeepsEveryClassInsideItsSize(t *testing.T) {
	s := newSFTPPoolFake(t, sftpPoolOptions{})
	classes := []sftpConnClass{sftpClassRead, sftpClassWrite, sftpClassHealth}
	var wrong, served syncatomic.Int32
	var wg sync.WaitGroup
	for i := range 200 {
		class := classes[i%3]
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := s.pool.Do(context.Background(), class, func(_ context.Context, conn sftpPoolConn) error {
				if conn.(*sftpPoolFakeConn).class != class {
					wrong.Add(1)
				}
				runtime.Gosched()
				return nil
			})
			switch {
			case err == nil:
				served.Add(1)
			case !errors.Is(err, errSFTPPoolBusy):
				t.Errorf("Do(%s): %v", class, err)
			}
		}()
	}
	wg.Wait()
	if wrong.Load() != 0 || served.Load() == 0 {
		t.Fatalf("%d calls got a connection of another class, %d were served", wrong.Load(), served.Load())
	}
	for class, size := range map[sftpConnClass]int{sftpClassRead: 3, sftpClassWrite: 2, sftpClassHealth: 1} {
		if most := s.dial.mostOpen(class); most < 1 || most > size {
			t.Errorf("%s: %d connections were open at once, the size is %d", class, most, size)
		}
	}
	state := s.pool.State()
	if state.State != "ok" || state.Read.Size != 3 || state.Write.Size != 2 || state.Health.Size != 1 || state.Read.InUse != 0 {
		t.Errorf("state after the calls: %+v", state)
	}
}

func TestSFTPPoolServesWaitersInArrivalOrder(t *testing.T) {
	s := newSFTPPoolFake(t, sftpPoolOptions{Write: 1})
	release, held := s.hold(t, sftpClassWrite)
	var mu sync.Mutex
	var order []int
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := s.pool.Do(context.Background(), sftpClassWrite, func(context.Context, sftpPoolConn) error {
				mu.Lock()
				defer mu.Unlock()
				order = append(order, i)
				return nil
			})
			if err != nil {
				t.Errorf("waiter %d: %v", i, err)
			}
		}()
		sftpPoolFakeWait(t, "the waiter is in the line", func() bool { return s.pool.State().Write.Waiting == i+1 })
	}
	close(release)
	wg.Wait()
	if err := <-held; err != nil {
		t.Fatal(err)
	}
	want := make([]int, 20)
	for i := range want {
		want[i] = i
	}
	if !slices.Equal(order, want) {
		t.Fatalf("order %v, want %v", order, want)
	}
	if s.dial.count() != 1 {
		t.Errorf("%d dials for a class of one connection", s.dial.count())
	}
}

func TestSFTPPoolRefusesThe65thWaiter(t *testing.T) {
	s := newSFTPPoolFake(t, sftpPoolOptions{Read: 1})
	release, held := s.hold(t, sftpClassRead)
	var wg sync.WaitGroup
	for range sftpPoolQueueLimit {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := s.pool.Do(context.Background(), sftpClassRead, sftpPoolFakeNothing); err != nil {
				t.Errorf("a waiter inside the limit: %v", err)
			}
		}()
	}
	sftpPoolFakeWait(t, "64 calls wait", func() bool { return s.pool.State().Read.Waiting == sftpPoolQueueLimit })
	began := time.Now()
	err := s.pool.Do(context.Background(), sftpClassRead, sftpPoolFakeNothing)
	if !errors.Is(err, errSFTPPoolBusy) || time.Since(began) > time.Second {
		t.Fatalf("the 65th waiter got %v after %s", err, time.Since(began))
	}
	if err := s.pool.Do(context.Background(), sftpClassWrite, sftpPoolFakeNothing); err != nil {
		t.Errorf("a full read line stopped a write: %v", err)
	}
	close(release)
	wg.Wait()
	if err := <-held; err != nil {
		t.Fatal(err)
	}
}

func TestSFTPPoolDeadlineInTheLineKeepsTheOrder(t *testing.T) {
	s := newSFTPPoolFake(t, sftpPoolOptions{Read: 1})
	release, held := s.hold(t, sftpClassRead)
	var mu sync.Mutex
	var order []string
	var wg sync.WaitGroup
	queue := func(name string, ctx context.Context, want error) {
		wg.Add(1)
		waiting := s.pool.State().Read.Waiting
		go func() {
			defer wg.Done()
			err := s.pool.Do(ctx, sftpClassRead, func(context.Context, sftpPoolConn) error {
				mu.Lock()
				defer mu.Unlock()
				order = append(order, name)
				return nil
			})
			if !errors.Is(err, want) {
				t.Errorf("%s: %v, want %v", name, err, want)
			}
			if want != nil && !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("%s: %v does not wrap the deadline", name, err)
			}
		}()
		sftpPoolFakeWait(t, name+" is in the line", func() bool { return s.pool.State().Read.Waiting > waiting })
	}
	short, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	queue("first", context.Background(), nil)
	queue("late", short, errSFTPPoolWait)
	queue("last", context.Background(), nil)
	sftpPoolFakeWait(t, "the late call left the line", func() bool { return s.pool.State().Read.Waiting == 2 })
	close(release)
	wg.Wait()
	if err := <-held; err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(order, []string{"first", "last"}) {
		t.Fatalf("order %v", order)
	}
}

func TestSFTPPoolClosesTheConnectionOfACallPastItsDeadline(t *testing.T) {
	s := newSFTPPoolFake(t, sftpPoolOptions{CallTimeout: 30 * time.Millisecond})
	var first *sftpPoolFakeConn
	err := s.pool.Do(context.Background(), sftpClassRead, func(_ context.Context, conn sftpPoolConn) error {
		first = conn.(*sftpPoolFakeConn)
		<-first.gone // deaf to its context, as a read on a hung server is
		return errors.New("the read ended with the connection")
	})
	if !errors.Is(err, context.DeadlineExceeded) || !first.isClosed() {
		t.Fatalf("err %v, connection closed %v", err, first.isClosed())
	}
	if state := s.pool.State().Read; state.Idle != 0 || state.InUse != 0 {
		t.Fatalf("the late connection was kept: %+v", state)
	}
	err = s.pool.Do(context.Background(), sftpClassRead, func(_ context.Context, conn sftpPoolConn) error {
		if conn.(*sftpPoolFakeConn) == first {
			return errors.New("the closed connection was handed out again")
		}
		return nil
	})
	if err != nil || s.dial.count() != 2 {
		t.Fatalf("next call: %v after %d dials", err, s.dial.count())
	}
}

func TestSFTPPoolRedialsADeadIdleConnection(t *testing.T) {
	s := newSFTPPoolFake(t, sftpPoolOptions{})
	if err := s.pool.Do(context.Background(), sftpClassRead, sftpPoolFakeNothing); err != nil {
		t.Fatal(err)
	}
	old := s.dial.made()[0]
	old.dead.Store(true)
	if err := s.pool.Do(context.Background(), sftpClassRead, sftpPoolFakeNothing); err != nil {
		t.Fatal(err)
	}
	if s.dial.count() != 2 || !old.isClosed() || s.dial.openNow(sftpClassRead) != 1 {
		t.Fatalf("%d dials, old closed %v, %d open", s.dial.count(), old.isClosed(), s.dial.openNow(sftpClassRead))
	}
	err := s.pool.Do(context.Background(), sftpClassRead, func(_ context.Context, conn sftpPoolConn) error {
		conn.(*sftpPoolFakeConn).dead.Store(true)
		return nil
	})
	if err != nil || s.pool.State().Read.Idle != 0 {
		t.Fatalf("a connection that died in the call was kept: %v, %+v", err, s.pool.State().Read)
	}
}

// sftpPoolFakeBackoff checks that the gate stays shut for exactly each step and that nothing dials meanwhile.
func sftpPoolFakeBackoff(t *testing.T, s *sftpPoolFakeSetup, cause error, steps ...time.Duration) {
	t.Helper()
	for i, step := range steps {
		dials := s.dial.count()
		s.clock.Advance(step - time.Nanosecond)
		s.settle(t)
		for _, class := range []sftpConnClass{sftpClassRead, sftpClassWrite, sftpClassHealth} {
			err := s.pool.Do(context.Background(), class, sftpPoolFakeNothing)
			if !errors.Is(err, errSFTPPoolDown) || !errors.Is(err, cause) {
				t.Fatalf("step %d (%s), %s inside the wait: %v", i, step, class, err)
			}
		}
		if s.dial.count() != dials {
			t.Fatalf("step %d (%s): %d dials while the gate was shut", i, step, s.dial.count()-dials)
		}
		if state := s.pool.State(); state.State != "down" || !state.Read.RetryAt.Equal(s.clock.Now().Add(time.Nanosecond)) {
			t.Fatalf("step %d (%s): state %+v", i, step, state)
		}
		s.clock.Advance(time.Nanosecond)
		s.settle(t)
		// The one dial after the wait is this call's, or the health run's when its timer fell on the same moment.
		err := s.pool.Do(context.Background(), sftpClassRead, sftpPoolFakeNothing)
		if !errors.Is(err, cause) || s.dial.count() != dials+1 {
			t.Fatalf("step %d (%s), after the wait: %v with %d dials", i, step, err, s.dial.count()-dials)
		}
	}
}

func TestSFTPPoolBackoffDoublesToOneMinute(t *testing.T) {
	s := newSFTPPoolFake(t, sftpPoolOptions{})
	refused := errors.New("connection refused")
	s.dial.failWith(func(int, sftpConnClass) error { return refused })
	if err := s.pool.Do(context.Background(), sftpClassRead, sftpPoolFakeNothing); !errors.Is(err, refused) {
		t.Fatal(err)
	}
	sec := time.Second
	sftpPoolFakeBackoff(t, s, refused, sec, 2*sec, 4*sec, 8*sec, 16*sec, 32*sec, 60*sec, 60*sec)

	s.dial.failWith(nil)
	s.clock.Advance(time.Minute)
	s.settle(t)
	if err := s.pool.Do(context.Background(), sftpClassRead, sftpPoolFakeNothing); err != nil {
		t.Fatal(err)
	}
	if state := s.pool.State(); state.State != "ok" || state.Read.LastError != "" || !state.Read.RetryAt.IsZero() {
		t.Fatalf("state after the first success: %+v", state)
	}
	for _, conn := range s.dial.made() {
		conn.dead.Store(true)
	}
	s.dial.failWith(func(int, sftpConnClass) error { return refused })
	if err := s.pool.Do(context.Background(), sftpClassRead, sftpPoolFakeNothing); !errors.Is(err, refused) {
		t.Fatal(err)
	}
	sftpPoolFakeBackoff(t, s, refused, sec, 2*sec)
}

func TestSFTPPoolBackoffAfterARefusedSignIn(t *testing.T) {
	for _, cause := range []error{errSFTPSignIn, errSFTPHostKey} {
		t.Run(cause.Error(), func(t *testing.T) {
			s := newSFTPPoolFake(t, sftpPoolOptions{})
			s.dial.failWith(func(int, sftpConnClass) error { return fmt.Errorf("sources.drop: %w", cause) })
			if err := s.pool.Do(context.Background(), sftpClassWrite, sftpPoolFakeNothing); !errors.Is(err, cause) {
				t.Fatal(err)
			}
			sec, minute := time.Second, time.Minute
			sftpPoolFakeBackoff(t, s, cause, 30*sec, minute, 2*minute, 4*minute, 8*minute, 10*minute, 10*minute)
			// At the cap one hour holds six waits, so six sign-ins.
			dials := s.dial.count()
			for range 60 {
				s.clock.Advance(minute)
				s.settle(t)
				for range 5 {
					if err := s.pool.Do(context.Background(), sftpClassRead, sftpPoolFakeNothing); !errors.Is(err, cause) {
						t.Fatal(err)
					}
				}
			}
			if got := s.dial.count() - dials; got > 6 {
				t.Fatalf("%d sign-ins in one hour at the cap", got)
			}
		})
	}
}

func TestSFTPPoolHostKeyMismatchClosesIdleConnections(t *testing.T) {
	s := newSFTPPoolFake(t, sftpPoolOptions{Scrub: func(error) string { return "the host key is not the saved one" }})
	one, heldOne := s.hold(t, sftpClassRead)
	two, heldTwo := s.hold(t, sftpClassRead)
	close(one)
	close(two)
	if err := errors.Join(<-heldOne, <-heldTwo, s.pool.Do(context.Background(), sftpClassHealth, sftpPoolFakeNothing)); err != nil {
		t.Fatal(err)
	}
	if state := s.pool.State(); state.Read.Idle != 2 || state.Health.Idle != 1 {
		t.Fatalf("before the mismatch: %+v", state)
	}
	s.dial.failWith(func(int, sftpConnClass) error { return fmt.Errorf("sources.drop.host_key: %w", errSFTPHostKey) })
	err := s.pool.Do(context.Background(), sftpClassWrite, sftpPoolFakeNothing)
	if !errors.Is(err, errSFTPHostKey) {
		t.Fatalf("the reconnect: %v", err)
	}
	for i, conn := range s.dial.made() {
		if !conn.isClosed() {
			t.Errorf("connection %d (%s) stayed open after the mismatch", i, conn.class)
		}
	}
	state := s.pool.State()
	if state.State != "down" || state.Write.LastError != "the host key is not the saved one" || state.Read.Idle != 0 || state.Health.Idle != 0 {
		t.Fatalf("state after the mismatch: %+v", state)
	}
	if want := s.clock.Now().Add(sftpPoolRefusedFirst); !state.Write.RetryAt.Equal(want) || !state.Write.LastErrorAt.Equal(s.clock.Now()) {
		t.Errorf("retry at %s, error at %s", state.Write.RetryAt, state.Write.LastErrorAt)
	}
	dials := s.dial.count()
	err = s.pool.Do(context.Background(), sftpClassRead, sftpPoolFakeNothing)
	if !errors.Is(err, errSFTPPoolDown) || !errors.Is(err, errSFTPHostKey) || s.dial.count() != dials {
		t.Fatalf("a read after the mismatch: %v, %d dials", err, s.dial.count()-dials)
	}
}

func TestSFTPPoolSessionLimit(t *testing.T) {
	s := newSFTPPoolFake(t, sftpPoolOptions{})
	s.dial.failWith(func(n int, _ sftpConnClass) error {
		if n == 3 {
			return fmt.Errorf("open a session: %w", errSFTPSessionLimit)
		}
		return nil
	})
	one, heldOne := s.hold(t, sftpClassRead)
	two, heldTwo := s.hold(t, sftpClassRead)
	third := make(chan error, 1)
	go func() { third <- s.pool.Do(context.Background(), sftpClassRead, sftpPoolFakeNothing) }()
	sftpPoolFakeWait(t, "the third call waits for an open connection", func() bool { return s.pool.State().Read.Waiting == 1 })
	state := s.pool.State()
	if state.State != "limited" || sftpPoolFakeLimit(state.Read) != 2 || state.Read.InUse != 2 || state.Read.LastError == "" {
		t.Fatalf("state at the limit: %+v", state)
	}
	if want := s.clock.Now().Add(time.Minute); !state.Read.RetryAt.Equal(want) {
		t.Errorf("growth is tried at %s, want %s", state.Read.RetryAt, want)
	}
	if err := s.pool.Do(context.Background(), sftpClassWrite, sftpPoolFakeNothing); err != nil {
		t.Errorf("a write while the read class is limited: %v", err)
	}
	close(one)
	if err := errors.Join(<-heldOne, <-third); err != nil {
		t.Fatalf("calls on the two open connections: %v", err)
	}
	close(two)
	if err := <-heldTwo; err != nil {
		t.Fatal(err)
	}

	// Inside the minute three calls share the two connections and nothing dials.
	dials := s.dial.count()
	one, heldOne = s.hold(t, sftpClassRead)
	two, heldTwo = s.hold(t, sftpClassRead)
	go func() { third <- s.pool.Do(context.Background(), sftpClassRead, sftpPoolFakeNothing) }()
	sftpPoolFakeWait(t, "the third call waits again", func() bool { return s.pool.State().Read.Waiting == 1 })
	close(one)
	if err := errors.Join(<-heldOne, <-third); err != nil || s.dial.count() != dials {
		t.Fatalf("inside the minute: %v, %d dials", err, s.dial.count()-dials)
	}

	// After the minute the next call that finds both in use tries a third connection.
	s.clock.Advance(time.Minute)
	s.settle(t) // the health run of this minute opened the health connection
	one, heldOne = s.hold(t, sftpClassRead)
	if err := s.pool.Do(context.Background(), sftpClassRead, sftpPoolFakeNothing); err != nil {
		t.Fatal(err)
	}
	if state := s.pool.State(); s.dial.count() != dials+2 || sftpPoolFakeLimit(state.Read) != -1 || state.State != "ok" || s.dial.openNow(sftpClassRead) != 3 {
		t.Fatalf("after the growth: %d dials, %+v", s.dial.count()-dials, state)
	}
	close(one)
	close(two)
	if err := errors.Join(<-heldOne, <-heldTwo); err != nil {
		t.Fatal(err)
	}
}
