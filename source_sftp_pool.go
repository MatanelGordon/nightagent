package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/pkg/sftp"
)

// Limits of the pool that the shared interface file does not name.
const (
	sftpPoolGrowFirst, sftpPoolGrowMax = time.Minute, 10 * time.Minute // next try to pass a session limit
	sftpPoolRequeues                   = 2                             // times one call waits again after a refused dial
	sftpPoolCallTimeout                = 30 * time.Second              // used when the options give none
	sftpPoolTextLimit                  = 300                           // bytes of error text in the state
)

// sftpPool is the connection pool of one SFTP source: three classes that never lend to each other.
// The mutex guards counts only; it is never held while dialling, closing or running a call.
// yieldStep is the wait of the health class after it gave way to a call; it doubles with every time.
type sftpPool struct {
	dial        sftpDialFunc
	clock       sftpClock
	health      func(ctx context.Context, conn sftpPoolConn) error
	scrub       func(error) string
	callTimeout time.Duration
	classes     map[sftpConnClass]*sftpPoolClass // fixed after newSFTPPool

	mu         sync.Mutex
	closed     bool
	leases     map[*sftpPoolLease]struct{} // calls that hold a slot
	gate       sftpPoolGate
	epoch      int // grows with every host key mismatch; older connections are not reused
	yieldStep  time.Duration
	yieldAt    time.Time
	healthAt   time.Time
	healthErr  error
	done       chan struct{}
	calls      int
	arrivals   uint64 // arrival numbers given to the calls, so that the line keeps their order
	drained    chan struct{}
	healthDone chan struct{} // nil until the first call started the health goroutine
}

// newSFTPPool builds the pool of one source. It opens nothing and starts nothing before the first Do.
func newSFTPPool(opts sftpPoolOptions) sftpPooler {
	pool := &sftpPool{
		dial:        opts.Dial,
		clock:       opts.Clock,
		health:      opts.Health,
		scrub:       opts.Scrub,
		callTimeout: opts.CallTimeout,
		leases:      map[*sftpPoolLease]struct{}{},
		done:        make(chan struct{}),
	}
	if pool.clock == nil {
		pool.clock = sftpPoolRealClock{}
	}
	if pool.health == nil {
		pool.health = func(ctx context.Context, conn sftpPoolConn) error { return conn.Ping(ctx) }
	}
	if pool.scrub == nil {
		pool.scrub = func(err error) string { return err.Error() }
	}
	if pool.callTimeout <= 0 {
		pool.callTimeout = sftpPoolCallTimeout
	}
	pool.classes = map[sftpConnClass]*sftpPoolClass{
		sftpClassRead:   {name: sftpClassRead, size: sftpPoolSize(opts.Read, sftpPoolReadDefault, sftpPoolReadMin, sftpPoolReadMax)},
		sftpClassWrite:  {name: sftpClassWrite, size: sftpPoolSize(opts.Write, sftpPoolWriteDefault, sftpPoolWriteMin, sftpPoolWriteMax)},
		sftpClassHealth: {name: sftpClassHealth, size: sftpPoolHealthSize},
	}
	return pool
}

// sftpPoolSize keeps a class inside its bounds; the settings refuse other numbers before this runs.
func sftpPoolSize(n, fallback, low, high int) int {
	if n == 0 {
		return fallback
	}
	return min(max(n, low), high)
}

// Do runs fn on one connection of the class. The deadline covers the queue, the dial and fn.
func (p *sftpPool) Do(ctx context.Context, class sftpConnClass, fn func(ctx context.Context, conn sftpPoolConn) error) error {
	return p.do(ctx, class, false, fn)
}

func (p *sftpPool) do(ctx context.Context, class sftpConnClass, first bool, fn func(ctx context.Context, conn sftpPoolConn) error) error {
	c, ok := p.classes[class]
	if !ok {
		return fmt.Errorf("the SFTP source has no connections of the class %q", class)
	}
	if p.dial == nil {
		return errors.New("the SFTP source has no way to connect")
	}
	if !p.enter() {
		return errSFTPPoolClosed
	}
	defer p.leave()
	base, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	call, stop := context.WithTimeout(base, p.callTimeout)
	defer stop()
	afterYield := false  // the health connection gave way to the last dial of this call
	order := new(uint64) // the arrival number of the call, kept across a refused dial
	if first {
		order = nil // the timed health run goes ahead of every call
	}
	for attempt := 0; ; attempt++ {
		lease, err := p.acquire(call, c, cancel, order, attempt > 0)
		if err != nil {
			return err
		}
		if lease.conn == nil {
			lease.afterYield = afterYield
			conn, err := p.dial(call, class)
			again, err := p.dialled(call, lease, conn, err)
			if err != nil {
				afterYield = lease.gaveWay
				if again && attempt < sftpPoolRequeues {
					continue // the server allows no further connection: wait for an open one
				}
				return err
			}
		}
		return p.run(call, lease, fn)
	}
}

// enter counts a call in: calls is the number of Do calls that did not return yet, and Close waits
// on drained until the last of them did.
func (p *sftpPool) enter() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return false
	}
	p.calls++
	return true
}

func (p *sftpPool) leave() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls--
	if p.calls == 0 && p.drained != nil {
		close(p.drained)
		p.drained = nil
	}
}

