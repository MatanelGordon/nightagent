package main

import (
	"context"
	"errors"
	"fmt"
	"sync"
)

var (
	// errFolderStuck is a timeout too, so that a source counts as one that did
	// not answer in time.
	errFolderStuck = fmt.Errorf("an earlier operation still waits for this folder: %w", context.DeadlineExceeded)
	errFoldersBusy = errors.New("too many folder tests wait for an answer")
)

// A share whose server is gone can block a file operation for good, and nothing
// can end it. A folderGate lets the caller go on, and keeps what stays behind
// small: for each key one operation runs at a time, and once one of them did not
// answer in time, the next callers are refused at once until it does.
type folderGate struct {
	max int // the most keys at a time, or 0 for no limit
	mu  sync.Mutex
	ops map[string]*folderOp
}

type folderOp struct {
	slot  chan struct{}
	users int           // the callers that wait, and the operation that runs
	run   int           // counts the operations, so that a late caller blames only its own
	busy  bool          // an operation runs
	stuck chan struct{} // closed while the operation that runs is overdue
	late  bool          // stuck is closed
}

var (
	// folderTests is for connection tests, whose folders a person can type.
	folderTests = &folderGate{max: 32}
	// folderWork is for the sources that are configured.
	folderWork = &folderGate{}
)

// answer runs do, but not longer than ctx. What do sets may be read only when
// answer returns nil, because do can go on after an error.
func (g *folderGate) answer(ctx context.Context, key string, do func() error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	op, stuck, err := g.join(key)
	if err != nil {
		return err
	}
	select {
	case op.slot <- struct{}{}:
	case <-stuck:
		g.leave(key, op)
		return errFolderStuck
	case <-ctx.Done():
		g.overdue(ctx, op, 0)
		g.leave(key, op)
		return ctx.Err()
	}
	g.mu.Lock()
	op.busy = true
	op.run++
	run := op.run
	g.mu.Unlock()
	done := make(chan error, 1)
	go func() {
		err := do()
		g.ended(key, op)
		done <- err
	}()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		g.overdue(ctx, op, run)
		return ctx.Err()
	}
}

func (g *folderGate) join(key string) (*folderOp, chan struct{}, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	op := g.ops[key]
	if op == nil {
		if g.max > 0 && len(g.ops) >= g.max {
			return nil, nil, errFoldersBusy
		}
		if g.ops == nil {
			g.ops = map[string]*folderOp{}
		}
		op = &folderOp{slot: make(chan struct{}, 1), stuck: make(chan struct{})}
		g.ops[key] = op
	}
	if op.late {
		return nil, nil, errFolderStuck
	}
	op.users++
	return op, op.stuck, nil
}

// overdue marks the operation that runs, when a caller waited for it as long as
// it could. A caller that was canceled says nothing about the folder. run is the
// operation of the caller, or 0 for whichever one it waited for.
func (g *folderGate) overdue(ctx context.Context, op *folderOp, run int) {
	if !errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if op.busy && !op.late && (run == 0 || run == op.run) {
		op.late = true
		close(op.stuck)
	}
}

func (g *folderGate) ended(key string, op *folderOp) {
	g.mu.Lock()
	op.busy = false
	if op.late {
		op.late, op.stuck = false, make(chan struct{})
	}
	<-op.slot
	g.mu.Unlock()
	g.leave(key, op)
}

func (g *folderGate) leave(key string, op *folderOp) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if op.users--; op.users == 0 {
		delete(g.ops, key)
	}
}

// bounded runs a file operation on the inbox of a source, but not longer than
// ctx. The inbox of NightAgent's own share is local and needs no such care.
func (f *folderSource) bounded(ctx context.Context, kind string, do func() error) error {
	if f.config.ID == defaultSourceID {
		return do()
	}
	err := folderWork.answer(ctx, kind+" "+f.inbox, do)
	if errors.Is(err, errFolderStuck) {
		return &folderError{error: err, problem: f.inboxProblem("read", err)}
	}
	return err
}
