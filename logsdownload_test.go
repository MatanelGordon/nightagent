package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Downloads: the range as JSON lines and as text, with a last line that says
// how many rows it has, and a run as ZIP with a README that says what is
// missing, its secrets hidden everywhere, and nothing written to the disk.

// logDownloadTestNight is a run of three steps: one whose session is cut, one
// whose session was removed, and one with a link in place of its step log.
func logDownloadTestNight(t *testing.T) (*engine, *settings, *run) {
	t.Helper()
	t.Setenv("NIGHTAGENT_TEST_ZIP_TOKEN", `zip"secret-12345678`)
	night := &run{ID: "2026-12-18_1700", Started: logReadTestDay, Finished: logReadTestDay.Add(time.Hour), Steps: []*step{
		{Name: "01a-tests.md", Status: "done", Attempts: 1, Output: &outputState{State: "cut", At: logReadTestDay.Add(time.Minute), LimitMB: 200}},
		{Name: "02a-docs.md", Status: "done", Attempts: 1, Output: &outputState{State: "removed", At: logReadTestDay.Add(7 * 24 * time.Hour), KeepDays: 7}},
		{Name: "03a-link.md", Status: "failed", Attempts: 2},
		{Name: "04a-never.md", Status: "done", Attempts: 1},
	}}
	e, s := logReadTestEngine(t, night)
	other := where{Run: "2026-12-17_1700"}
	logReadTestFile(t, s, logReadTestDay,
		logReadTestRecord(logReadTestDay, "run.started", where{Run: night.ID}, "the night began", nil),
		logReadTestRecord(logReadTestDay.Add(time.Second), "run.started", other, "another run", nil),
		logReadTestRecord(logReadTestDay.Add(2*time.Second), "step.failed", where{Run: night.ID, Step: "03a-link.md"}, `it said zip"secret-12345678`, fields{"err": "boom"}))
	tests := where{Run: night.ID, Step: "01a-tests.md"}
	logReadTestSession(t, s, tests, []string{
		"[NightAgent] attempt at 2026-12-18T17:00:00+02:00 (resuming: false)",
		`{"type":"assistant","message":{"content":[{"type":"text","text":"the token is zip\"secret-12345678"}]}}`,
		"[stderr] zip\"secret-12345678",
	}, []int64{logReadTestDay.UnixMilli(), logReadTestDay.Add(time.Second).UnixMilli(), logReadTestDay.Add(2 * time.Second).UnixMilli()}, time.Time{})
	link := logReadStepLog(s.folder("results"), where{Run: night.ID, Step: "03a-link.md"})
	elsewhere := filepath.Join(t.TempDir(), "elsewhere.log")
	write(t, elsewhere, "secret elsewhere\n")
	must(t, os.Symlink(elsewhere, link))
	write(t, filepath.Join(s.folder("results"), night.ID, "01a-tests.md"), "answer with zip\"secret-12345678\n")
	write(t, filepath.Join(s.folder("results"), night.ID, "02a-docs.md"), "the docs\n")
	must(t, os.MkdirAll(filepath.Join(s.folder("results"), night.ID, ".state"), 0750))
	b, err := json.Marshal(night)
	must(t, err)
	write(t, filepath.Join(s.folder("results"), night.ID, ".state", "run.json"), string(b))
	return e, s, night
}

func logDownloadTestGet(t *testing.T, e *engine, q logQuery) *httptest.ResponseRecorder {
	t.Helper()
	response := httptest.NewRecorder()
	e.logDownload(response, httptest.NewRequest("GET", "/api/logs/download", nil), q)
	return response
}

