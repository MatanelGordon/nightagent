package main

import (
	"context"
	"errors"
	"testing"
	"time"
)

// lookedUp asks for the folder of the project n times at once.
func lookedUp(t *testing.T, p *placeRun, n int) <-chan error {
	t.Helper()
	done := make(chan error, n)
	for range n {
		go func() {
			folder, err := p.e.attemptWorkdir(context.Background(), p.s, where{}, p.in.options)
			if err == nil && folder != p.folder {
				err = errors.New("the folder is " + folder)
			}
			done <- err
		}()
	}
	return done
}

func allFound(t *testing.T, done <-chan error, n int) {
	t.Helper()
	for range n {
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("a look did not end")
		}
	}
}

// Steps of two chains look at one folder at the same time. Neither may fail
// because the other one still looks.
func TestProjectLookTogether(t *testing.T) {
	raw := promptWith("project: shop", "Work")
	t.Run("a folder that answers", func(t *testing.T) {
		p := newPlaceRun(t, raw, nil)
		allFound(t, lookedUp(t, p, 20), 20)
	})
	t.Run("a folder that answers after a moment", func(t *testing.T) {
		p := newPlaceRun(t, raw, nil)
		shortProjectLook(t, 5*time.Second)
		answers := blockedProjectLook(t, p.folder, "")
		done := lookedUp(t, p, 2)
		projectLookIs(t, p.folder, func(op *folderOp) bool { return op.users == 3 })
		answers()
		allFound(t, done, 2)
	})
	t.Run("a folder that answers in the second round", func(t *testing.T) {
		p := newPlaceRun(t, raw, nil)
		shortProjectLook(t, time.Second)
		answers := blockedProjectLook(t, p.folder, "")
		done := lookedUp(t, p, 2)
		projectLookIs(t, p.folder, overdue)
		answers()
		allFound(t, done, 2)
	})
}

// A canceled attempt says nothing about the project.
func TestProjectLookCanceled(t *testing.T) {
	canceled := func(t *testing.T, p *placeRun, ctx context.Context) {
		t.Helper()
		got := captureEvents(t)
		o := inTime(t, func() outcome { return p.attempt(ctx) })
		if !errors.Is(o.err, context.Canceled) || o.final || o.started {
			t.Errorf("the attempt: final %t, started %t, %v", o.final, o.started, o.err)
		}
		if found := got.named("project.unavailable"); len(found) != 0 || len(workedIn(t)) != 0 {
			t.Errorf("events %+v, worked in %v", found, workedIn(t))
		}
	}
	t.Run("before the look", func(t *testing.T) {
		p := newPlaceRun(t, promptWith("project: shop", "Work"), nil)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		canceled(t, p, ctx)
	})
	t.Run("before the look, of an unknown project", func(t *testing.T) {
		p := newPlaceRun(t, promptWith("project: other", "Work"), nil)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		canceled(t, p, ctx)
	})
	t.Run("during the look", func(t *testing.T) {
		p := newPlaceRun(t, promptWith("project: shop", "Work"), nil)
		shortProjectLook(t, 30*time.Second)
		blockedProjectLook(t, p.folder, "")
		ctx, cancel := context.WithCancel(t.Context())
		go func() { time.Sleep(50 * time.Millisecond); cancel() }()
		canceled(t, p, ctx)
	})
}
