package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// connectionEngine has two sources that copy answers, and one finished run for
// each of the given sources with a copy that waits.
func connectionEngine(t *testing.T, sourceIDs ...string) (*engine, func(yaml string) *settings) {
	t.Helper()
	s := quietSettings(t, func(c config) { c["folders"]["schedule_by_name"] = false })
	settingsOf := func(yaml string) *settings {
		file := filepath.Join(t.TempDir(), "nightagent.yaml")
		write(t, file, "folders:\n  share: "+s.folder("results")+"/..\n"+yaml)
		next, err := loadSettings(file)
		must(t, err)
		return next
	}
	e := idleEngine(t, s)
	for i, id := range sourceIDs {
		r, err := e.createRun(time.Now().Add(time.Duration(i)*time.Minute), []prompt{{Name: id + ".1a-work.md", Chain: id + ".a", Raw: []byte("work"), Source: id, File: "1a-work.md"}}, nil, nil, "manual")
		must(t, err)
		p := r.Steps[0]
		p.Status, p.Finished, r.Finished = "done", time.Now(), time.Now()
		p.Publish = &publishState{State: "queued", Next: time.Now().Add(time.Hour), Tries: 4, Error: "expired key"}
		must(t, e.persist(r))
	}
	return e, settingsOf
}

func sourceYAML(root string, timeout string, ids ...string) string {
	var b strings.Builder
	b.WriteString("sources:\n")
	for _, id := range ids {
		fmt.Fprintf(&b, "  - id: %s\n    kind: folder\n    path: %s\n    timeout: %s\n", id, filepath.Join(root, id), timeout)
	}
	return b.String()
}

func savedPublish(t *testing.T, e *engine, r *run) publishState {
	t.Helper()
	raw, err := os.ReadFile(e.statePath(r.ID))
	must(t, err)
	var saved run
	must(t, json.Unmarshal(raw, &saved))
	return *saved.Steps[0].Publish
}

func TestSourcesReopen(t *testing.T) {
	t.Run("a changed connection keeps its waiting copies and makes them due", func(t *testing.T) {
		e, settingsOf := connectionEngine(t, "team")
		root := t.TempDir()
		must(t, e.reopenSources(settingsOf(sourceYAML(root, "30s", "team"))))
		p := e.runs[0].Steps[0]
		before := *p.Publish
		must(t, e.reopenSources(settingsOf(sourceYAML(root, "45s", "team"))))
		want := before
		want.Next = time.Time{}
		if *p.Publish != want {
			t.Fatalf("copy after the change = %+v, want %+v", p.Publish, want)
		}
		if saved := savedPublish(t, e, e.runs[0]); saved != want {
			t.Fatalf("saved copy = %+v, want %+v", saved, want)
		}

		p.Publish.Next = time.Now().Add(time.Hour)
		before = *p.Publish
		must(t, e.reopenSources(settingsOf(sourceYAML(root, "45s", "team"))))
		if *p.Publish != before {
			t.Fatalf("copy after a save that changed nothing = %+v, want %+v", p.Publish, before)
		}
	})

	t.Run("a running copy fails with the old client and goes on with the new one", func(t *testing.T) {
		e, src, r, p := publishTestRun(t, "team")
		blocked, reached := make(chan struct{}), make(chan struct{}, 1)
		src.slow, src.reached = blocked, reached
		src.publishErr = errors.New("the key expired")
		dispatchPublishTest(e, time.Now())
		waitReached(t, reached)

		config := src.Config()
		config.Fields = map[string]any{"outputs": "outputs", "token": "new"}
		replacement := newMemorySource(config)
		e.mu.Lock()
		e.sources.Store(replaceTestSource(e.currentSources(), replacement))
		e.mu.Unlock()
		close(blocked)
		e.tasks.Wait()
		if p.Publish.State != "queued" || p.Publish.Tries != 1 || p.Publish.Next.After(time.Now()) {
			t.Fatalf("copy after the old client failed = %+v, want it due now", p.Publish)
		}
		dispatchPublishTest(e, time.Now().Add(time.Second))
		waitPublishState(t, e, r.ID, p.Name, "done")
		if len(replacement.published) != 1 {
			t.Fatalf("the new client published %d copies", len(replacement.published))
		}
	})

	t.Run("a removal that cannot be saved changes nothing", func(t *testing.T) {
		e, settingsOf := connectionEngine(t, "team", "team", "team")
		root := t.TempDir()
		must(t, e.reopenSources(settingsOf(sourceYAML(root, "30s", "team"))))
		sources := e.currentSources()
		blocked := e.runs[1] // the second of three to be saved
		state := filepath.Dir(e.statePath(blocked.ID))
		must(t, os.Rename(state, state+".away"))
		if err := e.reopenSources(settingsOf("")); err == nil {
			t.Fatal("the removal reported no error")
		}
		must(t, os.Rename(state+".away", state))
		if e.currentSources() != sources {
			t.Fatal("the sources changed although the removal failed")
		}
		for _, r := range e.runs {
			if memory, disk := r.Steps[0].Publish.State, savedPublish(t, e, r).State; memory != "queued" || disk != "queued" {
				t.Errorf("run %s: memory %s, disk %s, want queued", r.ID, memory, disk)
			}
		}
		if e.fault != nil {
			t.Errorf("a removal that was undone stopped the engine: %v", e.fault)
		}
		must(t, e.reopenSources(settingsOf("")))
		for _, r := range e.runs {
			if savedPublish(t, e, r).State != "skipped" {
				t.Errorf("run %s still waits for a removed source", r.ID)
			}
		}
	})
}