func TestLogDownload(t *testing.T) {
	e, s, night := logDownloadTestNight(t)
	before := shareFiles(t, s)
	q := logQuery{From: logReadTestDay.Add(-time.Hour), To: logReadTestDay.Add(time.Hour), App: true, AllSteps: true}
	t.Run("JSON lines", func(t *testing.T) {
		q.Format = "jsonl"
		response := logDownloadTestGet(t, e, q)
		lines := strings.Split(strings.TrimSuffix(response.Body.String(), "\n"), "\n")
		if response.Code != 200 || response.Header().Get("Content-Disposition") != `attachment; filename="nightagent-20261218T140000Z.jsonl"` || !strings.HasPrefix(lines[0], `{"note":"NightAgent log from 2026-12-18 16:00:00 to 2026-12-18 18:00:00`) {
			t.Fatalf("%d %v %s", response.Code, response.Header(), lines[0])
		}
		if want := `{"end":true,"rows":6,"damaged":0}`; len(lines) != 8 || lines[7] != want {
			t.Fatalf("%d lines, the last %s", len(lines), lines[len(lines)-1])
		}
		var row logRow
		must(t, json.Unmarshal([]byte(lines[1]), &row))
		if row.Message != "the night began" || strings.Contains(response.Body.String(), "12345678") {
			t.Errorf("%s", response.Body)
		}
	})
	t.Run("text", func(t *testing.T) {
		q.Format = "text"
		response := logDownloadTestGet(t, e, q)
		lines := strings.Split(strings.TrimSuffix(response.Body.String(), "\n"), "\n")
		want := []string{
			"# NightAgent log from 2026-12-18 16:00:00 to 2026-12-18 18:00:00 (Asia/Jerusalem). This file is complete only when its last line gives the number of rows.",
			"2026-12-18 17:00:00.000 INFO run.started run=2026-12-18_1700 the night began",
			"2026-12-18 17:00:00.000 INFO session.attempt run=2026-12-18_1700 step=01a-tests.md Attempt 1 began, with a new session · attempt=1",
			"2026-12-18 17:00:01.000 INFO run.started run=2026-12-17_1700 another run",
			"2026-12-18 17:00:01.000 INFO session.said run=2026-12-18_1700 step=01a-tests.md the token is [hidden] · attempt=1",
			"2026-12-18 17:00:02.000 ERROR step.failed run=2026-12-18_1700 step=03a-link.md it said [hidden] · err=boom",
			"2026-12-18 17:00:02.000 WARN session.stderr run=2026-12-18_1700 step=01a-tests.md [hidden] · attempt=1",
			"# End: 6 rows.",
		}
		if response.Code != 200 || response.Header().Get("Content-Type") != "text/plain; charset=utf-8" || !reflect.DeepEqual(lines, want) {
			t.Fatalf("%d\n%s", response.Code, strings.Join(lines, "\n"))
		}
	})
	t.Run("a run as ZIP", func(t *testing.T) {
		response := logDownloadTestGet(t, e, logQuery{Run: night.ID})
		if response.Code != 200 || response.Header().Get("Content-Type") != "application/zip" || response.Header().Get("Content-Disposition") != `attachment; filename="nightagent-2026-12-18_1700.zip"` {
			t.Fatalf("%d %v", response.Code, response.Header())
		}
		archive, err := zip.NewReader(bytes.NewReader(response.Body.Bytes()), int64(response.Body.Len()))
		must(t, err)
		files := map[string]string{}
		for _, file := range archive.File {
			f, err := file.Open()
			must(t, err)
			b, err := io.ReadAll(f)
			must(t, err)
			files[file.Name] = string(b)
		}
		var names []string
		for name, content := range files {
			names = append(names, name)
			if strings.Contains(content, "12345678") || strings.Contains(content, "elsewhere") {
				t.Errorf("%s shows a secret or the file behind a link: %s", name, content)
			}
		}
		wantNames := []string{"2026-12-18_1700/README.txt", "2026-12-18_1700/answers/01a-tests.md", "2026-12-18_1700/answers/02a-docs.md", "2026-12-18_1700/records.jsonl", "2026-12-18_1700/run.json",
			"2026-12-18_1700/sessions.jsonl", "2026-12-18_1700/sessions/01a-tests.md.log", "2026-12-18_1700/sessions/01a-tests.md.times"}
		if !reflect.DeepEqual(logDownloadTestSorted(names), wantNames) {
			t.Fatalf("the ZIP has %v", logDownloadTestSorted(names))
		}
		if records := strings.Split(strings.TrimSpace(files["2026-12-18_1700/records.jsonl"]), "\n"); len(records) != 2 || !strings.Contains(records[1], `"message":"it said [hidden]"`) {
			t.Errorf("records %q", records)
		}
		if files["2026-12-18_1700/answers/01a-tests.md"] != "answer with [hidden]\n" || !strings.Contains(files["2026-12-18_1700/sessions/01a-tests.md.log"], `{"type":"assistant","message":{"content":[{"type":"text","text":"the token is [hidden]"}]}}`) {
			t.Errorf("answer %q, session %q", files["2026-12-18_1700/answers/01a-tests.md"], files["2026-12-18_1700/sessions/01a-tests.md.log"])
		}
		var state run
		if err := json.Unmarshal([]byte(files["2026-12-18_1700/run.json"]), &state); err != nil || len(state.Steps) != 4 {
			t.Errorf("run.json %v: %s", err, files["2026-12-18_1700/run.json"])
		}
		readme := files["2026-12-18_1700/README.txt"]
		for _, want := range []string{"01a-tests.md: its session was cut at the limit of 200 MB", "02a-docs.md: its session was removed after 7 days", "03a-link.md: its session is not a regular file", "04a-never.md: its session is missing", "04a-never.md: its answer is missing", "[hidden]"} {
			if !strings.Contains(readme, want) {
				t.Errorf("README.txt lacks %q:\n%s", want, readme)
			}
		}
	})
	if after := shareFiles(t, s); !reflect.DeepEqual(before, after) {
		t.Errorf("the downloads changed the share:\n%v\n%v", before, after)
	}
}

