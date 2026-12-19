package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// A whole night with the real service and the real log files: the records it
// writes, how each start reads the stop before it, a log folder that cannot be
// written, and folding and hiding together (A3, A5, A6, A7 of the specification).

// nightHarness answers, fails in its first attempt, or fails always, by a word
// in its prompt. NIGHT_FAILURE is the last line of a failure.
const nightHarness = `#!/bin/sh
case "$1" in
*FAIL-ONCE*)
	if [ ! -e "$NIGHT_STATE/failed-once" ]; then
		: > "$NIGHT_STATE/failed-once"
		echo "${NIGHT_FAILURE:-tests failed}" >&2
		exit 1
	fi ;;
*FAIL-ALWAYS*)
	echo "${NIGHT_FAILURE:-tests failed}" >&2
	exit 1 ;;
esac
echo "The work is done"
`

// nightPrompts: 1a is done, 1b fails once and is then done, 1c fails without
// a retry, and 2c follows 1c.
var nightPrompts = map[string]string{
	"1a-done.md":    "Do the work",
	"1b-retried.md": "FAIL-ONCE Do the work",
	"1c-failed.md":  "---\nmax_retries: 0\n---\nFAIL-ALWAYS Do the work",
	"2c-follows.md": "Do the follow-up",
}

// theNight are the records of the night at info, by step; "" holds the
// records of the service and the run. The order is exact within each.
var theNight = map[string][]string{
	"":              {"service.started", "schedule.triggered", "run.started", "run.finished", "service.stopped"},
	"1a-done.md":    {"step.started", "step.done", "report.ready"},
	"1b-retried.md": {"step.started", "step.retrying", "step.started", "step.done", "report.ready"},
	"1c-failed.md":  {"step.started", "step.failed", "report.ready"},
	"2c-follows.md": {"step.skipped"},
}

// theResults are the state of each step and its report after the night.
var theResults = map[string]string{
	"1a-done.md":    "done, report ready",
	"1b-retried.md": "done, report ready",
	"1c-failed.md":  "failed, report ready",
	"2c-follows.md": "skipped, report ",
}

// nightModel is a model server that answers every report, after failing the
// first chat calls with 500.
func nightModel(t *testing.T, failFirst int) string {
	var mu sync.Mutex
	calls := 0
	failing := func() bool {
		mu.Lock()
		defer mu.Unlock()
		calls++
		return calls <= failFirst
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/tokenize":
			http.NotFound(w, r)
		case failing():
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(500)
			json.NewEncoder(w).Encode(map[string]string{"message": "KV cache full"})
		default:
			respond(w, map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": testSummary}}}})
		}
	}))
	t.Cleanup(server.Close)
	return server.URL
}

// nightSettings run nightHarness against the model server at model.
func nightSettings(t *testing.T, model string, extra func(config)) *settings {
	t.Helper()
	dir := t.TempDir()
	harness := filepath.Join(dir, "harness")
	write(t, harness, nightHarness)
	must(t, os.Chmod(harness, 0700))
	t.Setenv("NIGHT_STATE", dir)
	return testSettings(t, func(c config) {
		c["harness"]["command"] = []string{harness, "{prompt}"}
		c["report"]["url"] = model
		if extra != nil {
			extra(c)
		}
	})
}

// serveNight runs the night through the service, with the nightly start in the
// current minute in place of 17:00, and stops the service once every report is
// ready.
func serveNight(t *testing.T, s *settings) {
	t.Helper()
	got := captureEvents(t)
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	service := startService(t, ctx, s, nil)
	for deadline := time.Now().Add(30 * time.Second); len(got.named("run.finished")) == 0 || len(got.named("report.ready")) < 3; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("the night did not end: %v", eventNames(got.all()))
		}
	}
	stop()
	must(t, service.wait(t))
}

// nightRecord is what the order of a night needs of a record.
type nightRecord struct{ event, step string }

