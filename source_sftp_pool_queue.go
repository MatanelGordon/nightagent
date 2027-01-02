package main

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

// sftpPoolClass is one class of connections with its own slots and its own queue.
type sftpPoolClass struct {
	name     sftpConnClass
	size     int
	busy     int // calls that hold a slot: dialling or running
	dialling int
	idle     []sftpPoolIdle
	queue    []*sftpPoolTicket // first come first served

	limited  bool // the server refused more than limit connections
	limit    int
	trial    bool // one call is trying to grow past the limit
	growAt   time.Time
	growStep time.Duration
	cause    error // last dial error, for the calls that fail fast

	lastError   string
	lastErrorAt time.Time
}

type sftpPoolIdle struct {
	conn  sftpPoolConn
	epoch int
	since time.Time
}

// sftpPoolLease is the slot one call holds. conn is nil while the call still has to dial.
type sftpPoolLease struct {
	class   *sftpPoolClass
	conn    sftpPoolConn
	cancel  context.CancelCauseFunc
	epoch   int
	gateSeq int
	probe   bool // the one dial after the gate opened
	trial   bool // a dial past the session limit
	once    sync.Once

	// Set and read only by the goroutine of the call: the health connection gave way after this
	// dial failed, and this is the one dial after that.
	gaveWay, afterYield bool
}

// shut closes the connection of the call once, whoever asks first: the deadline, Close or the release.
func (l *sftpPoolLease) shut() {
	l.once.Do(func() { _ = l.conn.Close() })
}

// sftpPoolGrant is the answer to a waiting call: a lease, an error, or wait.
type sftpPoolGrant struct {
	lease *sftpPoolLease
	err   error
	wait  bool
}

type sftpPoolTicket struct {
	ready  chan struct{}
	cancel context.CancelCauseFunc
	grant  sftpPoolGrant
	order  uint64 // arrival of its call; 0 is the timed health run, ahead of every call
}

// sftpPoolGate is the pool-wide wait after a failed connect. While it is shut nothing dials.
type sftpPoolGate struct {
	until             time.Time // zero: nothing failed since the last success
	ordinary, refused time.Duration
	lastRefused       bool
	cause             error
	probing           bool
	seq               int
}

// allow says whether a dial may start now. After a wait only one dial at a time tries the server.
func (g *sftpPoolGate) allow(now time.Time) (probe, ok bool) {
	if g.until.IsZero() {
		return false, true
	}
	if now.Before(g.until) || g.probing {
		return false, false
	}
	return true, true
}

// shut starts the next, longer wait. A dial that began before the gate was last shut belongs to
// the same round and does not lengthen the wait again.
func (g *sftpPoolGate) shut(refused bool, cause error, now time.Time, seq int) {
	if seq != g.seq && now.Before(g.until) && (!refused || g.lastRefused) {
		return
	}
	step, first, limit := &g.ordinary, sftpPoolBackoffFirst, sftpPoolBackoffMax
	if refused {
		step, first, limit = &g.refused, sftpPoolRefusedFirst, sftpPoolRefusedMax
	}
	if *step == 0 {
		*step = first
	} else {
		*step = min(*step*2, limit)
	}
	g.until, g.cause, g.lastRefused = now.Add(*step), cause, refused
	g.seq++
}

func (g *sftpPoolGate) reset() { *g = sftpPoolGate{seq: g.seq + 1} }

// open counts the connections of the class that are open: in use, or idle and not ended.
func (c *sftpPoolClass) open(epoch int) int {
	open := c.busy - c.dialling
	for _, idle := range c.idle {
		if idle.epoch == epoch && !idle.conn.Dead() {
			open++
		}
	}
	return open
}

func (c *sftpPoolClass) dropIdleLocked(shut []sftpPoolConn) []sftpPoolConn {
	for _, idle := range c.idle {
		shut = append(shut, idle.conn)
	}
	c.idle = nil
	return shut
}

func (p *sftpPool) openLocked() int {
	open := 0
	for _, c := range p.classes {
		open += c.open(p.epoch)
	}
	return open
}

func sftpPoolDrop(conns []sftpPoolConn) {
	for _, conn := range conns {
		_ = conn.Close() // thrown away: nobody is left to act on its close error
	}
}

