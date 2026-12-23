package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestSourcesPublish(t *testing.T) {
	t.Run("copies every local output without following links", func(t *testing.T) {
		e, src, r, p := publishTestRun(t, "team")
		stem := outputName(p.Name, "")
		results := filepath.Join(e.s.folder("results"), r.ID)
		must(t, os.Mkdir(filepath.Join(results, stem), 0750))
		write(t, filepath.Join(results, stem+".md"), "answer")
		write(t, filepath.Join(results, stem+".diff"), "patch")
		write(t, filepath.Join(results, stem, "artifact.txt"), "artifact")
		write(t, filepath.Join(e.s.folder("responses"), r.ID, stem+".html"), "report")
		outside := filepath.Join(t.TempDir(), "secret")
		write(t, outside, "secret")
		must(t, os.Symlink(outside, filepath.Join(results, stem, "secret-link")))

		dispatchPublishTest(e, time.Now())
		waitPublishState(t, e, r.ID, p.Name, "done")
		src.mu.Lock()
		published := append([]outputSet(nil), src.published...)
		src.mu.Unlock()
		if len(published) != 1 {
			t.Fatalf("published = %+v", published)
		}
		var rels []string
		for _, file := range published[0].Files {
			rels = append(rels, file.Rel)
		}
		slices.Sort(rels)
		want := []string{
			"responses/" + r.ID + "/" + stem + ".html",
			"results/" + r.ID + "/" + stem + ".diff",
			"results/" + r.ID + "/" + stem + ".md",
			"results/" + r.ID + "/" + stem + "/artifact.txt",
		}
		if !slices.Equal(rels, want) || published[0].Folder != "results/"+r.ID+"/"+stem+"/" {
			t.Fatalf("output set = %+v, want %v", published[0], want)
		}
	})

	t.Run("failure backs off and later recovers", func(t *testing.T) {
		got := captureEvents(t)
		e, src, r, p := publishTestRun(t, "retry")
		src.publishErr = errors.New("storage is down")
		now := time.Now()
		dispatchPublishTest(e, now)
		failed := waitPublishState(t, e, r.ID, p.Name, "queued")
		if failed.Tries != 1 || failed.Error != "storage is down" || failed.Next.Before(now.Add(55*time.Second)) || failed.Next.After(now.Add(65*time.Second)) {
			t.Fatalf("failed publish = %+v", failed)
		}
		if events := got.named("source.publish_failed"); len(events) != 1 {
			t.Fatalf("publish failures = %+v", events)
		}
		src.mu.Lock()
		src.publishErr = nil
		src.mu.Unlock()
		dispatchPublishTest(e, failed.Next.Add(time.Second))
		done := waitPublishState(t, e, r.ID, p.Name, "done")
		if done.Tries != 1 || done.Error != "" || done.At.IsZero() {
			t.Fatalf("recovered publish = %+v", done)
		}
	})

	t.Run("one per source and two total", func(t *testing.T) {
		s := quietSettings(t, func(c config) { c["folders"]["schedule_by_name"] = false })
		blocked := make(chan struct{})
		a := publishMemory("a")
		b := publishMemory("b")
		c := publishMemory("c")
		reachedA, reachedB, reachedC := make(chan struct{}, 2), make(chan struct{}, 2), make(chan struct{}, 2)
		for i, src := range []*memorySource{a, b, c} {
			src.slow = blocked
			src.reached = []chan struct{}{reachedA, reachedB, reachedC}[i]
		}
		e := withSources(t, s, a, b, c)
		e.mu.Lock()
		r, err := e.createRun(time.Now(), []prompt{
			{Name: "a.1a-one.md", Chain: "a.one", Raw: []byte("one"), Source: "a"},
			{Name: "a.1b-two.md", Chain: "a.two", Raw: []byte("two"), Source: "a"},
			{Name: "b.1c-three.md", Chain: "b.three", Raw: []byte("three"), Source: "b"},
			{Name: "c.1d-four.md", Chain: "c.four", Raw: []byte("four"), Source: "c"},
		}, nil, nil, "manual")
		must(t, err)
		r.Finished = time.Now()
		for _, p := range r.Steps {
			p.Status, p.Finished = "done", r.Finished
			e.queuePublish(p)
		}
		must(t, e.persist(r))
		e.mu.Unlock()
		dispatchPublishTest(e, time.Now())
		waitReached(t, reachedA)
		waitReached(t, reachedB)
		select {
		case <-reachedA:
			t.Fatal("two publishes started for one source")
		case <-reachedC:
			t.Fatal("more than two publishes started")
		case <-time.After(100 * time.Millisecond):
		}
		close(blocked)
		e.tasks.Wait()
	})

	t.Run("removed source is skipped and publishing recovers after restart", func(t *testing.T) {
		e, _, r, p := publishTestRun(t, "gone")
		current := e.currentSources()
		next := &sourceSet{byID: map[string]source{}}
		for _, src := range current.list {
			if src.Config().ID == defaultSourceID {
				next.list = append(next.list, src)
				next.byID[defaultSourceID] = src
			}
		}
		e.sources.Store(next)
		dispatchPublishTest(e, time.Now())
		if state := waitPublishState(t, e, r.ID, p.Name, "skipped"); state.Error == "" {
			t.Fatalf("removed source state = %+v", state)
		}

		e.mu.Lock()
		p.Publish = &publishState{State: "publishing"}
		must(t, e.persist(r))
		e.runs = nil
		must(t, e.recover())
		recovered := e.getRun(r.ID).getStep(p.Name).Publish
		e.mu.Unlock()
		if recovered.State != "queued" || recovered.Next.IsZero() {
			t.Fatalf("recovered publish = %+v", recovered)
		}
	})

	t.Run("folder output mirrors the step folder", func(t *testing.T) {
		root := t.TempDir()
		must(t, os.Mkdir(filepath.Join(root, "inbox"), 0750))
		must(t, os.Mkdir(filepath.Join(root, "outputs"), 0750))
		s := quietSettings(t, nil)
		config := sourceConfig{ID: "folder", Kind: "folder", Enabled: true, Timeout: time.Second, Fields: map[string]any{"path": root, "inbox": "inbox", "outputs": "outputs"}}
		opened, err := openFolderSource(config, sourceEnv{Settings: s})
		must(t, err)
		local := filepath.Join(t.TempDir(), "new.txt")
		write(t, local, "new")
		stale := filepath.Join(root, "outputs", "results", "run", "step", "stale.txt")
		must(t, os.MkdirAll(filepath.Dir(stale), 0750))
		write(t, stale, "stale")
		out := outputSet{Run: "run", Step: "step.md", Folder: "results/run/step/", Files: []outputFile{{Rel: "results/run/step/new.txt", Path: local}}}
		must(t, opened.Publish(context.Background(), out))
		if raw, err := os.ReadFile(filepath.Join(root, "outputs", "results", "run", "step", "new.txt")); err != nil || string(raw) != "new" {
			t.Fatalf("published file = %q, %v", raw, err)
		}
		if _, err := os.Stat(stale); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("stale output stayed: %v", err)
		}
	})

	t.Run("fake claude writes step files", func(t *testing.T) {
		s := quietSettings(t, func(c config) {
			c["folders"]["schedule_by_name"] = false
			c["report"]["url"] = ""
		})
		src := publishMemory("files")
		src.config.ScheduleByName = true
		src.prompts["1a-files.md"] = []byte("---\nskip_report: true\n---\n[FILES]")
		e := withSources(t, s, src)
		e.startLoop()
		id := startTest(t, e)
		done := finish(t, e, id, func(r *run) bool {
			return !r.Finished.IsZero() && r.Steps[0].Publish != nil && r.Steps[0].Publish.State == "done"
		})
		folder := filepath.Join(s.folder("results"), id, outputName(done.Steps[0].Name, ""))
		raw, err := os.ReadFile(filepath.Join(folder, "artifact.txt"))
		if err != nil || !strings.Contains(string(raw), "fake") {
			t.Fatalf("fake files = %q, %v", raw, err)
		}
	})
}

