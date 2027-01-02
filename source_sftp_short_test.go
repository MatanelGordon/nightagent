package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

// sftpShortSource is a source whose every connect fails with this text of the server.
func sftpShortSource(t *testing.T, cause error) *sftpSource {
	t.Helper()
	failure := &sftpConnectError{step: sftpStepStart, err: fmt.Errorf("sources.drop: the server did not start SFTP: %w", cause)}
	pool := newSFTPPool(sftpPoolOptions{
		Dial:  func(context.Context, sftpConnClass) (sftpPoolConn, error) { return nil, failure },
		Scrub: sftpPoolScrub,
	})
	return sftpTestEnds(t, &sftpSource{
		config: sourceConfig{ID: "drop"}, target: sftpTarget{ID: "drop", Timeout: 5 * time.Second}, folder: "/prompts", pool: pool,
	})
}

// TestSFTPShortTextsOfAServerAreOneLine: a text of a server that is short
// enough to stay whole loses its control characters as a long one does.
func TestSFTPShortTextsOfAServerAreOneLine(t *testing.T) {
	for name, text := range map[string]string{"newline": "one\ntwo", "escape": "one\x1b[31mtwo", "NUL": "one\x00two"} {
		t.Run(name, func(t *testing.T) {
			cause := errors.New(text)
			want := "sources.drop: the server did not start SFTP: " + oneLine(text)
			listing := sftpShortSource(t, cause)
			_, err := listing.List(context.Background())
			if err == nil || err.Error() != want || !errors.Is(err, cause) {
				t.Errorf("List: %q, want %q", err, want)
			}
			if got := listing.PoolState().Read.LastError; got != want {
				t.Errorf("the state of the pool: %q, want %q", got, want)
			}
			_, _, err = sftpShortSource(t, cause).Read(context.Background(), sourceEntry{Name: "a.md"})
			if err == nil || err.Error() != want || !errors.Is(err, cause) {
				t.Errorf("Read: %q, want %q", err, want)
			}
		})
	}
	// A real answer of a server, which the library quotes before NightAgent sees it.
	public, _ := sftpTestKey(t)
	server := startSFTPTestServer(t, public)
	password := sftpTestPassword(t)
	server.SetPassword(password)
	lister := &sftpEchoLister{inner: server.handlers.FileList}
	lister.say("one\ntwo\x1b[31m\x00three")
	server.handlers.FileList = lister
	src := sftpTestPasswordSource(t, server, password, "/echo", 5*time.Second)
	_, listErr := src.List(context.Background())
	_, _, readErr := src.Read(context.Background(), sourceEntry{Name: "a.md"})
	for what, err := range map[string]error{"List": listErr, "Read": readErr} {
		if err == nil || sftpHasControl(err.Error()) || !strings.Contains(err.Error(), "three") {
			t.Errorf("%s at a server that sends control characters: %q", what, err)
		}
	}
}

// TestSFTPShortKeepsACleanError: an error that may leave as it is stays the
// same value, up to the last byte of the limit.
func TestSFTPShortKeepsACleanError(t *testing.T) {
	for _, text := range []string{"the folder is missing", strings.Repeat("a", sftpDetailLimit)} {
		if err := errors.New(text); sftpShort(err) != err {
			t.Errorf("a clean text of %d bytes became another error", len(text))
		}
	}
	broken := errors.New("one\xfftwo")
	if got := sftpShort(broken); got.Error() != "one\uFFFDtwo" || !errors.Is(got, broken) {
		t.Errorf("a text that is no UTF-8: %q", got)
	}
}
