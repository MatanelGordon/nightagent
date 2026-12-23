package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A harness can print a private key on standard error while it writes on
// standard output. execute reads the two pipes in two goroutines, so a line of
// standard output can land between the lines of the key (review 2,
// security-1). The key state is kept per stream, and the step log keeps such a
// line out of the key while it is written.

const streamKeyBody = "b3BlbnNzaC1rZXktdjEAAAAABG5vbmUAAAAEbm9uZQAAAAAAAAABAAABFwAAAAdzc2gtcn"

var (
	streamKeyBegin = "-----BEGIN OPENSSH PRIVATE KEY-----"
	streamKeyEnd   = "-----END OPENSSH PRIVATE KEY-----"
)

// TestScrubStreams: a line of standard output neither continues nor ends a key
// that began on standard error, and the other way round.
func TestScrubStreams(t *testing.T) {
	for _, between := range []string{`{"type":"system","subtype":"init","session_id":"x"}`, "Done: 3 files, 2 tests!"} {
		// As the ZIP reads the step log: whole lines, with their mark.
		s := newScrubber(nil)
		lines := []string{stderrMark + streamKeyBegin, between, stderrMark + streamKeyBody, stderrMark + streamKeyBody, stderrMark + streamKeyEnd, stderrMark + "warning: done"}
		var got []string
		for _, line := range lines {
			got = append(got, s.line(line))
		}
		if text := strings.Join(got, "\n"); strings.Contains(text, streamKeyBody[:20]) || got[1] != between || got[5] != stderrMark+"warning: done" {
			t.Errorf("with %q between, marked lines:\n%s", between, text)
		}
		// A key on standard output is not ended by a line of standard error. (A
		// marked line that looks like a line of a key is hidden inside it: a raw
		// line is judged after a digest that saw no marks.)
		out := newScrubber(nil)
		got = got[:0]
		for _, line := range []string{streamKeyBegin, stderrMark + "the disk is slow!", streamKeyBody, streamKeyEnd, between} {
			got = append(got, out.line(line))
		}
		if text := strings.Join(got, "\n"); strings.Contains(text, streamKeyBody[:20]) || got[1] != stderrMark+"the disk is slow!" || got[4] != between {
			t.Errorf("a key on standard output with %q after it:\n%s", between, text)
		}
	}
	// As the digest reads it: the mark of standard error is cut off before the
	// text is hidden, so only a line of JSON can be told apart.
	digest := newScrubber(nil)
	var got []string
	for _, line := range []string{streamKeyBegin, `{"type":"system","subtype":"init","session_id":"x"}`, streamKeyBody, streamKeyEnd, "after"} {
		got = append(got, digest.line(line))
	}
	if text := strings.Join(got, "\n"); strings.Contains(text, streamKeyBody[:20]) || got[4] != "after" {
		t.Errorf("a line of JSON inside a key without marks:\n%s", text)
	}
	// As a raw line is read: the digest of the lines before it, then the line
	// with its mark.
	raw := newScrubber(nil)
	raw.line(streamKeyBegin)
	raw.line(`{"type":"system","subtype":"init","session_id":"x"}`)
	if got := raw.line(stderrMark + streamKeyBody); got != hidden {
		t.Errorf("a marked line after an unmarked start: %q", got)
	}
}

// TestScrubStreamsReaders: rows, raw lines and the ZIP of a step log whose key
// on standard error has a line of JSON inside, and the ZIP of one with a plain
// line inside. The digest cuts the mark of standard error off before it hides
// a line, so it can tell only a line of JSON apart; execute never writes the
// plain order (TestScrubStreamsWritten).
func TestScrubStreamsReaders(t *testing.T) {
	keys, plain := where{Run: "2026-12-18_1700", Step: "01a-keys.md"}, where{Run: "2026-12-18_1700", Step: "01b-plain.md"}
	plain2 := where{Run: "2026-12-18_1700", Step: "01c-plain.md"}
	night := &run{ID: keys.Run, Started: logReadTestDay, Steps: []*step{{Name: keys.Step, Status: "failed", Attempts: 1}, {Name: plain.Step, Status: "failed", Attempts: 1}, {Name: plain2.Step, Status: "failed", Attempts: 1}}}
	e, s := logReadTestEngine(t, night)
	for _, c := range []struct {
		at      where
		between string
	}{{keys, `{"type":"system","subtype":"init","session_id":"x"}`}, {plain, "Done: 3 files, 2 tests!"}, {plain2, "Build finished (3 files, 2 tests)!"}} {
		lines := []string{
			"[NightAgent] attempt at 2026-12-18T17:00:00+02:00 (resuming: false)",
			stderrMark + streamKeyBegin,
			c.between,
			stderrMark + streamKeyBody,
			stderrMark + streamKeyBody,
			stderrMark + streamKeyEnd,
		}
		var ms []int64
		for i := range lines {
			ms = append(ms, logReadTestDay.Add(time.Duration(i+1)*time.Second).UnixMilli())
		}
		logReadTestSession(t, s, c.at, lines, ms, time.Time{})
	}
	_, rows, _ := logReadTestRange(t, e, logQuery{From: logReadTestDay, Steps: []where{keys, plain, plain2}})
	if len(rows) < 5 {
		t.Fatalf("rows: %+v", rows)
	}
	for _, row := range rows {
		b, _ := json.Marshal(row)
		if strings.Contains(string(b), streamKeyBody[:20]) {
			t.Errorf("a row shows the key: %s", b)
		}
		for _, view := range []string{"text", "line"} {
			text, err := e.logRaw(row.Ref, view, 0, logsRawMax)
			if err != nil {
				t.Errorf("%s %s: %v", row.Ref, view, err)
			} else if strings.Contains(text.Text, streamKeyBody[:20]) {
				t.Errorf("raw view=%s of %s shows the key: %s", view, row.Ref, text.Text)
			}
		}
	}
	response := httptest.NewRecorder()
	e.logDownload(response, httptest.NewRequest("GET", "/api/logs/download?run="+keys.Run, nil), logQuery{Run: keys.Run})
	members := logDownloadTestZip(t, response)
	if len(members) < 2 {
		t.Fatalf("ZIP members: %v", members)
	}
	for name, text := range members {
		if strings.Contains(text, streamKeyBody[:20]) {
			t.Errorf("ZIP member %s shows the key:\n%s", name, text)
		}
	}
}