// nightEngine is due at 17:00 on a Friday and has one prompt in a source.
func nightEngine(t *testing.T, change func(config)) (*engine, *memorySource, *settings) {
	t.Helper()
	s := quietSettings(t, func(c config) {
		c["folders"]["schedule_by_name"] = false
		c["schedule"]["days"] = []string{"Friday"}
		c["schedule"]["start"] = "17:00"
		if change != nil {
			change(c)
		}
	})
	src := namedMemorySource("remote", 2*time.Second)
	src.prompts["1a-remote.md"] = []byte("Remote work")
	return withSources(t, s, src), src, s
}

func dispatchNight(e *engine, now time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.dispatchInbox(now)
}

func TestSourcesNightlyWaits(t *testing.T) {
	t.Run("for a prompt that is being scheduled, also past its minute and its stop time", func(t *testing.T) {
		got := captureEvents(t)
		e, _, s := nightEngine(t, func(c config) { c["schedule"]["stop_after"] = "17:01" })
		done := e.queueStagingBegin()
		for i := 0; i < 5; i++ {
			dispatchNight(e, friday(s, "17:00:58").Add(time.Duration(i)*time.Second))
		}
		if len(e.runs) != 0 || len(got.named("run.not_started")) != 0 {
			t.Fatalf("while waiting: %d runs, %+v", len(e.runs), got.named("run.not_started"))
		}
		done()
		dispatchNight(e, friday(s, "17:01:03"))
		dispatchNight(e, friday(s, "17:01:04"))
		if len(e.runs) != 1 || e.runs[0].Trigger != "schedule" {
			t.Fatalf("runs = %+v", e.runs)
		}
		if want := friday(s, "17:01:00"); !e.runs[0].Stop.Equal(want) {
			t.Errorf("stop = %s, want %s of the same night", e.runs[0].Stop, want)
		}
		if n := len(got.named("schedule.triggered")); n != 1 {
			t.Errorf("schedule.triggered was written %d times", n)
		}
	})

	t.Run("for a manual start that then finds nothing", func(t *testing.T) {
		e, _, s := nightEngine(t, nil)
		e.startToken = "manual"
		dispatchNight(e, friday(s, "17:00:01"))
		e.startToken = ""
		dispatchNight(e, friday(s, "17:00:02"))
		if len(e.runs) != 1 {
			t.Fatalf("%d runs, want the night", len(e.runs))
		}
	})

	t.Run("when the queue changed during its collection", func(t *testing.T) {
		got := captureEvents(t)
		e, src, s := nightEngine(t, nil)
		slow, reached := make(chan struct{}), make(chan struct{}, 1)
		src.slow, src.reached = slow, reached
		over := make(chan struct{})
		go func() { dispatchNight(e, friday(s, "17:00:01")); close(over) }()
		waitReached(t, reached)
		e.mu.Lock()
		queued := queuedPrompt(2, "rerun.md", "rerun", "history", "1a-remote.md", "Remote work")
		queued.entry.Source = "remote"
		withQueue(t, e, queued)
		e.mu.Unlock()
		close(slow)
		<-over
		if len(e.runs) != 0 || len(got.named("run.not_started")) != 0 {
			t.Fatalf("first try: %d runs, %+v", len(e.runs), got.named("run.not_started"))
		}
		dispatchNight(e, friday(s, "17:00:02"))
		if len(e.runs) != 1 || len(e.runs[0].Steps) != 1 {
			t.Fatalf("second try: %+v", e.runs)
		}
	})

	t.Run("but not forever", func(t *testing.T) {
		e, _, s := nightEngine(t, nil)
		defer e.queueStagingBegin()()
		dispatchNight(e, friday(s, "17:00:01"))
		dispatchNight(e, friday(s, "17:00:01").Add(maxNightlyWait-time.Second))
		if len(e.runs) != 0 {
			t.Fatal("the night did not wait")
		}
		dispatchNight(e, friday(s, "17:00:01").Add(maxNightlyWait))
		if len(e.runs) != 1 {
			t.Fatal("scheduling that never ends lost the night")
		}
	})

	t.Run("also over a restart", func(t *testing.T) {
		for _, test := range []struct {
			name    string
			restart time.Duration
			runs    int
			missed  int
		}{{"in time", 2 * time.Minute, 1, 0}, {"too late", time.Hour, 0, 1}} {
			t.Run(test.name, func(t *testing.T) {
				got := captureEvents(t)
				e, src, s := nightEngine(t, nil)
				done := e.queueStagingBegin()
				dispatchNight(e, friday(s, "17:00:30"))
				done()
				e.close()

				at := friday(s, "17:00:00").Add(test.restart)
				again := idleEngine(t, s)
				// newEngine used the real clock, for which that night is long over.
				write(t, filepath.Join(s.folder("results"), waitingScheduleFile), friday(s, "17:00:00").Format(time.RFC3339))
				before := len(got.named("schedule.missed"))
				again.sources.Store(replaceTestSource(again.currentSources(), src))
				again.resumeNight(friday(s, "17:00:31"), at)
				dispatchNight(again, at)
				dispatchNight(again, at.Add(time.Second))
				if len(again.runs) != test.runs || len(got.named("schedule.missed"))-before != test.missed {
					t.Fatalf("%d runs, missed %+v", len(again.runs), got.named("schedule.missed"))
				}
				if _, err := os.Stat(filepath.Join(s.folder("results"), waitingScheduleFile)); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("the night still waits: %v", err)
				}
			})
		}
	})

	t.Run("and says so on disk", func(t *testing.T) {
		e, _, s := nightEngine(t, nil)
		done := e.queueStagingBegin()
		dispatchNight(e, friday(s, "17:00:30"))
		raw, err := os.ReadFile(filepath.Join(s.folder("results"), waitingScheduleFile))
		if err != nil || string(raw) != friday(s, "17:00:00").Format(time.RFC3339) {
			t.Fatalf("waiting night = %q, %v", raw, err)
		}
		done()
		dispatchNight(e, friday(s, "17:00:31"))
		if _, err = os.Stat(filepath.Join(s.folder("results"), waitingScheduleFile)); !errors.Is(err, os.ErrNotExist) || len(e.runs) != 1 {
			t.Fatalf("%d runs, waiting file: %v", len(e.runs), err)
		}
	})

	t.Run("and a stop does not mark it as started", func(t *testing.T) {
		e, src, s := nightEngine(t, nil)
		slow, reached := make(chan struct{}), make(chan struct{}, 1)
		src.slow, src.reached = slow, reached
		over := make(chan struct{})
		go func() { dispatchNight(e, friday(s, "17:00:01")); close(over) }()
		waitReached(t, reached)
		e.close()
		<-over
		if _, err := os.Stat(filepath.Join(s.folder("results"), ".last-schedule")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("the marker says that the night started: %v", err)
		}
		src.slow = nil
		again := withSources(t, s, src)
		dispatchNight(again, friday(s, "17:00:20"))
		if len(again.runs) != 1 {
			t.Fatal("the night did not start after the restart")
		}
	})
}

