package main

import (
	"context"
	"fmt"
	"sync"
	"time"
)

// sftpStubPool stands in for the pool until the real one is merged: one
// connection per class, one call at a time per class, no timer.
type sftpStubPool struct {
	opts  sftpPoolOptions
	done  chan struct{}
	mu    sync.Mutex
	gates map[sftpConnClass]chan struct{}
	conns map[sftpConnClass]sftpPoolConn
	busy  map[sftpConnClass]bool
}

func newSFTPPool(opts sftpPoolOptions) sftpPooler {
	pool := &sftpStubPool{opts: opts, done: make(chan struct{}), gates: map[sftpConnClass]chan struct{}{}, conns: map[sftpConnClass]sftpPoolConn{}, busy: map[sftpConnClass]bool{}}
	for _, class := range []sftpConnClass{sftpClassRead, sftpClassWrite, sftpClassHealth} {
		pool.gates[class] = make(chan struct{}, 1)
	}
	return pool
}

func (p *sftpStubPool) Do(ctx context.Context, class sftpConnClass, fn func(ctx context.Context, conn sftpPoolConn) error) error {
	if p.opts.CallTimeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, p.opts.CallTimeout)
		defer cancel()
	}
	gate := p.gates[class]
	if p.ended() {
		return errSFTPPoolClosed
	}
	select {
	case <-p.done:
		return errSFTPPoolClosed
	case <-ctx.Done():
		return fmt.Errorf("%w: %w", errSFTPPoolWait, ctx.Err())
	case gate <- struct{}{}:
	}
	defer func() { <-gate }()
	conn, err := p.take(ctx, class)
	if err != nil {
		return err
	}
	err = fn(ctx, conn)
	p.mu.Lock()
	defer p.mu.Unlock()
	p.busy[class] = false
	select {
	case <-p.done:
		return errSFTPPoolClosed
	default:
	}
	if ctx.Err() != nil || conn.Dead() {
		delete(p.conns, class)
		_ = conn.Close()
	}
	return err
}

// take returns the connection of the class and dials when there is none that works.
func (p *sftpStubPool) take(ctx context.Context, class sftpConnClass) (sftpPoolConn, error) {
	p.mu.Lock()
	conn := p.conns[class]
	if conn != nil && conn.Dead() {
		delete(p.conns, class)
		_ = conn.Close()
		conn = nil
	}
	p.mu.Unlock()
	if conn == nil {
		if p.ended() {
			return nil, errSFTPPoolClosed
		}
		dialled, err := p.opts.Dial(ctx, class)
		if err != nil {
			return nil, err
		}
		conn = dialled
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	select {
	case <-p.done:
		_ = conn.Close()
		return nil, errSFTPPoolClosed
	default:
	}
	p.conns[class] = conn
	p.busy[class] = true
	return conn, nil
}

func (p *sftpStubPool) ended() bool {
	select {
	case <-p.done:
		return true
	default:
		return false
	}
}

func (p *sftpStubPool) State() sftpPoolState {
	p.mu.Lock()
	defer p.mu.Unlock()
	of := func(class sftpConnClass) sftpPoolClassState {
		state := sftpPoolClassState{Size: 1}
		switch {
		case p.busy[class]:
			state.InUse = 1
		case p.conns[class] != nil:
			state.Idle = 1
		}
		return state
	}
	state := sftpPoolState{State: "idle", Read: of(sftpClassRead), Write: of(sftpClassWrite), Health: of(sftpClassHealth)}
	if len(p.conns) > 0 {
		state.State = "ok"
	}
	return state
}

func (p *sftpStubPool) LastHealth() (time.Time, error) { return time.Time{}, nil }

func (p *sftpStubPool) Close(context.Context) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	select {
	case <-p.done:
		return nil
	default:
	}
	close(p.done)
	for class, conn := range p.conns {
		_ = conn.Close()
		delete(p.conns, class)
	}
	return nil
}