// staleLocked says whether a dial that just connected began before the host key changed. Such a
// connection is closed: it is no proof that the server is the saved one, and only the one dial after
// the wait of the gate may open the gate again. A sign-in that another one refused meanwhile does not
// make it stale: the same account signed in here, so the refusal was about places, and the wait ends.
func (p *sftpPool) staleLocked(lease *sftpPoolLease) bool { return lease.epoch != p.epoch }

// run calls fn and gives the slot back. A call that ended late has its connection closed under it.
func (p *sftpPool) run(ctx context.Context, lease *sftpPoolLease, fn func(ctx context.Context, conn sftpPoolConn) error) (err error) {
	stop := context.AfterFunc(ctx, lease.shut)
	finished := false
	defer func() { err = p.release(ctx, lease, stop() && finished, err) }()
	err = fn(ctx, lease.conn)
	finished = true
	return err
}

func (p *sftpPool) release(ctx context.Context, lease *sftpPoolLease, whole bool, err error) error {
	now := p.clock.Now()
	c := lease.class
	p.mu.Lock()
	c.busy--
	delete(p.leases, lease)
	closed := p.closed
	// A call can hear that the connection ended before Dead says so, and the next call
	// would get the same one.
	lost := lease.conn.Dead() || errors.Is(err, sftp.ErrSSHFxConnectionLost) || errors.Is(err, io.EOF)
	keep := whole && !closed && ctx.Err() == nil && lease.epoch == p.epoch && !lost
	if keep {
		c.idle = append(c.idle, sftpPoolIdle{conn: lease.conn, epoch: lease.epoch, since: now})
	}
	shut := p.dispatchLocked(c, now, nil)
	p.mu.Unlock()
	if !keep {
		lease.shut()
	}
	sftpPoolDrop(shut)
	switch {
	case err == nil:
		return nil
	case closed:
		return fmt.Errorf("%w: %w", errSFTPPoolClosed, err)
	case ctx.Err() != nil && !errors.Is(err, ctx.Err()):
		return fmt.Errorf("%w: %w", err, context.Cause(ctx))
	}
	return err
}

// State is the pool for the health row. It only counts under the mutex, so it never waits for I/O.
func (p *sftpPool) State() sftpPoolState {
	p.mu.Lock()
	defer p.mu.Unlock()
	state := sftpPoolState{
		Read:   p.classStateLocked(p.classes[sftpClassRead]),
		Write:  p.classStateLocked(p.classes[sftpClassWrite]),
		Health: p.classStateLocked(p.classes[sftpClassHealth]),
	}
	open, limited := p.openLocked(), false
	for _, c := range p.classes {
		limited = limited || c.limited
	}
	shut := !p.gate.until.IsZero()
	switch {
	case shut && (open == 0 || errors.Is(p.gate.cause, errSFTPHostKey)):
		state.State = "down"
	case shut || limited:
		state.State = "limited"
	case open > 0:
		state.State = "ok"
	default:
		state.State = "idle"
	}
	return state
}

func (p *sftpPool) classStateLocked(c *sftpPoolClass) sftpPoolClassState {
	state := sftpPoolClassState{
		Size:         c.size,
		InUse:        c.busy - c.dialling,
		Idle:         len(c.idle),
		Reconnecting: c.dialling,
		Waiting:      len(c.queue),
		LastError:    c.lastError,
		LastErrorAt:  c.lastErrorAt,
	}
	if c.limited {
		limit := c.limit // a copy: the field is guarded by the mutex, the state is not
		state.LimitedTo = &limit
		state.RetryAt = c.growAt
	}
	if !p.gate.until.IsZero() {
		state.RetryAt = p.gate.until
	}
	return state
}

// LastHealth is the result of the last timed health run.
func (p *sftpPool) LastHealth() (at time.Time, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.healthAt, p.healthErr
}

// Close ends the pool: waiters and running calls end with errSFTPPoolClosed, every connection is
// closed, and it returns when the health goroutine and every dial and call in flight ended, or ctx did.
func (p *sftpPool) Close(ctx context.Context) error {
	var shut []sftpPoolConn
	var running []*sftpPoolLease
	p.mu.Lock()
	if !p.closed {
		p.closed = true
		close(p.done)
		for _, c := range p.classes {
			for _, ticket := range c.queue {
				ticket.grant = sftpPoolGrant{err: errSFTPPoolClosed}
				close(ticket.ready)
			}
			c.queue = nil
			shut = c.dropIdleLocked(shut)
		}
		for lease := range p.leases {
			lease.cancel(errSFTPPoolClosed)
			if lease.conn != nil {
				running = append(running, lease)
			}
		}
	}
	if p.calls > 0 && p.drained == nil {
		p.drained = make(chan struct{})
	}
	healthDone, drained := p.healthDone, p.drained
	p.mu.Unlock()
	for _, lease := range running {
		lease.shut()
	}
	sftpPoolDrop(shut)
	for _, ended := range []<-chan struct{}{healthDone, drained} {
		if ended == nil {
			continue
		}
		select {
		case <-ended:
		case <-ctx.Done():
			return fmt.Errorf("the SFTP source did not close in time: %w", ctx.Err())
		}
	}
	return nil
}