func logDownloadTestSorted(names []string) []string {
	sorted := append([]string(nil), names...)
	for i := range sorted {
		for j := i + 1; j < len(sorted); j++ {
			if sorted[j] < sorted[i] {
				sorted[i], sorted[j] = sorted[j], sorted[i]
			}
		}
	}
	return sorted
}

// logDownloadTestGone is a client that goes away at the first bytes.
type logDownloadTestGone struct {
	header http.Header
	cancel context.CancelFunc
	writes int
}

func (g *logDownloadTestGone) Header() http.Header { return g.header }
func (g *logDownloadTestGone) WriteHeader(int)     {}
func (g *logDownloadTestGone) Write(p []byte) (int, error) {
	g.writes++
	g.cancel()
	return 0, errors.New("the client went away")
}

// TestLogDownloadGone: a client that goes away at the first bytes ends the
// download of a range and of a ZIP, long before they have read their session.
func TestLogDownloadGone(t *testing.T) {
	e, s, night := logDownloadTestNight(t)
	path := logReadStepLog(s.folder("results"), where{Run: night.ID, Step: "01a-tests.md"})
	var lines []string
	for i := 0; len(lines) < 60000; i++ {
		sum := sha256.Sum256([]byte(strconv.Itoa(i)))
		lines = append(lines, fmt.Sprintf("[stderr] %x %x", sum, sha256.Sum256(sum[:]))) // as little to compress as a log has
	}
	logReadTestAppend(t, path, logReadTestDay.Add(3*time.Second).UnixMilli(), lines...)
	info, err := os.Stat(path)
	must(t, err)
	for _, q := range []logQuery{{Run: night.ID}, {From: logReadTestDay.Add(-time.Hour), App: true, AllSteps: true, Format: "jsonl"}} {
		ctx, cancel := context.WithCancel(context.Background())
		w := &logDownloadTestGone{header: http.Header{}, cancel: cancel}
		before := logReadBytes.Load()
		done := make(chan struct{})
		go func() {
			e.logDownload(w, httptest.NewRequest("GET", "/api/logs/download", nil).WithContext(ctx), q)
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatalf("%+v goes on without its client", q)
		}
		if read := logReadBytes.Load() - before; read > info.Size()/4 || w.writes == 0 || w.writes > 2 {
			t.Errorf("%+v: read %d of a session of %d bytes, wrote %d times after the client went away", q, read, info.Size(), w.writes)
		}
	}
}