// wantNight fails unless the records are exactly theNight: the same per step
// and for the run, the service first and last, and every step between the
// start and the end of the run. Between chains and reports the order is free.
func wantNight(t *testing.T, records []nightRecord) {
	t.Helper()
	byStep := map[string][]string{}
	for _, r := range records {
		byStep[r.step] = append(byStep[r.step], r.event)
	}
	count := 0
	for step, want := range theNight {
		count += len(want)
		if !slices.Equal(byStep[step], want) {
			t.Errorf("records of %q: %v, want %v", step, byStep[step], want)
		}
	}
	for step := range byStep {
		if theNight[step] == nil {
			t.Errorf("records of %q, which is no step of the night: %v", step, byStep[step])
		}
	}
	if len(records) != count {
		t.Errorf("%d records, want %d", len(records), count)
	}
	if len(records) == 0 || records[0].event != "service.started" || records[len(records)-1].event != "service.stopped" {
		t.Fatalf("the service is not first and last: %v", records)
	}
	started := slices.Index(records, nightRecord{event: "run.started"})
	finished := slices.Index(records, nightRecord{event: "run.finished"})
	for i, r := range records {
		if strings.HasPrefix(r.event, "step.") && (i < started || i > finished) {
			t.Errorf("%s of %s is outside the run, at %d of %d to %d", r.event, r.step, i, started, finished)
		}
	}
}

// shareRecords are the records of every log file of the share, oldest first.
// A line that is not a whole record fails the test.
func shareRecords(t *testing.T, s *settings) []map[string]any {
	t.Helper()
	entries, err := listLogFiles(s.folder("logs"))
	must(t, err)
	var records []map[string]any
	for _, entry := range entries {
		if !entry.regular {
			t.Errorf("%s is not a file", entry.name)
			continue
		}
		for _, line := range fileLines(t, entry.path) {
			records = append(records, parseRecord(t, line))
		}
	}
	return records
}

func fileNight(records []map[string]any) []nightRecord {
	var night []nightRecord
	for _, r := range records {
		step, _ := r["step"].(string)
		night = append(night, nightRecord{event: fmt.Sprint(r["event"]), step: step})
	}
	return night
}

// nightResults are the state of each step and its report, from the run.json
// of the only run on the share.
func nightResults(t *testing.T, s *settings) map[string]string {
	t.Helper()
	ids := runsOnShare(s)
	if len(ids) != 1 {
		t.Fatalf("runs on the share: %v", ids)
	}
	b, err := os.ReadFile(filepath.Join(s.folder("results"), ids[0], ".state", "run.json"))
	must(t, err)
	var saved run
	must(t, json.Unmarshal(b, &saved))
	results := map[string]string{}
	for _, p := range saved.Steps {
		results[p.Name] = p.Status + ", report " + p.Report
	}
	return results
}

func wantResults(t *testing.T, s *settings) {
	t.Helper()
	got := nightResults(t, s)
	for step, want := range theResults {
		if got[step] != want {
			t.Errorf("%s: %q, want %q", step, got[step], want)
		}
	}
}

// TestNight: a night with one step done, one retried, one failed and one
// skipped writes exactly these 17 records to a real file (A3).
func TestNight(t *testing.T) {
	s := nightSettings(t, nightModel(t, 0), nightlyDueNow)
	prompts(t, s, nightPrompts)
	serveNight(t, s)
	wantResults(t, s)
	records := shareRecords(t, s)
	wantNight(t, fileNight(records))
	for _, r := range records {
		data := dataOf(r)
		switch r["event"] {
		case "service.started":
			if data["mode"] != "serve" || data["previous_stop"] != "none" {
				t.Errorf("started: %v", data)
			}
		case "step.retrying":
			if data["phase"] != "run" || data["exit_code"] != float64(1) {
				t.Errorf("retrying: %v", data)
			}
		case "step.failed":
			if data["cause"] != "attempt" || !slices.Contains(textList(data["last_lines"]), "tests failed") {
				t.Errorf("failed: %v", data)
			}
		case "step.skipped":
			if !strings.HasPrefix(fmt.Sprint(data["because"]), "1c") {
				t.Errorf("skipped: %v", data)
			}
		}
	}
}

// captureJournal gives the journal of the rest of the test.
func captureJournal(t *testing.T) *lockedBuffer {
	journal := &lockedBuffer{}
	events.mu.Lock()
	previous := events.journal
	events.journal = journal
	events.mu.Unlock()
	t.Cleanup(func() {
		events.mu.Lock()
		events.journal = previous
		events.mu.Unlock()
	})
	return journal
}

var journalRecord = regexp.MustCompile(`^(?:ERROR|WARN|INFO|DEBUG) (\S+)(?: run=\S+)?(?: step=(\S+))?`)

// journalNight are the records of the journal, as the order of a night needs them.
func journalNight(t *testing.T, journal string) []nightRecord {
	t.Helper()
	var night []nightRecord
	for _, line := range strings.Split(strings.TrimSuffix(journal, "\n"), "\n") {
		parts := journalRecord.FindStringSubmatch(line)
		if parts == nil {
			t.Fatalf("not a line of the journal: %q", line)
		}
		night = append(night, nightRecord{event: parts[1], step: parts[2]})
	}
	return night
}

