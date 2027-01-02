package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// Steps of several chains look at one folder at the same time. Each has a look
// of its own, so none waits for another or fails because of it.
func TestProjectLookTogether(t *testing.T) {
	const steps = 8
	p := newPlaceRun(t, promptWith("project: shop", "Work"), nil)
	shortProjectLook(t, 30*time.Second)
	asked, answers := blockedProjectLook(t)
	done := make(chan error, steps)
	for n := range steps {
		go func() {
			folder, err := p.e.attemptWorkdir(context.Background(), p.s, job{"r", string(rune('a' + n))}, &attemptInput{}, p.in.options)
			if err == nil && folder != p.folder {
				err = errors.New("the folder is " + folder)
			}
			done <- err
		}()
	}
	for range steps { // all of them look before the first one has its answer
		inTime(t, func() outcome { <-asked; return outcome{} })
	}
	answers()
	for range steps {
		if o := inTime(t, func() outcome { return outcome{err: <-done} }); o.err != nil {
			t.Error(o.err)
		}
	}
}

// While a look hangs at a folder no other one starts there, so that a dead share
// does not take one thread for each step. When it ends, the folder is used again.
func TestProjectLookStuck(t *testing.T) {
	p := newPlaceRun(t, promptWith("project: shop", "Work"), nil)
	shortProjectLook(t, 20*time.Millisecond)
	asked, answers := blockedProjectLook(t)
	find := func(front string) (string, error) {
		return p.e.attemptWorkdir(t.Context(), p.s, job{"r", "a"}, &attemptInput{}, optionsOf(t, promptWith(front, "Work")))
	}
	for range 3 {
		if _, err := find("project: shop"); err == nil || !strings.Contains(err.Error(), "did not answer within 40ms") {
			t.Fatalf("a folder that does not answer: %v", err)
		}
	}
	if len(asked) != 1 {
		t.Errorf("%d looks at a folder that does not answer, want 1", len(asked))
	}
	shortProjectLook(t, 30*time.Second)
	projectLook = checkedProjectFolder
	other := projectFolderIn(t, p.s, "other")
	p.setProjects(shopAt(p.folder), newProject("other", "Other", other, time.Now()))
	if got, err := find("project: other"); err != nil || got != other {
		t.Errorf("another folder meanwhile: %s, %v", got, err)
	}
	answers()
	if got, err := find("project: shop"); err != nil || got != p.folder {
		t.Errorf("the folder after it answered: %s, %v", got, err)
	}
	if _, left := overdueLooks.Load(p.folder + "\n"); left {
		t.Error("the look that ended is still kept")
	}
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
		asked, _ := blockedProjectLook(t)
		ctx, cancel := context.WithCancel(t.Context())
		go func() { <-asked; cancel() }()
		canceled(t, p, ctx)
	})
}
