package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"unicode/utf8"
)

// fixFailingCloser is a source that does not close.
type fixFailingCloser struct{ err error }

func (c fixFailingCloser) Close(context.Context) error { return c.err }

// TestSourcesCloseReturnsTheFailure: closeSources writes nothing itself and
// gives every failed close to its caller.
func TestSourcesCloseReturnsTheFailure(t *testing.T) {
	first, second := errors.New("sources.a: it hangs"), errors.New("sources.b: it hangs too")
	err := closeSources([]sourceCloser{fixFailingCloser{first}, fixFailingCloser{}, fixFailingCloser{second}})
	if !errors.Is(err, first) || !errors.Is(err, second) {
		t.Fatalf("closeSources lost a failure: %v", err)
	}
	if err := closeSources([]sourceCloser{fixFailingCloser{}}); err != nil {
		t.Fatalf("a source that closed is no failure: %v", err)
	}
}

// TestSourcesStopRecordNamesAFailedClose: the last record of a clean stop
// names a source that did not close, as one short line.
func TestSourcesStopRecordNamesAFailedClose(t *testing.T) {
	if got := stoppedMessage(nil); got != "NightAgent stopped" {
		t.Fatalf("a clean stop says %q", got)
	}
	long := errors.Join(errors.New("sources.a: it hangs"), errors.New(strings.Repeat("ä", 400)))
	got := stoppedMessage(long)
	if !strings.HasPrefix(got, "NightAgent stopped; a source did not close: sources.a: it hangs") {
		t.Fatalf("the stop does not name the source: %q", got)
	}
	if strings.ContainsAny(got, "\r\n") || !utf8.ValidString(got) {
		t.Fatalf("the stop is not one line of valid UTF-8: %q", got)
	}
	if limit := len("NightAgent stopped; a source did not close: ") + sftpDetailLimit; len(got) > limit {
		t.Fatalf("the stop has %d bytes, over %d", len(got), limit)
	}
}
