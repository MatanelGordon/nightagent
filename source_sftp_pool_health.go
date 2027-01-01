package main

import (
	"context"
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