func publishMemory(id string) *memorySource {
	return newMemorySource(sourceConfig{ID: id, Kind: "memory", Name: id, Enabled: true, Timeout: time.Second, Fields: map[string]any{"outputs": "outputs"}})
}

func publishTestRun(t *testing.T, sourceID string) (*engine, *memorySource, *run, *step) {
	t.Helper()
	s := quietSettings(t, func(c config) { c["folders"]["schedule_by_name"] = false })
	src := publishMemory(sourceID)
	e := withSources(t, s, src)
	e.mu.Lock()
	r, err := e.createRun(time.Now(), []prompt{{Name: sourceID + ".1a-work.md", Chain: sourceID + ".a", Raw: []byte("work"), Source: sourceID, File: "1a-work.md"}}, nil, nil, "manual")
	must(t, err)
	p := r.Steps[0]
	p.Status, p.Finished, r.Finished = "done", time.Now(), time.Now()
	e.queuePublish(p)
	must(t, e.persist(r))
	e.mu.Unlock()
	return e, src, r, p
}

func dispatchPublishTest(e *engine, now time.Time) {
	e.mu.Lock()
	e.dispatch(now)
	e.mu.Unlock()
}

func waitPublishState(t *testing.T, e *engine, runID, step, state string) publishState {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		e.mu.Lock()
		p := e.getRun(runID).getStep(step).Publish
		got := *p
		e.mu.Unlock()
		if got.State == state {
			return got
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("publish did not become %s", state)
	return publishState{}
}

func waitReached(t *testing.T, reached <-chan struct{}) {
	t.Helper()
	select {
	case <-reached:
	case <-time.After(2 * time.Second):
		t.Fatal("publish did not start")
	}
}
