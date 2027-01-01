package main

import (
	"context"
	"fmt"
	"time"
	"unicode/utf8"
)

// sftpPoolRealClock is the clock of a pool outside the tests.
type sftpPoolRealClock struct{}

func (sftpPoolRealClock) Now() time.Time { return time.Now() }

func (sftpPoolRealClock) After(d time.Duration) (<-chan time.Time, func()) {
	timer := time.NewTimer(d)
	return timer.C, func() { timer.Stop() }
}

// sftpPoolCut keeps error text inside the limit of the health row without splitting a character.
func sftpPoolCut(text string) string {
	if len(text) <= sftpPoolTextLimit {
		return text
	}
	cut := sftpPoolTextLimit
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut]
}

// startHealthLocked starts the one goroutine of the pool with the first call, so a source that is
// never read opens nothing.
func (p *sftpPool) startHealthLocked() {
	if p.healthDone != nil {
		return
	}
	p.healthDone = make(chan struct{})
	go p.healthLoop(p.healthDone)
}

// healthLoop checks the health connection on its own timer and closes idle connections. The timer
// does not depend on the read and write queues, so load there cannot delay it.
func (p *sftpPool) healthLoop(done chan<- struct{}) {
	defer close(done)
	for {
		fired, stop := p.clock.After(sftpPoolHealthEvery)
		select {
		case <-p.done:
			stop()
			return
		case <-fired:
		}
		p.healthRun()
		p.closeIdle()
	}
}

// healthRun goes to the head of the health line, ahead of Do calls of the health class.
func (p *sftpPool) healthRun() {
	err := p.do(context.Background(), sftpClassHealth, true, p.health)
	now := p.clock.Now()
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return
	}
	p.healthAt, p.healthErr = now, err
}

// closeIdle closes read and write connections that ended or were idle for sftpPoolIdleClose.
func (p *sftpPool) closeIdle() {
	now := p.clock.Now()
	var shut []sftpPoolConn
	p.mu.Lock()
	for _, class := range []sftpConnClass{sftpClassRead, sftpClassWrite} {
		c := p.classes[class]
		kept := make([]sftpPoolIdle, 0, len(c.idle))
		for _, idle := range c.idle {
			if idle.epoch != p.epoch || idle.conn.Dead() || now.Sub(idle.since) >= sftpPoolIdleClose {
				shut = append(shut, idle.conn)
				continue
			}
			kept = append(kept, idle)
		}
		c.idle = kept
	}
	p.mu.Unlock()
	sftpPoolDrop(shut)
}

// healthCanYieldLocked says whether the health connection is open and not in a run, so that it can
// give way to a call of the class c. It never gives way to its own class.
func (p *sftpPool) healthCanYieldLocked(c *sftpPoolClass) bool {
	h := p.classes[sftpClassHealth]
	if c == h {
		return false
	}
	for _, idle := range h.idle {
		if idle.epoch == p.epoch && !idle.conn.Dead() {
			return true
		}
	}
	return false
}

// healthYieldLocked closes the idle health connection for a read or write call whose class has
// nothing open. The connection is closed, never lent. The health class is limited from here on and
// dials again on its own growth timer; until then its timed runs fail, so LastHealth never shows an
// old good run as a new one.
func (p *sftpPool) healthYieldLocked(c *sftpPoolClass, now time.Time, shut []sftpPoolConn) []sftpPoolConn {
	h := p.classes[sftpClassHealth]
	shut = h.dropIdleLocked(shut)
	h.cause = fmt.Errorf("%w: the health connection gave way to a %s call", errSFTPSessionLimit, c.name)
	h.lastError, h.lastErrorAt = sftpPoolCut(h.cause.Error()), now
	// Every time it gives way the health class waits twice as long before it dials again, so a call
	// that finds it open meets at most one refused dial per wait. Two quiet top waits start over.
	if p.yieldStep == 0 || now.Sub(p.yieldAt) >= 2*sftpPoolGrowMax {
		p.yieldStep = sftpPoolGrowFirst
	} else {
		p.yieldStep = min(p.yieldStep*2, sftpPoolGrowMax)
	}
	p.yieldAt = now
	h.limited, h.limit, h.growStep = true, 0, p.yieldStep
	h.growAt = now.Add(h.growStep)
	return shut
}