// TestScrubStreamsWritten: execute writes no line of standard output between
// the lines of a key on standard error, also when it arrives in between, so
// every reader of the step log, the digest too, sees the key whole.
func TestScrubStreamsWritten(t *testing.T) {
	for _, between := range []string{`{"type":"system","subtype":"init","session_id":"x"}`, "Done: 3 files, 2 tests!"} {
		script := fmt.Sprintf("printf '%%s\\n' '%s' >&2; sleep 0.3; printf '%%s\\n' '%s'; sleep 0.3; printf '%%s\\n%%s\\n' '%s' '%s' >&2; sleep 0.1; echo last",
			streamKeyBegin, between, streamKeyBody, streamKeyEnd)
		var written []string
		o := execute(context.Background(), []string{"sh", "-c", script}, t.TempDir(), os.Environ(), func(line string) { written = append(written, line) }, func(string) {})
		if !o.started {
			t.Fatalf("not started: %v", o.err)
		}
		begin, end, at := -1, -1, -1
		for i, line := range written {
			switch line {
			case stderrMark + streamKeyBegin:
				begin = i
			case stderrMark + streamKeyEnd:
				end = i
			case between:
				at = i
			}
		}
		if begin < 0 || end < begin || at < 0 || at > begin && at < end {
			t.Errorf("with %q, the step log got:\n%s", between, strings.Join(written, "\n"))
			continue
		}
		d := logDigestOpen(0, newScrubber(nil))
		for _, line := range written {
			for _, part := range d.line([]byte(line), nil) {
				if strings.Contains(part.message, streamKeyBody[:20]) {
					t.Errorf("with %q, a row shows the key: %q", between, part.message)
				}
			}
		}
	}
}

// TestScrubStreamsWrittenLate proves through execute that its stdoutHold timer
// lets held output through before the child ends.
func TestScrubStreamsWrittenLate(t *testing.T) {
	previous := keyHoldWait
	keyHoldWait = 100 * time.Millisecond
	t.Cleanup(func() { keyHoldWait = previous })
	dir := t.TempDir()
	continuePipe, exitPipe := filepath.Join(dir, "continue"), filepath.Join(dir, "exit")
	must(t, syscall.Mkfifo(continuePipe, 0600))
	must(t, syscall.Mkfifo(exitPipe, 0600))
	script := fmt.Sprintf("printf '%%s\\n' '%s' >&2; read value < %q; echo held; read value < %q; echo late", streamKeyBegin, continuePipe, exitPipe)
	begun, held := make(chan struct{}, 1), make(chan struct{}, 1)
	var written []string
	done := make(chan outcome, 1)
	go func() {
		done <- execute(context.Background(), []string{"sh", "-c", script}, dir, os.Environ(), func(line string) {
			written = append(written, line)
			switch line {
			case stderrMark + streamKeyBegin:
				begun <- struct{}{}
			case "held":
				held <- struct{}{}
			}
		}, func(string) {})
	}()
	wait := func(name string, event <-chan struct{}) {
		t.Helper()
		select {
		case <-event:
		case <-time.After(5 * time.Second):
			t.Fatalf("timed out waiting for %s", name)
		}
	}
	wait("the private key", begun)
	must(t, os.WriteFile(continuePipe, []byte("go\n"), 0600))
	wait("held output", held)
	select {
	case result := <-done:
		t.Fatalf("held output appeared only after the child ended: %+v", result)
	default:
	}
	must(t, os.WriteFile(exitPipe, []byte("go\n"), 0600))
	result := <-done
	if result.err != nil || !result.started {
		t.Fatalf("execute: %+v", result)
	}
	if !reflect.DeepEqual(written, []string{stderrMark + streamKeyBegin, "held", "late"}) {
		t.Errorf("written: %q", written)
	}
}