// acquire gets a slot of the class, waiting in line when none is free. order is the place of the
// call in the line: 0 for the timed health run, which goes ahead of every call, and the arrival
// number for a Do call, which keeps it when it comes back after a refused dial (again).
func (p *sftpPool) acquire(ctx context.Context, c *sftpPoolClass, cancel context.CancelCauseFunc, order *uint64, again bool) (*sftpPoolLease, error) {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil, errSFTPPoolClosed
	}
	p.startHealthLocked()
	if order != nil && *order == 0 {
		p.arrivals++
		*order = p.arrivals
	}
	place := uint64(0)
	if order != nil {
		place = *order
	}
	var shut []sftpPoolConn
	var ticket *sftpPoolTicket
	grant := sftpPoolGrant{wait: true}
	if len(c.queue) == 0 || c.queue[0].order > place {
		grant, shut = p.takeLocked(c, p.clock.Now(), shut)
	}
	switch {
	case grant.lease != nil:
		grant.lease.cancel = cancel
		p.leases[grant.lease] = struct{}{}
	case grant.wait && order != nil && !again && len(c.queue)+c.dialling >= sftpPoolQueueLimit:
		// A call that dials may come back into the line, so it holds a place of the bound.
		grant = sftpPoolGrant{err: errSFTPPoolBusy}
	case grant.wait:
		ticket = &sftpPoolTicket{ready: make(chan struct{}), cancel: cancel, order: place}
		at := len(c.queue)
		for at > 0 && c.queue[at-1].order > place {
			at--
		}
		c.queue = append(c.queue[:at:at], append([]*sftpPoolTicket{ticket}, c.queue[at:]...)...)
	}
	p.mu.Unlock()
	sftpPoolDrop(shut)
	if ticket != nil {
		select {
		case <-ticket.ready:
			grant = ticket.grant
		case <-ctx.Done():
			grant = p.leaveQueue(c, ticket)
		}
	}
	if grant.err != nil {
		return nil, grant.err
	}
	if ctx.Err() != nil {
		if grant.lease != nil {
			p.giveBack(grant.lease)
		}
		return nil, fmt.Errorf("%w: %w", errSFTPPoolWait, context.Cause(ctx))
	}
	return grant.lease, nil
}

// leaveQueue takes a ticket out of the line without touching the order of the others.
func (p *sftpPool) leaveQueue(c *sftpPoolClass, ticket *sftpPoolTicket) sftpPoolGrant {
	p.mu.Lock()
	defer p.mu.Unlock()
	select {
	case <-ticket.ready:
		return ticket.grant // granted at the same moment; the caller gives it back
	default:
	}
	for i, queued := range c.queue {
		if queued == ticket {
			c.queue = append(c.queue[:i:i], c.queue[i+1:]...)
			break
		}
	}
	return sftpPoolGrant{}
}

// giveBack returns a slot that its call can no longer use.
func (p *sftpPool) giveBack(lease *sftpPoolLease) {
	now := p.clock.Now()
	c := lease.class
	p.mu.Lock()
	c.busy--
	delete(p.leases, lease)
	if lease.conn == nil {
		p.endDialLocked(lease)
	} else if !p.closed {
		c.idle = append(c.idle, sftpPoolIdle{conn: lease.conn, epoch: lease.epoch, since: now})
	}
	closed := p.closed
	shut := p.dispatchLocked(c, now, nil)
	p.mu.Unlock()
	if closed && lease.conn != nil {
		lease.shut()
	}
	sftpPoolDrop(shut)
}

func (p *sftpPool) endDialLocked(lease *sftpPoolLease) {
	lease.class.dialling--
	if lease.probe {
		p.gate.probing = false
	}
	if lease.trial {
		lease.class.trial = false
	}
}

// takeLocked decides what the call at the head of the line gets: an idle connection, the right to
// dial, an error at once, or wait. A call only waits while another call of its class holds a slot.
func (p *sftpPool) takeLocked(c *sftpPoolClass, now time.Time, shut []sftpPoolConn) (sftpPoolGrant, []sftpPoolConn) {
	for len(c.idle) > 0 {
		last := c.idle[len(c.idle)-1]
		c.idle = c.idle[:len(c.idle)-1]
		if last.epoch != p.epoch || last.conn.Dead() {
			shut = append(shut, last.conn)
			continue
		}
		c.busy++
		return sftpPoolGrant{lease: &sftpPoolLease{class: c, conn: last.conn, epoch: last.epoch}}, shut
	}
	limit, trial := c.size, false
	if c.limited {
		limit = c.limit
		// A class with nothing open does not wait for its growth time while the health connection
		// holds a place at the server: the trial makes the health connection give way.
		due := !now.Before(c.growAt) || (limit == 0 && p.healthCanYieldLocked(c))
		if c.busy >= limit && limit < c.size && !c.trial && due {
			limit, trial = limit+1, true
		}
	}
	if c.busy >= limit {
		if c.busy == 0 {
			return sftpPoolGrant{err: fmt.Errorf("%w: %w", errSFTPPoolDown, c.cause)}, shut
		}
		return sftpPoolGrant{wait: true}, shut
	}
	probe, ok := p.gate.allow(now)
	if !ok {
		if c.busy > 0 {
			return sftpPoolGrant{wait: true}, shut
		}
		return sftpPoolGrant{err: fmt.Errorf("%w: %w", errSFTPPoolDown, p.gate.cause)}, shut
	}
	c.busy++
	c.dialling++
	c.trial = c.trial || trial
	p.gate.probing = p.gate.probing || probe
	return sftpPoolGrant{lease: &sftpPoolLease{class: c, probe: probe, trial: trial, gateSeq: p.gate.seq, epoch: p.epoch}}, shut
}

