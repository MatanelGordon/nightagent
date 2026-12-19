package main

import (
	"time"
)

// The goroutine that calls tick.

// logTicker is the goroutine that calls tick.
type logTicker struct {
	stop, done, wake chan struct{}
}

// tick is called every 10 seconds: did Claude's settings change, is the file
// still the one with its name, are folded records due, can a failed log be
// written again, and is it time to remove old files. The file is checked
// first, so that no folded record goes to a file that was removed. Claude's
// settings are read and old files removed while mu is not held.
func (l *eventLog) tick(now time.Time) {
	l.rereadClaude()
	l.mu.Lock()
	if l.state != logOpen {
		l.mu.Unlock()
		return
	}
	if l.failed == nil {
		l.check()
	}
	l.flushFolds(now, false)
	if l.failed != nil {
		l.retry(now)
	}
	due := l.removeDue || !now.Before(l.nextRemoval)
	if due {
		l.removeDue, l.nextRemoval = false, now.Add(logRemoveEvery)
	}
	plan := removal{limits: l.limits, current: l.path}
	l.mu.Unlock()
	if due {
		l.remove(plan, now)
	}
}

// startTicking starts the goroutine of an open log. The caller holds mu.
func (l *eventLog) startTicking() {
	if l.every <= 0 {
		return
	}
	t := &logTicker{stop: make(chan struct{}), done: make(chan struct{}), wake: make(chan struct{}, 1)}
	l.ticker = t
	go l.ticking(t, l.every)
}

// ticking calls tick at once, which removes old files at the start, then every
// interval and whenever it is woken.
func (l *eventLog) ticking(t *logTicker, every time.Duration) {
	defer close(t.done)
	clock := time.NewTicker(every)
	defer clock.Stop()
	for {
		l.tick(l.clock())
		select {
		case <-t.stop:
			return
		case <-clock.C:
		case <-t.wake:
		}
	}
}

func (l *eventLog) clock() time.Time {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.now()
}

// wake lets the goroutine tick now, for a removal. The caller holds mu.
func (l *eventLog) wake() {
	if l.ticker == nil {
		return
	}
	select {
	case l.ticker.wake <- struct{}{}:
	default:
	}
}

// stopTicking ends the goroutine and waits for it, outside mu.
func (l *eventLog) stopTicking() {
	l.mu.Lock()
	t := l.ticker
	l.ticker = nil
	l.mu.Unlock()
	if t != nil {
		close(t.stop)
		<-t.done
	}
}
