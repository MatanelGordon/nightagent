package main

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// nightS3 is a by-name S3 source on the fake, without waits between tries.
func nightS3(t *testing.T, s *settings, fake *fakeS3, id string) *s3Source {
	t.Helper()
	config := testS3Config(fake)
	config.ID = id
	opened, err := openS3Source(config, sourceEnv{Settings: s, StateDir: t.TempDir()})
	must(t, err)
	src := opened.(*s3Source)
	src.client.backoff = func(time.Duration) {}
	return src
}

// nightOver is true when the run and every copy of it ended.
func nightOver(r *run) bool {
	if r.Finished.IsZero() {
		return false
	}
	for _, p := range r.Steps {
		if p.Source != "" && (p.Publish == nil || p.Publish.State != "done") {
			return false
		}
	}
	return true
}

// stepStates writes the steps of a run as "name state", in order of name.
func stepStates(r run) []string {
	var states []string
	for _, p := range r.Steps {
		states = append(states, p.Name+" "+p.Status)
	}
	slices.Sort(states)
	return states
}

// TestSourcesNight is a night over the share, a second folder and two buckets,
// with one bucket down. The next night takes the prompt of that one.
func TestSourcesNight(t *testing.T) {
	got := captureEvents(t)
	s := quietSettings(t, func(c config) { c["folders"]["schedule_by_name"] = true })
	prompts(t, s, map[string]string{"1a-share.md": "Share work"})

	root := t.TempDir()
	inbox, outputs := filepath.Join(root, "inbox"), filepath.Join(root, "outputs")
	must(t, os.Mkdir(inbox, 0750))
	must(t, os.Mkdir(outputs, 0750))
	write(t, filepath.Join(inbox, "1a-first.md"), "First [FILES]")
	write(t, filepath.Join(inbox, "2a-second.md"), "Second")
	folder, err := openFolderSource(sourceConfig{
		ID: "team", Kind: "folder", Enabled: true, ScheduleByName: true, Snapshot: "move", Timeout: 30 * time.Second,
		Fields: map[string]any{"path": root, "inbox": "inbox", "outputs": "outputs"},
	}, sourceEnv{Settings: s, StateDir: t.TempDir()})
	must(t, err)

	bucket, down := newFakeS3(t), newFakeS3(t)
	bucket.put("team/inbox/1a-remote.md", "Remote [FILES]")
	bucket.put("team/inbox/1a-remote.files/data.txt", "data")
	bucket.put("team/inbox/1b-other.md", "Other")
	down.put("team/inbox/1a-later.md", "Later")
	down.fail("GET LIST", 1<<20, http.StatusServiceUnavailable, "ServiceUnavailable")

	e := withSources(t, s, folder, nightS3(t, s, bucket, "bucket"), nightS3(t, s, down, "lab"))
	e.startLoop()
	first := finish(t, e, startTest(t, e), nightOver)
	want := []string{"1a-share.md done", "bucket.1a-remote.md done", "bucket.1b-other.md done", "team.1a-first.md done", "team.2a-second.md done"}
	if states := stepStates(first); !slices.Equal(states, want) {
		t.Fatalf("the first night = %q, want %q", states, want)
	}
	if skipped := got.named("source.skipped"); len(skipped) != 1 || !is(skipped[0], "source", "lab") || !is(skipped[0], "reason", "unavailable") {
		t.Fatalf("skipped = %+v", skipped)
	}

	answer := func(id, stem string) string {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join(s.folder("results"), id, stem+".md"))
		must(t, err)
		return string(raw)
	}
	copied := func(path string) string {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join(outputs, filepath.FromSlash(path)))
		must(t, err)
		return string(raw)
	}
	results := "results/" + first.ID + "/"
	for _, stem := range []string{"team.1a-first", "team.2a-second"} {
		if copied(results+stem+".md") != answer(first.ID, stem) {
			t.Errorf("the copy of %s differs from the answer", stem)
		}
	}
	if copied(results+"team.1a-first/artifact.txt") != "fake step artifact\n" {
		t.Error("the step files of the folder source were not copied")
	}
	wantKeys := []string{
		"team/outputs/" + results + "bucket.1a-remote.md",
		"team/outputs/" + results + "bucket.1a-remote/artifact.txt",
		"team/outputs/" + results + "bucket.1b-other.md",
	}
	// Nothing else is left: no prompt, no file of one, and no claim.
	if keys := bucket.keys(""); !slices.Equal(keys, wantKeys) {
		t.Errorf("the bucket holds %q, want %q", keys, wantKeys)
	}
	if string(bucket.object(wantKeys[2])) != answer(first.ID, "bucket.1b-other") {
		t.Error("the copy in the bucket differs from the answer")
	}
	for _, dir := range []string{inbox, s.folder("inbox")} {
		if waiting, err := filepath.Glob(filepath.Join(dir, "*.md")); err != nil || len(waiting) != 0 {
			t.Errorf("%s still holds %q, %v", dir, waiting, err)
		}
	}
	if keys := down.keys(""); !slices.Equal(keys, []string{"team/inbox/1a-later.md"}) {
		t.Errorf("the source that was down holds %q", keys)
	}
	for _, record := range got.named("step.done") {
		source := first.getStep(record.Step).Source
		if fieldText(record.Data["source"]) != source {
			t.Errorf("step.done of %s has the source %v, want %q", record.Step, record.Data["source"], source)
		}
	}

	down.fail("GET LIST", 0, 0, "")
	second := finish(t, e, startTest(t, e), nightOver)
	if states := stepStates(second); !slices.Equal(states, []string{"lab.1a-later.md done"}) {
		t.Fatalf("the second night = %q", states)
	}
	if keys := down.keys(""); !slices.Equal(keys, []string{"team/outputs/results/" + second.ID + "/lab.1a-later.md"}) {
		t.Errorf("the source that was down now holds %q", keys)
	}
}