// TestNightReadOnly: with a file in place of the log folder the night ends
// with the same results, and every record is in the journal (A6).
func TestNightReadOnly(t *testing.T) {
	s := nightSettings(t, nightModel(t, 0), nightlyDueNow)
	folder := s.folder("logs")
	must(t, os.RemoveAll(folder))
	write(t, folder, "a file in place of the log folder")
	prompts(t, s, nightPrompts)
	journal := captureJournal(t)
	serveNight(t, s)
	wantResults(t, s)
	night := journalNight(t, journal.String())
	if len(night) == 0 || night[0].event != "log.write_failed" {
		t.Fatalf("the journal does not begin with log.write_failed: %v", night)
	}
	wantNight(t, night[1:])
	if info, err := os.Stat(folder); err != nil || !info.Mode().IsRegular() {
		t.Errorf("the log folder changed: %v", err)
	}
}

// TestServiceFiles: four starts on one share, of which one finds its port
// taken and one is killed. Each start reads how the one before it stopped, and
// every line of the files can be read (A5).
func TestServiceFiles(t *testing.T) {
	if share := os.Getenv("NIGHTAGENT_TEST_KILLED_SERVICE"); share != "" {
		serveUntilKilled(share)
		return
	}
	s := testSettings(t, func(c config) { c["report"]["url"] = "" })
	startAndStop := func() {
		ctx, stop := context.WithCancel(context.Background())
		service := startService(t, ctx, s, nil)
		stop()
		must(t, service.wait(t))
	}
	newest := func() string {
		entries, err := listLogFiles(s.folder("logs"))
		must(t, err)
		return previousStop(entries).Stop
	}

	startAndStop()
	if stop := newest(); stop != "clean" {
		t.Fatalf("after a stop the next start reads %q", stop)
	}

	taken, err := net.Listen("tcp", "127.0.0.1:0")
	must(t, err)
	s.values["server"]["bind"] = "127.0.0.1"
	s.values["server"]["port"] = taken.Addr().(*net.TCPAddr).Port
	if err := serve(context.Background(), s, net.Listen); err == nil {
		t.Fatal("serve started on a port that is taken")
	}
	taken.Close()
	if stop := newest(); stop != "failed" {
		t.Fatalf("after a taken port the next start reads %q", stop)
	}

	killService(t, s)
	if stop := newest(); stop != "unclean" {
		t.Fatalf("after kill -9 the next start reads %q", stop)
	}

	startAndStop()
	var service []string
	for _, r := range shareRecords(t, s) {
		if name := fmt.Sprint(r["event"]); strings.HasPrefix(name, "service.") {
			service = append(service, strings.TrimSpace(name+" "+fmt.Sprint(dataOf(r)["previous_stop"])))
		}
	}
	want := []string{"service.started none", "service.stopped <nil>", "service.failed <nil>", "service.started failed", "service.started unclean", "service.stopped <nil>"}
	if !slices.Equal(service, want) {
		t.Errorf("records of the service:\n%v\nwant\n%v", service, want)
	}
	wantShareFree(t, s)
}

// killService starts the service in another process on the share of s, and
// kills it with SIGKILL once it has written service.started.
func killService(t *testing.T, s *settings) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestServiceFiles$")
	cmd.Env = append(os.Environ(), "NIGHTAGENT_TEST_KILLED_SERVICE="+s.path(s.str("folders", "share")))
	var output lockedBuffer
	cmd.Stdout, cmd.Stderr = &output, &output
	must(t, cmd.Start())
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	started := func() bool {
		entries, _ := listLogFiles(s.folder("logs"))
		for _, entry := range entries {
			b, _ := os.ReadFile(entry.path)
			if strings.Contains(string(b), `"previous_stop":"failed"`) {
				return true
			}
		}
		return false
	}
	for deadline := time.Now().Add(15 * time.Second); !started(); time.Sleep(20 * time.Millisecond) {
		select {
		case err := <-exited:
			t.Fatalf("the service ended before it was killed: %v\n%s", err, output.String())
		default:
		}
		if time.Now().After(deadline) {
			cmd.Process.Kill()
			<-exited
			t.Fatalf("the service did not start:\n%s", output.String())
		}
	}
	must(t, cmd.Process.Signal(syscall.SIGKILL))
	<-exited
}