func TestSourcesManualStartWhileScheduling(t *testing.T) {
	post := func(e *engine) *httptest.ResponseRecorder {
		request := httptest.NewRequest(http.MethodPost, "/api/runs", strings.NewReader("{}"))
		request.Header.Set("Content-Type", "application/json")
		answer := httptest.NewRecorder()
		e.handler().ServeHTTP(answer, request)
		return answer
	}
	got := captureEvents(t)
	e, src, _ := nightEngine(t, nil)
	done := e.queueStagingBegin()
	answer := post(e)
	var issue scheduleError
	must(t, json.Unmarshal(answer.Body.Bytes(), &issue))
	if answer.Code != http.StatusConflict || issue.Code != "start_busy" || issue.Message != "NightAgent is still collecting prompts. Try again in a moment." || !issue.Retryable {
		t.Fatalf("answer %d %s", answer.Code, answer.Body)
	}
	refused := got.named("run.not_started")
	if len(refused) != 1 || strings.Contains(refused[0].Message, "another run is active") {
		t.Fatalf("record = %+v", refused)
	}
	src.config.ScheduleByName = false // nothing is collected, so nothing can run twice
	answer = post(e)
	issue = scheduleError{}
	must(t, json.Unmarshal(answer.Body.Bytes(), &issue))
	if issue.Code == "start_busy" {
		t.Fatalf("a start without by-name sources was refused: %s", answer.Body)
	}
	done()
	src.config.ScheduleByName = true
	if answer = post(e); answer.Code != http.StatusCreated {
		t.Fatalf("answer after the scheduling = %d %s", answer.Code, answer.Body)
	}
}

