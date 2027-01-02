package main

import (
	"context"
	"errors"
	"sync"
	syncatomic "sync/atomic"
	"testing"
	"time"
)

// sftpPoolFakeClock is a clock the tests move by hand.
type sftpPoolFakeClock struct {
	mu     sync.Mutex
	now    time.Time
	timers map[int]sftpPoolFakeTimer
	next   int
}

type sftpPoolFakeTimer struct {
	at    time.Time
	fired chan time.Time
}

func newSFTPPoolFakeClock() *sftpPoolFakeClock {
	return &sftpPoolFakeClock{now: time.Date(2027, 1, 1, 3, 0, 0, 0, time.UTC), timers: map[int]sftpPoolFakeTimer{}}
}

func (c *sftpPoolFakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *sftpPoolFakeClock) After(d time.Duration) (<-chan time.Time, func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	id := c.next
	c.next++
	timer := sftpPoolFakeTimer{at: c.now.Add(d), fired: make(chan time.Time, 1)}
	c.timers[id] = timer
	return timer.fired, func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		delete(c.timers, id)
	}
}

func (c *sftpPoolFakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
	for id, timer := range c.timers {
		if !timer.at.After(c.now) {
			timer.fired <- c.now
			delete(c.timers, id)
		}
	}
}

func (c *sftpPoolFakeClock) Timers() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.timers)
}

// sftpPoolFakeConn is a connection that only counts.
type sftpPoolFakeConn struct {
	class sftpConnClass
	dial  *sftpPoolFakeDial
	dead  syncatomic.Bool
	pings syncatomic.Int32
	once  sync.Once
	gone  chan struct{} // closed by Close
}

func (c *sftpPoolFakeConn) Close() error {
	c.once.Do(func() {
		c.dial.closed(c.class)
		close(c.gone)
	})
	return nil
}

func (c *sftpPoolFakeConn) isClosed() bool {
	select {
	case <-c.gone:
		return true
	default:
		return false
	}
}

func (c *sftpPoolFakeConn) Dead() bool { return c.dead.Load() || c.isClosed() }

func (c *sftpPoolFakeConn) Ping(context.Context) error {
	c.pings.Add(1)
	if c.Dead() {
		return errors.New("the fake connection ended")
	}
	return nil
}

// sftpPoolFakeDial counts dials and open connections per class. fail decides the answer of a dial
// from its number (1 is the first dial of the pool) and class.
type sftpPoolFakeDial struct {
	mu    sync.Mutex
	fail  func(n int, class sftpConnClass) error
	dials int
	open  map[sftpConnClass]int
	most  map[sftpConnClass]int
	conns []*sftpPoolFakeConn
	held  map[int]chan struct{} // dials that wait until the test lets them go
}

// holdDial makes dial n wait, whatever its context says, until the returned channel is closed.
func (d *sftpPoolFakeDial) holdDial(n int) chan struct{} {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.held == nil {
		d.held = map[int]chan struct{}{}
	}
	d.held[n] = make(chan struct{})
	return d.held[n]
}

func newSFTPPoolFakeDial() *sftpPoolFakeDial {
	return &sftpPoolFakeDial{open: map[sftpConnClass]int{}, most: map[sftpConnClass]int{}}
}

func (d *sftpPoolFakeDial) Dial(_ context.Context, class sftpConnClass) (sftpPoolConn, error) {
	d.mu.Lock()
	d.dials++
	n := d.dials
	wait := d.held[n]
	d.mu.Unlock()
	if wait != nil {
		<-wait
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.fail != nil {
		if err := d.fail(n, class); err != nil {
			return nil, err
		}
	}
	conn := &sftpPoolFakeConn{class: class, dial: d, gone: make(chan struct{})}
	d.conns = append(d.conns, conn)
	d.open[class]++
	d.most[class] = max(d.most[class], d.open[class])
	return conn, nil
}

func (d *sftpPoolFakeDial) closed(class sftpConnClass) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.open[class]--
}

func (d *sftpPoolFakeDial) failWith(fail func(n int, class sftpConnClass) error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.fail = fail
}

func (d *sftpPoolFakeDial) count() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.dials
}

func (d *sftpPoolFakeDial) openNow(class sftpConnClass) int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.open[class]
}

func (d *sftpPoolFakeDial) mostOpen(class sftpConnClass) int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.most[class]
}

func (d *sftpPoolFakeDial) made() []*sftpPoolFakeConn {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]*sftpPoolFakeConn(nil), d.conns...)
}

// sftpPoolFakeSetup is a pool on a fake dial and a fake clock, closed when the test ends.
type sftpPoolFakeSetup struct {
	pool  sftpPooler
	dial  *sftpPoolFakeDial
	clock *sftpPoolFakeClock
}

func newSFTPPoolFake(t *testing.T, opts sftpPoolOptions) *sftpPoolFakeSetup {
	t.Helper()
	setup := &sftpPoolFakeSetup{dial: newSFTPPoolFakeDial(), clock: newSFTPPoolFakeClock()}
	opts.Dial, opts.Clock = setup.dial.Dial, setup.clock
	if opts.CallTimeout == 0 {
		opts.CallTimeout = 5 * time.Second
	}
	setup.pool = newSFTPPool(opts)
	t.Cleanup(func() {
		if err := setup.pool.Close(context.Background()); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	return setup
}

// sftpPoolFakeWait polls until ok holds; the pool has no hook that tells a test what it reached.
func sftpPoolFakeWait(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(1500 * time.Millisecond); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("never reached: %s", what)
}

// sftpPoolFakeHold starts one call that keeps a connection of the class until release is closed.
func (s *sftpPoolFakeSetup) hold(t *testing.T, class sftpConnClass) (release chan struct{}, done chan error) {
	t.Helper()
	release, done = make(chan struct{}), make(chan error, 1)
	started := make(chan struct{})
	go func() {
		done <- s.pool.Do(context.Background(), class, func(ctx context.Context, conn sftpPoolConn) error {
			close(started)
			select {
			case <-release:
				return nil
			case <-conn.(*sftpPoolFakeConn).gone:
				return errors.New("the fake connection was closed under the call")
			}
		})
	}()
	select {
	case <-started:
	case err := <-done:
		t.Fatalf("the holding call ended early: %v", err)
	case <-time.After(1500 * time.Millisecond):
		t.Fatal("the holding call never started")
	}
	return release, done
}

// settle waits until the health goroutine is back at its timer, so that it dials at a known moment.
func (s *sftpPoolFakeSetup) settle(t *testing.T) {
	t.Helper()
	sftpPoolFakeWait(t, "the health timer is set", func() bool { return s.clock.Timers() == 1 })
}

// tick moves the clock one health period on and waits until the health goroutine is back at its timer.
func (s *sftpPoolFakeSetup) tick(t *testing.T) {
	t.Helper()
	sftpPoolFakeWait(t, "the health timer is set", func() bool { return s.clock.Timers() == 1 })
	before, _ := s.pool.LastHealth()
	s.clock.Advance(sftpPoolHealthEvery)
	sftpPoolFakeWait(t, "the health run ended", func() bool {
		at, _ := s.pool.LastHealth()
		return at.After(before) && s.clock.Timers() == 1
	})
}

func sftpPoolFakeNothing(context.Context, sftpPoolConn) error { return nil }

// sftpPoolFakeLimit is the limit of a class in a state, or -1 when the class is not limited.
func sftpPoolFakeLimit(class sftpPoolClassState) int {
	if class.LimitedTo == nil {
		return -1
	}
	return *class.LimitedTo
}