// serveUntilKilled is the service of the other process of TestServiceFiles.
func serveUntilKilled(share string) {
	c := defaults()
	c["folders"]["share"] = share
	c["report"]["url"] = ""
	s, err := effective(filepath.Join(share, "nightagent.yaml"), c)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(3)
	}
	err = serve(context.Background(), s, func(network, _ string) (net.Listener, error) { return net.Listen(network, "127.0.0.1:0") })
	fmt.Fprintln(os.Stderr, "serve ended:", err)
	os.Exit(4)
}

// togetherToken is the report token, a secret of the settings.
const togetherToken = "night-token-4c1e"

// TestEventsTogether: folding and hiding with the real parts and real files,
// at info and at debug (A6, A7, A20).
func TestEventsTogether(t *testing.T) {
	for _, level := range []string{"info", "debug"} {
		t.Run(level, func(t *testing.T) { eventsTogether(t, level) })
	}
}

// eventsTogether: five wrong passwords, three failed reports, 20 failed saves
// of run.json, and a step that fails with the token in its last line.
func eventsTogether(t *testing.T, level string) {
	t.Setenv("NIGHT_FAILURE", "the model server refused the token "+togetherToken)
	s := nightSettings(t, nightModel(t, 3), func(c config) {
		c["logs"]["level"] = level
		c["server"]["username"] = "operator"
		c["server"]["password"] = "right-password"
		c["report"]["token"] = togetherToken
	})
	s.values["chains"]["repo"] = testRepo(t, s)
	prompts(t, s, map[string]string{
		"1a-done.md":   "Do the work",
		"2a-failed.md": "---\nmax_retries: 0\nskip_report: true\n---\nFAIL-ALWAYS Do the work",
	})
	journal := captureJournal(t)
	e, err := newEngine(s)
	must(t, err)
	t.Cleanup(e.close)
	e.mode = "serve"
	e.started("127.0.0.1:0", "NightAgent "+version+" listening on 127.0.0.1:0")
	e.startLoop()
	id := startTest(t, e)
	finish(t, e, id, func(r *run) bool { return ended(r) && r.getStep("1a-done.md").Report == "ready" })

	for i := 0; i < 5; i++ {
		if response := send(e, "GET", "/api/prompts", "", func(r *http.Request) { r.SetBasicAuth("operator", "wrong-password") }); response.Code != 401 {
			t.Fatalf("a wrong password: %d", response.Code)
		}
	}
	if response := send(e, "GET", "/api/prompts", "", func(r *http.Request) { r.SetBasicAuth("operator", "right-password") }); response.Code != 200 {
		t.Fatalf("the right password: %d", response.Code)
	}
	state := e.statePath(id)
	must(t, os.Remove(state))
	must(t, os.MkdirAll(state, 0750))
	write(t, filepath.Join(state, "keep"), "a folder in place of run.json")
	locked(e, id, func(r *run) {
		for i := 0; i < 20; i++ {
			e.persist(r)
		}
	})
	e.shutdown("signal", nil)

	records := shareRecords(t, s)
	for event, repeats := range map[string]float64{"login.refused": 4, "report.failed": 2, "run.state_failed": 19} {
		var found []map[string]any
		for _, r := range records {
			if r["event"] == event {
				found = append(found, r)
			}
		}
		if len(found) != 2 || found[0]["repeats"] != nil || found[1]["repeats"] != repeats {
			t.Errorf("%s: %d records, want one and one with repeats %v: %v", event, len(found), repeats, found)
		}
	}
	for _, event := range []string{"request.handled", "git.command", "model.called"} {
		written := slices.ContainsFunc(records, func(r map[string]any) bool { return r["event"] == event })
		if written != (level == "debug") {
			t.Errorf("%s written at %s: %v", event, level, written)
		}
	}
	var failed map[string]any
	for _, r := range records {
		if r["event"] == "step.failed" {
			failed = dataOf(r)
		}
	}
	if lines := textList(failed["last_lines"]); len(lines) == 0 || !strings.Contains(lines[len(lines)-1], "[hidden]") {
		t.Errorf("the last line of the failed step: %v", lines)
	}
	files, err := filepath.Glob(filepath.Join(s.folder("logs"), "*"))
	must(t, err)
	for _, file := range files {
		if b, err := os.ReadFile(file); err != nil || strings.Contains(string(b), togetherToken) {
			t.Errorf("%s holds the token: %v", filepath.Base(file), err)
		}
	}
	if strings.Contains(journal.String(), togetherToken) {
		t.Error("the journal holds the token")
	}
}