// A claim whose release failed has the token of a run that exists. Its prompt
// never ran, so the next start runs it and does not delete it.
func TestSourcesClaimOfAnotherPrompt(t *testing.T) {
	check := func(t *testing.T, e *engine, src source, forget func(sourceLease), waiting func() bool) {
		instance, err := sourceInstance(e.s)
		must(t, err)
		ctx := context.Background()
		lease, err := src.Begin(ctx, sourceStart{Token: "shared-token", Instance: instance})
		must(t, err)
		entries, err := src.List(ctx)
		must(t, err)
		_, entry, err := src.Read(ctx, entries[0])
		must(t, err)
		lost, err := claimCollectedSource(ctx, src, lease, []sourceEntry{entry})
		if err != nil || len(lost) != 0 {
			t.Fatalf("claim: %v, lost %v", err, lost)
		}
		forget(lease)
		e.mu.Lock()
		defer e.mu.Unlock()
		other, err := e.createRunWithToken(time.Now(), []prompt{{Name: "other.1a-b.md", Chain: "other.a", Raw: []byte("Other"), Source: "other", File: "1a-b.md"}}, nil, nil, "manual", "shared-token")
		must(t, err)
		other.Finished = time.Now()
		must(t, e.persist(other))
		r, err := e.trigger("manual", time.Now().Add(time.Minute))
		if err != nil {
			t.Fatalf("the prompt did not run: %v; still in its source: %t", err, waiting())
		}
		if len(r.Steps) != 1 || r.Steps[0].File != entry.Name {
			t.Fatalf("steps = %+v", r.Steps)
		}
	}
	t.Run("folder", func(t *testing.T) {
		root := t.TempDir()
		must(t, os.Mkdir(filepath.Join(root, "inbox"), 0750))
		file := filepath.Join(root, "inbox", "1a-never-ran.md")
		write(t, file, "Never ran")
		e, src := folderClaimEngine(t, root)
		check(t, e, src, func(lease sourceLease) { closeFolderLock(lease.state.(*folderLease).lock) }, func() bool { _, err := os.Stat(file); return err == nil })
	})
	t.Run("s3", func(t *testing.T) {
		fake := newFakeS3(t)
		s := quietSettings(t, func(c config) { c["folders"]["schedule_by_name"] = false })
		src := nightS3(t, s, fake, "bucket")
		src.config.ScheduleByName, src.config.Snapshot = true, "move"
		must(t, src.Put(context.Background(), "1a-never-ran.md", []byte("Never ran"), false))
		e := withSources(t, s, src)
		check(t, e, src, func(sourceLease) {}, func() bool {
			fake.mu.Lock()
			defer fake.mu.Unlock()
			for key := range fake.objects {
				if strings.HasSuffix(key, "1a-never-ran.md") {
					return true
				}
			}
			return false
		})
	})
}

// The run exists once run.json has its name. When only the sync after that
// fails, a restart finds the run, so its prompt must not wait as well.
func TestSourcesUnsyncedRunRunsOnce(t *testing.T) {
	root := t.TempDir()
	must(t, os.Mkdir(filepath.Join(root, "inbox"), 0750))
	write(t, filepath.Join(root, "inbox", "1a-once.md"), "Once")
	e, src := folderClaimEngine(t, root)
	original := saveNewRun
	saveNewRun = func(e *engine, r *run) error {
		must(t, original(e, r))
		e.fault = fmt.Errorf("%w: test", errUnsynced)
		return e.fault
	}
	t.Cleanup(func() { saveNewRun = original })
	for i := 0; i < 2; i++ { // the second start must not free the claim either
		e.mu.Lock()
		_, err := e.trigger("manual", time.Now())
		e.mu.Unlock()
		if err == nil {
			t.Fatal("the failed save was not reported")
		}
	}
	saveNewRun = original
	s := e.s
	e.close()

	again := idleEngine(t, s)
	again.sources.Store(replaceTestSource(again.currentSources(), src))
	if len(again.runs) != 1 {
		t.Fatalf("%d runs after the restart", len(again.runs))
	}
	again.mu.Lock()
	defer again.mu.Unlock()
	again.runs[0].Finished = time.Now()
	if r, err := again.trigger("manual", time.Now().Add(time.Minute)); err == nil {
		t.Fatalf("the prompt runs twice: %+v", r.Steps)
	}
	if _, err := os.Stat(filepath.Join(root, "inbox", "1a-once.md")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the prompt that ran still waits: %v", err)
	}
}

