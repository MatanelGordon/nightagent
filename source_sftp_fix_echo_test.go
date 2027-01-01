package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/pkg/sftp"
)

// sftpEchoLister makes the test server answer every question about /echo with
// a failure whose text repeats the password the account signed in with.
type sftpEchoLister struct {
	inner sftp.FileLister
	text  string
}

func (l sftpEchoLister) Filelist(request *sftp.Request) (sftp.ListerAt, error) {
	if strings.HasPrefix(request.Filepath, "/echo") {
		return nil, errors.New(l.text)
	}
	return l.inner.Filelist(request)
}

func (l sftpEchoLister) Lstat(request *sftp.Request) (sftp.ListerAt, error) {
	if strings.HasPrefix(request.Filepath, "/echo") {
		return nil, errors.New(l.text)
	}
	return l.inner.(sftp.LstatFileLister).Lstat(request)
}

// TestSFTPFixAServerCannotSendThePasswordBack: a server that got the password
// at the sign-in puts it into the text of its failures. The listing, the read,
// the health check of the pool, the single connection of a test of unsaved
// settings, the state of the pool and the log records all give the text of
// the server without the password.
func TestSFTPFixAServerCannotSendThePasswordBack(t *testing.T) {
	got := captureEvents(t)
	public, _ := sftpTestKey(t)
	server := startSFTPTestServer(t, public)
	password := sftpTestPassword(t)
	server.SetPassword(password)
	said := "the account with " + password + " may not, says the server, " + password
	server.handlers.FileList = sftpEchoLister{inner: server.handlers.FileList, text: said}
	clean := func(what, text string) {
		t.Helper()
		if strings.Contains(text, password) {
			t.Fatalf("%s repeats the password: %s", what, strings.ReplaceAll(text, password, "<the password>"))
		}
		if !strings.Contains(text, "says the server") || !strings.Contains(text, hidden) {
			t.Fatalf("%s is not the failure of the server with the password hidden: %s", what, text)
		}
	}
	ctx := context.Background()

	src := sftpTestPasswordSource(t, server, password, "/echo", 5*time.Second)
	_, err := src.List(ctx)
	if err == nil {
		t.Fatal("the listing worked")
	}
	clean("the error of List", err.Error())
	clean("the error of List, printed", fmt.Sprintf("%v %+v %s", err, err, err))
	_, _, err = src.Read(ctx, sourceEntry{Name: "a.md"})
	if err == nil {
		t.Fatal("the read worked")
	}
	clean("the error of Read", err.Error())
	if server.Passwords.Load() == 0 {
		t.Fatal("the source did not sign in with the password, so the test proves nothing")
	}
	pooled, err := json.Marshal(src.Check(ctx))
	must(t, err)
	clean("the health check of a source in use", string(pooled))
	state, err := json.Marshal(src.PoolState())
	must(t, err)
	if strings.Contains(string(state), password) {
		t.Fatalf("the state of the pool repeats the password: %s", strings.ReplaceAll(string(state), password, "<the password>"))
	}

	// A source that was not used yet checks over one connection of its own,
	// as the test of unsaved settings does.
	fresh := sftpTestPasswordSource(t, server, password, "/echo", 5*time.Second)
	single, err := json.Marshal(fresh.Check(ctx))
	must(t, err)
	clean("the health check over one connection", string(single))

	records, err := json.Marshal(got.all())
	must(t, err)
	if strings.Contains(string(records), password) {
		t.Fatal("a log record repeats the password")
	}
	sftpTestLeft(t, server, src, fresh)
}

// TestSFTPFixHideKeepsWhatTheErrorIs: the text loses the password, before any
// cut, and errors.Is still finds what the error is.
func TestSFTPFixHideKeepsWhatTheErrorIs(t *testing.T) {
	const password = "S1-unit-pass-0123456789"
	inner := fmt.Errorf("the server said %s twice, %s: %w", password, password, os.ErrNotExist)
	err := sftpHide(inner, password)
	if strings.Contains(err.Error(), password) || !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("sftpHide = %q, is os.ErrNotExist: %v", err.Error(), errors.Is(err, os.ErrNotExist))
	}
	if sftpHide(nil, password) != nil || sftpHide(inner, "") != inner || sftpHide(inner, "another") != inner {
		t.Fatal("sftpHide changed an error that has nothing to hide")
	}
	// The password sits where the cut to 300 bytes falls: no start of it stays.
	long := sftpHide(errors.New(strings.Repeat("x", sftpDetailLimit-4)+password), password)
	if detail := sftpDetail(long); strings.Contains(detail, "S1-unit") || len(detail) > sftpDetailLimit {
		t.Fatalf("the cut detail is %d bytes and keeps a start of the password: %q", len(detail), detail)
	}
	wrapped := &sftpConnectError{step: sftpStepSignIn, err: inner}
	var failure *sftpConnectError
	if hiddenErr := sftpHide(wrapped, password); !errors.As(hiddenErr, &failure) || failure.step != sftpStepSignIn {
		t.Fatal("the step of a failed connect is lost")
	}
}