// dispatchLocked serves the line from its head for as long as something can be decided.
func (p *sftpPool) dispatchLocked(c *sftpPoolClass, now time.Time, shut []sftpPoolConn) []sftpPoolConn {
	for len(c.queue) > 0 && !p.closed {
		var grant sftpPoolGrant
		grant, shut = p.takeLocked(c, now, shut)
		if grant.wait {
			break
		}
		ticket := c.queue[0]
		c.queue = c.queue[1:]
		if grant.lease != nil {
			grant.lease.cancel = ticket.cancel
			p.leases[grant.lease] = struct{}{}
		}
		ticket.grant = grant
		close(ticket.ready)
	}
	return shut
}

// dialled books the end of a dial. again means the call may wait for an open connection instead.
func (p *sftpPool) dialled(ctx context.Context, lease *sftpPoolLease, conn sftpPoolConn, err error) (again bool, _ error) {
	if err == nil && conn == nil {
		err = errors.New("the connect gave no connection")
	}
	now, text := p.clock.Now(), ""
	if err != nil {
		text = sftpPoolCut(p.scrub(err))
	}
	c := lease.class
	var shut []sftpPoolConn
	p.mu.Lock()
	p.endDialLocked(lease)
	if p.closed {
		if conn != nil {
			shut = append(shut, conn)
		}
		err = errSFTPPoolClosed
	}
	stale := err == nil && p.staleLocked(lease)
	if stale {
		shut = append(shut, conn)
		// The gate may be open again or shut for another reason by now.
		cause := p.gate.cause
		if !errors.Is(cause, errSFTPHostKey) {
			cause = errSFTPHostKey
		}
		err = fmt.Errorf("%w: %w", errSFTPPoolDown, cause)
	}
	if err != nil {
		c.busy--
		delete(p.leases, lease)
	}
	switch {
	case err == nil:
		lease.conn = conn
		p.gate.reset()
		for _, other := range p.classes {
			if other == c || !other.limited {
				other.lastError, other.lastErrorAt, other.cause = "", time.Time{}, nil
			}
		}
		switch {
		case lease.trial:
			c.limited, c.growStep = false, 0
		case c.limited:
			// The limit was counted while this dial was still on its way.
			c.limit = max(c.limit, c.open(p.epoch))
		}
	case p.closed, stale, errors.Is(ctx.Err(), context.Canceled):
		// The pool ended, the caller gave up or the dial is out of date; that says nothing new.
	default:
		again, shut = p.dialFailedLocked(c, lease, err, text, now, shut)
	}
	shut = p.dispatchLocked(c, now, shut)
	p.mu.Unlock()
	sftpPoolDrop(shut)
	return again, err
}

// dialFailedLocked turns a failed dial into the gate (nothing open, or the server showed another
// host key) or into a session limit of the class. A refused sign in while another connection of the
// pool is open counts as a session limit: a server that enforces its limit at the sign in looks the
// same, and the growth wait of the class bounds the sign-ins. With nothing open it counts as refused
// whatever else is dialling, or one stalled dial would make the tries of a wrong password cheap. If
// it was about places after all, the dial that took the place succeeds and opens the gate (dialled).
func (p *sftpPool) dialFailedLocked(c *sftpPoolClass, lease *sftpPoolLease, err error, text string, now time.Time, shut []sftpPoolConn) (bool, []sftpPoolConn) {
	c.lastError, c.lastErrorAt, c.cause = text, now, err
	hostKey := errors.Is(err, errSFTPHostKey)
	if hostKey {
		p.epoch++ // connections still in use are closed when their call ends
		for _, other := range p.classes {
			shut = other.dropIdleLocked(shut)
		}
	}
	open := p.openLocked()
	// The server may not have freed the place of the health connection yet, so the one dial after it
	// gave way waits like an ordinary failure. A wrong password is refused again at the next dial.
	refused := hostKey || (open == 0 && !lease.afterYield && errors.Is(err, errSFTPSignIn))
	if refused || open == 0 {
		p.gate.shut(refused, err, now, lease.gateSeq)
	}
	if hostKey || open == 0 {
		return false, shut
	}
	if c.open(p.epoch) == 0 && p.healthCanYieldLocked(c) {
		// The health connection may hold the only place the server gives: it is closed, and the
		// call dials once more. The class keeps its state, and a limited one may try at once.
		shut = p.healthYieldLocked(c, now, shut)
		lease.gaveWay = true
		if c.limited {
			c.growAt = now
		}
		return true, shut
	}
	switch {
	case !c.limited:
		c.growStep = sftpPoolGrowFirst
	case lease.trial:
		c.growStep = min(c.growStep*2, sftpPoolGrowMax)
	}
	c.limited, c.limit, c.growAt = true, c.open(p.epoch), now.Add(c.growStep)
	return c.limit > 0, shut
}