// startInstance starts the night of one NightAgent. A run is nil when the
// others left nothing for it.
func startInstance(e *engine) (string, error) {
	r, err := triggered(e, "manual")
	var refused *startError
	if errors.As(err, &refused) && refused.Reason == "nothing" {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return r.ID, nil
}

// twoInstances are two engines, each with its own share, on one bucket that
// holds count prompts of a chain each. Its texts are the prompts it holds.
func twoInstances(t *testing.T, count int) (fake *fakeS3, engines [2]*engine, texts []string) {
	t.Helper()
	fake = newFakeS3(t)
	for i := range count {
		text := fmt.Sprintf("Prompt number %02d", i)
		fake.put(fmt.Sprintf("team/inbox/1%c-work.md", 'a'+i), text)
		texts = append(texts, text)
	}
	for i := range engines {
		s := quietSettings(t, func(c config) { c["folders"]["schedule_by_name"] = false })
		engines[i] = withSources(t, s, nightS3(t, s, fake, "bucket"))
		engines[i].startLoop()
	}
	return fake, engines, texts
}

// wantEachOnce fails unless the harness was started once for each text, and
// the bucket holds one copy of each answer and nothing else. The runs ended.
func wantEachOnce(t *testing.T, fake *fakeS3, texts []string) {
	t.Helper()
	sessions, err := filepath.Glob(filepath.Join(os.Getenv("FAKE_CLAUDE_STATE"), "nightagent-fake-*"))
	must(t, err)
	var ran []string
	for _, path := range sessions {
		raw, err := os.ReadFile(path)
		must(t, err)
		ran = append(ran, string(raw))
	}
	slices.Sort(ran)
	if !slices.Equal(ran, texts) {
		t.Errorf("the harness got %q, want each of %q once", ran, texts)
	}
	keys := fake.keys("")
	copies := fake.keys("team/outputs/results/")
	if len(keys) != len(copies) {
		t.Errorf("the bucket holds more than copies: %q", keys)
	}
}

// TestSourcesNightTwoInstances: two NightAgents on one bucket run every prompt once.
func TestSourcesNightTwoInstances(t *testing.T) {
	const claims = "team/.nightagent/claims/"
	t.Run("at the same time", func(t *testing.T) {
		fake, engines, texts := twoInstances(t, 12)
		// Each start claims one prompt after another, so the first two claims
		// that wait for each other here come from two starts that both have
		// read every prompt.
		arrived := make(chan struct{}, 2)
		both := make(chan struct{})
		go func() {
			<-arrived
			<-arrived
			close(both)
		}()
		fake.before = func(method, key string) {
			if method == http.MethodPut && strings.HasPrefix(key, claims) {
				select {
				case <-both:
				case arrived <- struct{}{}:
					<-both
				}
			}
		}
		type started struct {
			id  string
			err error
		}
		var results [2]chan started
		for i, e := range engines {
			results[i] = make(chan started, 1)
			go func() {
				id, err := startInstance(e)
				results[i] <- started{id, err}
			}()
		}
		var files []string
		for i, e := range engines {
			start := <-results[i]
			must(t, start.err)
			if start.id == "" {
				continue
			}
			done := finish(t, e, start.id, nightOver)
			for _, p := range done.Steps {
				files = append(files, p.File)
				if p.Status != "done" {
					t.Errorf("%s of instance %d is %s", p.Name, i, p.Status)
				}
			}
		}
		slices.Sort(files)
		if len(files) != len(texts) || len(slices.Compact(files)) != len(texts) {
			t.Errorf("the two runs hold %q", files)
		}
		wantEachOnce(t, fake, texts)
	})

	t.Run("one claims after the other finished", func(t *testing.T) {
		fake, engines, texts := twoInstances(t, 3)
		held, release := make(chan struct{}), make(chan struct{})
		first := make(chan struct{}, 1)
		first <- struct{}{}
		fake.before = func(method, key string) {
			if method != http.MethodPut || !strings.HasPrefix(key, claims) {
				return
			}
			select {
			case <-first:
				close(held)
				<-release
			default:
			}
		}
		late := make(chan error, 1)
		lateID := ""
		go func() {
			id, err := startInstance(engines[0])
			lateID = id
			late <- err
		}()
		<-held // it has read every prompt and claims the first
		id, err := startInstance(engines[1])
		if err == nil {
			finish(t, engines[1], id, nightOver)
		}
		close(release)
		must(t, err)
		must(t, <-late)
		if lateID != "" {
			t.Errorf("the late start made the run %s of prompts that had run", lateID)
			finish(t, engines[0], lateID, nightOver)
		}
		wantEachOnce(t, fake, texts)
	})
}