// logDownloadTestZip reads the files of a ZIP that a download gave.
func logDownloadTestZip(t *testing.T, response *httptest.ResponseRecorder) map[string]string {
	t.Helper()
	archive, err := zip.NewReader(bytes.NewReader(response.Body.Bytes()), int64(response.Body.Len()))
	must(t, err)
	files := map[string]string{}
	for _, file := range archive.File {
		f, err := file.Open()
		must(t, err)
		b, err := io.ReadAll(f)
		must(t, err)
		files[file.Name] = string(b)
	}
	return files
}

// TestLogDownloadZip: damaged records, a run.json and times that are missing,
// a private key over several lines and a line that is too long, a run where
// nothing is missing, and a run that is not known.
func TestLogDownloadZip(t *testing.T) {
	night := &run{ID: "2026-12-18_1700", Started: logReadTestDay, Steps: []*step{{Name: "01a-keys.md", Status: "failed", Attempts: 1}}}
	clean := &run{ID: "2026-12-18_2300", Started: logReadTestDay, Steps: []*step{{Name: "01a-none.md", Status: "skipped"}}}
	e, s := logReadTestEngine(t, night, clean)
	logReadTestFile(t, s, logReadTestDay,
		logReadTestRecord(logReadTestDay, "run.started", where{Run: night.ID}, "began", nil),
		`{"time":"broken","run":"2026-12-18_1700"}`+"\n")
	place := where{Run: night.ID, Step: "01a-keys.md"}
	path := logReadTestSession(t, s, place, []string{
		`{"type":"assistant","message":{"content":[{"type":"text","text":"-----BEGIN RSA PRIVATE KEY-----"}]}}`,
		"bm90IGEgcmVhbCBrZXkgYnV0IGl0IGxvb2tzIGxpa2Ugb25l",
		"-----END RSA PRIVATE KEY----- shown",
		strings.Repeat("w", logReadMaxLine+1),
	}, nil, time.Time{})
	if _, err := os.Stat(timesPath(path)); err == nil {
		t.Fatal("a .times file")
	}
	files := logDownloadTestZip(t, logDownloadTestGet(t, e, logQuery{Run: night.ID}))
	session := files[night.ID+"/sessions/01a-keys.md.log"]
	if strings.Contains(session, "bm90IGEg") || !strings.Contains(session, "[hidden] shown") || !strings.Contains(session, "[NightAgent] a line longer than 32 MB was left out") {
		t.Errorf("the session %q", session)
	}
	readme := files[night.ID+"/README.txt"]
	for _, want := range []string{"records.jsonl: 1 damaged lines", "run.json: missing", "01a-keys.md: the times of its session are missing", "01a-keys.md: 1 lines longer than 32 MB"} {
		if !strings.Contains(readme, want) {
			t.Errorf("README.txt lacks %q:\n%s", want, readme)
		}
	}
	if strings.Contains(readme, "its answer is") {
		t.Errorf("a failed step without an answer is named:\n%s", readme)
	}
	files = logDownloadTestZip(t, logDownloadTestGet(t, e, logQuery{Run: clean.ID}))
	if !strings.Contains(files[clean.ID+"/README.txt"], "run.json: missing") || files[clean.ID+"/records.jsonl"] != "" {
		t.Errorf("the clean run %v", files)
	}
	must(t, os.MkdirAll(filepath.Join(s.folder("results"), clean.ID, ".state"), 0750))
	write(t, filepath.Join(s.folder("results"), clean.ID, ".state", "run.json"), "not JSON with sk-ant-api03-abcdefghijklmnopqrstuv")
	files = logDownloadTestZip(t, logDownloadTestGet(t, e, logQuery{Run: clean.ID}))
	if !strings.Contains(files[clean.ID+"/README.txt"], "Nothing is missing or cut.") || files[clean.ID+"/run.json"] != "not JSON with [hidden]\n" {
		t.Errorf("the clean run %q %q", files[clean.ID+"/README.txt"], files[clean.ID+"/run.json"])
	}
	if response := logDownloadTestGet(t, e, logQuery{Run: "2026-12-19_0000"}); response.Code != 400 {
		t.Errorf("an unknown run gave %d", response.Code)
	}
}
