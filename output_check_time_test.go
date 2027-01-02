package main

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// blockedOutputCheck holds the look at the output folder of s until the test
// ends or answers it, as a share that does not answer does, and sets the time
// for one look.
func blockedOutputCheck(t *testing.T, s *settings, limit time.Duration) (answers func()) {
	t.Helper()
	return blockedFolderCheck(t, s, outputDir(s), limit)
}

// blockedFolderCheck is blockedOutputCheck for any folder that an attempt looks at.
func blockedFolderCheck(t *testing.T, s *settings, dir string, limit time.Duration) (answers func()) {
	t.Helper()
	before, pause := folderCheckTime, outputCheckPause
	folderCheckTime, outputCheckPause = limit, 5*time.Millisecond
	t.Cleanup(func() { folderCheckTime, outputCheckPause = before, pause })
	return blockedLook(t, outputCheckKey(s, dir))
}

// blockedLook holds the place of a key in folderChecks, as a look that hangs does.
func blockedLook(t *testing.T, key string) (answers func()) {
	t.Helper()
	release, blocked := make(chan struct{}), make(chan struct{})
	answers = sync.OnceFunc(func() { close(release) })
	t.Cleanup(answers)
	go func() {
		_ = folderChecks.answer(context.Background(), key, func() error { close(blocked); <-release; return nil })
	}()
	<-blocked
	return answers
}

// waitForLook waits until the look at the output folder of s is as ready says,
// or gives up: a test that waits in the background fails by what comes after.
func waitForLook(s *settings, ready func(*folderOp) bool) bool {
	key := outputCheckKey(s, outputDir(s))
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(time.Millisecond) {
		folderChecks.mu.Lock()
		op := folderChecks.ops[key]
		ok := op != nil && ready(op)
		folderChecks.mu.Unlock()
		if ok || time.Now().After(deadline) {
			return ok
		}
	}
}

// overdue is a look that somebody gave up on: the second round has begun.
func overdue(op *folderOp) bool { return op.late }

// inTime fails the test when do is not back long before a blocked look would be.
func inTime(t *testing.T, do func() outcome) outcome {
	t.Helper()
	done := make(chan outcome, 1)
	go func() { done <- do() }()
	select {
	case o := <-done:
		return o
	case <-time.After(10 * time.Second):
		t.Fatal("the attempt waits for the output folder")
		return outcome{}
	}
}

// The check of an attempt asks the file system, and a network share that died
// blocks such a call for good. The attempt waits for one look at a folder and as
// long again, and not at all once it is canceled.
func TestOutputDirCheckInTime(t *testing.T) {
	attempt := func(ctx context.Context, e *engine, s *settings, j job, in attemptInput) outcome {
		in.at, in.cancel = time.Now(), func(error) {}
		o, _ := e.attempt(ctx, j, s, in)
		return o
	}
	t.Run("a folder that does not answer", func(t *testing.T) {
		s, e, j := outputCheckRun(t, "Work")
		blockedOutputCheck(t, s, 50*time.Millisecond)
		began := time.Now()
		o := inTime(t, func() outcome { return attempt(context.Background(), e, s, j, attemptInput{}) })
		if waited := time.Since(began); waited < 100*time.Millisecond {
			t.Errorf("the attempt gave up after %s, before both rounds were over", waited)
		}
		refusedAttempt(t, s, j, o, "did not answer within 50ms, nor within 50ms more")
	})
	t.Run("a look that is overdue already is asked again too", func(t *testing.T) {
		s, e, j := outputCheckRun(t, "Work")
		answers := blockedOutputCheck(t, s, 500*time.Millisecond)
		short, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()
		if _, err := lookAtOutputDir(short, s, outputDir(s), validateOutputDir); err == nil {
			t.Fatal("the held look answered")
		}
		if !waitForLook(s, overdue) {
			t.Fatal("the held look is not overdue")
		}
		time.AfterFunc(50*time.Millisecond, answers)
		harnessGiven(t, inTime(t, func() outcome { return attempt(context.Background(), e, s, j, attemptInput{}) }))
	})
	t.Run("an answer in the second round", func(t *testing.T) {
		s, e, j := outputCheckRun(t, "Work")
		answers := blockedOutputCheck(t, s, 2*time.Second) // the second round is as long: room for a busy machine
		go func() { waitForLook(s, overdue); answers() }()
		harnessGiven(t, inTime(t, func() outcome { return attempt(context.Background(), e, s, j, attemptInput{}) }))
	})
	t.Run("a refusal in the second round", func(t *testing.T) {
		s, e, j := outputCheckRun(t, "Work")
		linkOrSkip(t, folderPath(s, "inbox"), filepath.Join(filepath.Dir(s.file), "out"))
		answers := blockedOutputCheck(t, s, 2*time.Second) // the second round is as long: room for a busy machine
		go func() { waitForLook(s, overdue); answers() }()
		refusedAttempt(t, s, j, inTime(t, func() outcome { return attempt(context.Background(), e, s, j, attemptInput{}) }), "folders.share")
	})
	t.Run("canceled in the second round", func(t *testing.T) {
		s, e, j := outputCheckRun(t, "Work")
		blockedOutputCheck(t, s, 2*time.Second)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		go func() { waitForLook(s, overdue); cancel() }()
		o := inTime(t, func() outcome { return attempt(ctx, e, s, j, attemptInput{}) })
		if !errors.Is(o.err, context.Canceled) || o.final || o.session != "" {
			t.Fatalf("the canceled attempt: session %q, final %t, %v", o.session, o.final, o.err)
		}
	})
	t.Run("the fresh session after a lost one", func(t *testing.T) {
		s, e, j := outputCheckRun(t, "Work")
		blockedOutputCheck(t, s, 50*time.Millisecond)
		o := inTime(t, func() outcome { return attempt(context.Background(), e, s, j, attemptInput{session: "gone"}) })
		refusedAttempt(t, s, j, o, "did not answer within 50ms, nor within 50ms more")
	})
	t.Run("a canceled attempt does not wait", func(t *testing.T) {
		s, e, j := outputCheckRun(t, "Work")
		blockedOutputCheck(t, s, time.Hour)
		ctx, cancel := context.WithCancel(context.Background())
		time.AfterFunc(50*time.Millisecond, cancel)
		o := inTime(t, func() outcome { return attempt(ctx, e, s, j, attemptInput{}) })
		if !errors.Is(o.err, context.Canceled) || o.final || o.session != "" {
			t.Fatalf("the canceled attempt: session %q, final %t, %v", o.session, o.final, o.err)
		}
	})
	t.Run("the refusal says where the folder leads", func(t *testing.T) {
		s, e, j := outputCheckRun(t, "Work")
		linkOrSkip(t, folderPath(s, "inbox"), filepath.Join(filepath.Dir(s.file), "out"))
		o := attempt(context.Background(), e, s, j, attemptInput{})
		refusedAttempt(t, s, j, o, "folders.share")
		if want := outputDir(s) + ", which now leads to " + resolvedPath(folderPath(s, "inbox")); !strings.Contains(o.err.Error(), want) {
			t.Fatalf("the refusal %q does not say %q", o.err, want)
		}
	})
}

