package main

import (
	"sync"
	"time"
)

// A harness can print a private key on standard error while it writes on
// standard output, and execute writes the lines of both in the order they
// arrive. The readers keep the state of a key per stream, but the digest of a
// session sees a line of standard error without its mark, so it cannot tell a
// plain line of standard output inside the key from a line of the key. So
// while a key is open on standard error, lines of standard output wait, and
// follow the key into the step log.

const (
	defaultKeyHoldWait = 2 * time.Second
	keyHoldLines       = 256 // and so do more lines than a key has
)

var keyHoldWait = defaultKeyHoldWait // a key arrives in one go; one that does not end lets the output through

// stdoutHold keeps lines of standard output back from the step log while a key
// is open on standard error. Every method but the timer's runs under mu.
type stdoutHold struct {
	mu      *sync.Mutex
	write   func(string)
	held    []string
	timer   *time.Timer
	keyOpen bool // a key is open on standard error
	gaveUp  bool // the key took too long: lines pass until it ends
	closed  bool
}

// out writes a line of standard output, or keeps it while a key is open.
func (h *stdoutHold) out(line string) {
	if !h.keyOpen || h.gaveUp {
		h.write(line)
		return
	}
	h.held = append(h.held, line)
	if len(h.held) == 1 {
		h.timer = time.AfterFunc(keyHoldWait, h.expire)
	}
	if len(h.held) >= keyHoldLines {
		h.giveUp()
	}
}

// key notes after each line of standard error whether a key is open there.
// When it ended, what was kept follows it.
func (h *stdoutHold) key(open bool) {
	h.keyOpen = open
	if !open {
		h.gaveUp = false
		h.flush()
	}
}

func (h *stdoutHold) expire() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.closed {
		h.giveUp()
	}
}

func (h *stdoutHold) giveUp() {
	h.gaveUp = true
	h.flush()
}

func (h *stdoutHold) flush() {
	if h.timer != nil {
		h.timer.Stop()
		h.timer = nil
	}
	for _, line := range h.held {
		h.write(line)
	}
	h.held = nil
}

// stderrEnded writes what is still kept: no key can go on.
func (h *stdoutHold) stderrEnded() {
	h.keyOpen = false
	h.flush()
	h.closed = true
}