// hungSource never answers and ignores its context, as a folder on a file
// server that went away.
type hungSource struct {
	*memorySource
	hang, reached chan struct{}
}

func (h hungSource) List(ctx context.Context) ([]sourceEntry, error) {
	close(h.reached)
	<-h.hang
	return h.memorySource.List(ctx)
}

func TestSourcesSlowFolder(t *testing.T) {
	t.Run("does not hold the engine lock", func(t *testing.T) {
		root := t.TempDir()
		must(t, os.Mkdir(filepath.Join(root, "inbox"), 0750))
		write(t, filepath.Join(root, "inbox", "1a-work.md"), "Work")
		e, src := folderClaimEngine(t, root)
		e.sources.Store(replaceTestSource(e.currentSources(), delayedFolderSource{source: src, delay: 700 * time.Millisecond}))
		started := make(chan error, 1)
		go func() {
			e.mu.Lock()
			_, err := e.trigger("manual", time.Now())
			e.mu.Unlock()
			started <- err
		}()
		deadline := time.Now().Add(400 * time.Millisecond)
		free := false
		for !free && time.Now().Before(deadline) {
			if e.mu.TryLock() {
				free = e.startToken != ""
				e.mu.Unlock()
			}
			time.Sleep(5 * time.Millisecond)
		}
		must(t, <-started)
		if !free {
			t.Fatal("the engine was locked while a shared folder was read")
		}
	})

	t.Run("that never answers is skipped", func(t *testing.T) {
		grace := collectGrace
		collectGrace = 50 * time.Millisecond
		t.Cleanup(func() { collectGrace = grace })
		s := quietSettings(t, func(c config) { c["folders"]["schedule_by_name"] = false })
		good := namedMemorySource("good", time.Second)
		good.prompts["1a-good.md"] = []byte("Good")
		bad := hungSource{memorySource: namedMemorySource("hung", 50*time.Millisecond), hang: make(chan struct{}), reached: make(chan struct{})}
		bad.prompts["1a-bad.md"] = []byte("Bad")
		e := withSources(t, s, good, bad)
		started := make(chan *run, 1)
		go func() {
			e.mu.Lock()
			r, _ := e.trigger("manual", time.Now())
			e.mu.Unlock()
			started <- r
		}()
		select {
		case r := <-started:
			names := []string{}
			for _, p := range r.Steps {
				names = append(names, p.Name)
			}
			if !slices.Equal(names, []string{"good.1a-good.md"}) {
				t.Errorf("steps = %v", names)
			}
			close(bad.hang)
		case <-time.After(3 * time.Second):
			close(bad.hang)
			<-started
			t.Fatal("a source that never answers held up the start")
		}
	})
}

// Every start of a source that hangs would otherwise leave one more collection
// behind that never ends.
func TestSourcesOneHungCollection(t *testing.T) {
	grace := collectGrace
	collectGrace = 20 * time.Millisecond
	t.Cleanup(func() { collectGrace = grace })
	s := quietSettings(t, func(c config) { c["folders"]["schedule_by_name"] = false })
	// A second List would close reached again and panic.
	bad := hungSource{memorySource: namedMemorySource("hung", 20*time.Millisecond), hang: make(chan struct{}), reached: make(chan struct{})}
	bad.prompts["1a-bad.md"] = []byte("Bad")
	e := withSources(t, s, bad)
	for i := 0; i < 3; i++ {
		if _, err := triggered(e, "manual"); err == nil {
			t.Fatal("a source that hangs gave a run")
		}
		if last := e.sourceStates["hung"].LastStart; last == nil || last.Skipped != "timeout" {
			t.Fatalf("start %d = %+v", i, last)
		}
	}
	close(bad.hang)
	deadline := time.Now().Add(2 * time.Second)
	for {
		left := 0
		e.stuckCollections.Range(func(any, any) bool { left++; return true })
		if left == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the source answered and still counts as stuck")
		}
		time.Sleep(5 * time.Millisecond)
	}
}