// freeWorkers fails the test while a step still has a worker, which keeps its lane.
func freeWorkers(t *testing.T, e *engine) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		e.mu.Lock()
		left := len(e.workers)
		e.mu.Unlock()
		if left == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d workers are left", left)
		}
	}
}

// A folder that does not answer fails the step before the harness starts, with
// a reason that says so, and gives its lane back.
func TestOutputDirNoAnswerStep(t *testing.T) {
	s := quietSettings(t, func(c config) { c["harness"]["output_dir"] = "out" })
	must(t, validateOutputDir(s))
	blockedOutputCheck(t, s, 50*time.Millisecond)
	e, id := startNight(t, s, map[string]string{
		"1a-work.md":    "Work",
		"1b-project.md": "---\nworkdir: " + t.TempDir() + "\n---\nWork",
	})
	r := finish(t, e, id, ended)
	freeWorkers(t, e)
	refused, project := r.getStep("1a-work.md"), r.getStep("1b-project.md")
	if project.Status != "done" {
		t.Errorf("the prompt with a project is %s, want done", project.Status)
	}
	if refused.Status != "failed" || refused.Attempts != 1 || refused.Session != "" || refused.OutputDir != "" {
		t.Fatalf("the step: status %s, %d attempts, session %q, output folder %q", refused.Status, refused.Attempts, refused.Session, refused.OutputDir)
	}
	if note := refused.Events[len(refused.Events)-1].Note; !strings.Contains(note, "harness.output_dir") || !strings.Contains(note, "did not answer within 50ms, nor within 50ms more") {
		t.Fatalf("the reason does not name the setting and the wait: %q", note)
	}
}

// Cancel ends the wait for a folder that does not answer: the step is canceled,
// not failed, and its worker is gone.
func TestOutputDirNoAnswerCanceled(t *testing.T) {
	s := quietSettings(t, func(c config) { c["harness"]["output_dir"] = "out" })
	must(t, validateOutputDir(s))
	blockedOutputCheck(t, s, time.Hour)
	e, id := startNight(t, s, map[string]string{"1a-work.md": "Work"})
	finish(t, e, id, func(r *run) bool { return r.getStep("1a-work.md").Status == "running" })
	cancelStep(t, e, id, "1a-work.md")
	freeWorkers(t, e)
	r := finish(t, e, id, ended)
	if p := r.getStep("1a-work.md"); p.Status != "canceled" || p.Session != "" {
		t.Fatalf("the canceled step: status %s, session %q", p.Status, p.Session)
	}
}
