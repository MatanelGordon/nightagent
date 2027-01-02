package main

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	syncatomic "sync/atomic"
	"testing"
	"time"

	"github.com/pkg/sftp"
)

// sftpEchoLister makes the test server answer every question about /echo with
// a failure whose text repeats the password the account signed in with.
type sftpEchoLister struct {
	inner sftp.FileLister
	text  syncatomic.Value
}

func (l *sftpEchoLister) say(text string) { l.text.Store(text) }

func (l *sftpEchoLister) failure() error {
	text, _ := l.text.Load().(string)
	return errors.New(text)
}

// sftpEchoes are the forms of a password that a text of the server is searched for.
func sftpEchoes(password string) map[string]string {
	quoted := strconv.Quote(password)
	return map[string]string{
		"as it is":               password,
		"upper case":             strings.ToUpper(password),
		"lower case":             strings.ToLower(password),
		"quoted":                 quoted[1 : len(quoted)-1],
		"percent for a query":    url.QueryEscape(password),
		"percent for a path":     url.PathEscape(password),
		"percent in lower case":  strings.ToLower(url.QueryEscape(password)),
		"hex":                    hex.EncodeToString([]byte(password)),
		"hex in upper case":      strings.ToUpper(hex.EncodeToString([]byte(password))),
		"base64":                 base64.StdEncoding.EncodeToString([]byte(password)),
		"base64 without padding": base64.RawStdEncoding.EncodeToString([]byte(password)),
		"base64 for a URL":       base64.RawURLEncoding.EncodeToString([]byte(password)),
	}
}

func (l *sftpEchoLister) Filelist(request *sftp.Request) (sftp.ListerAt, error) {
	if strings.HasPrefix(request.Filepath, "/echo") {
		return nil, l.failure()
	}
	return l.inner.Filelist(request)
}

func (l *sftpEchoLister) Lstat(request *sftp.Request) (sftp.ListerAt, error) {
	if strings.HasPrefix(request.Filepath, "/echo") {
		return nil, l.failure()
	}
	return l.inner.(sftp.LstatFileLister).Lstat(request)
}

// sftpEchoNone fails when a text holds the password in any form of echoes, or
// what the server said around it, and when it does not say what was left out.
func sftpEchoNone(t *testing.T, what, text, password string, echoes map[string]string) {
	t.Helper()
	for form, echo := range echoes {
		if strings.Contains(text, echo) {
			t.Errorf("%s repeats the password (%s)", what, form)
		}
	}
	if strings.Contains(text, password) || strings.Contains(text, "says the server") || !strings.Contains(text, sftpHiddenText) {
		t.Errorf("%s is not the fixed sentence", what)
	}
}

// TestSFTPFixAServerCannotSendThePasswordBack: a server that got the password
// at the sign-in puts it into the text of its failures, as it is or in a usual
// encoding. The listing, the read, the health check of the pool, the single
// connection of a test of unsaved settings, the state of the pool and the log
// records all say that the text is left out, and repeat nothing of it.
func TestSFTPFixAServerCannotSendThePasswordBack(t *testing.T) {
	got := captureEvents(t)
	public, _ := sftpTestKey(t)
	server := startSFTPTestServer(t, public)
	password := sftpTestPassword(t) + ` "q\u/ö+?~`
	server.SetPassword(password)
	echoes := sftpEchoes(password)
	lister := &sftpEchoLister{inner: server.handlers.FileList}
	server.handlers.FileList = lister
	ctx := context.Background()
	src := sftpTestPasswordSource(t, server, password, "/echo", 5*time.Second)
	for form, echo := range echoes {
		lister.say("the account with " + echo + " may not, says the server, " + echo)
		_, err := src.List(ctx)
		if err == nil {
			t.Fatal("the listing worked")
		}
		sftpEchoNone(t, form+": the error of List", fmt.Sprintf("%v %+v %s", err, err, err), password, echoes)
		if !strings.HasPrefix(err.Error(), "the folder cannot be listed: ") {
			t.Errorf("%s: List does not say what failed: %v", form, err)
		}
		if _, _, err = src.Read(ctx, sourceEntry{Name: "a.md"}); err == nil {
			t.Fatal("the read worked")
		}
		sftpEchoNone(t, form+": the error of Read", err.Error(), password, echoes)
		if !strings.HasPrefix(err.Error(), "a.md cannot be read: ") {
			t.Errorf("%s: Read does not say what failed: %v", form, err)
		}
		pooled := src.Check(ctx)
		sftpEchoNone(t, form+": the health check of a source in use", pooled.Checks[len(pooled.Checks)-1].Detail, password, echoes)
		// A source that was not used yet checks over one connection of its own,
		// as the test of unsaved settings does.
		single := sftpTestPasswordSource(t, server, password, "/echo", 5*time.Second).Check(ctx)
		sftpEchoNone(t, form+": the health check over one connection", single.Checks[len(single.Checks)-1].Detail, password, echoes)
	}
	if server.Passwords.Load() == 0 {
		t.Fatal("the source did not sign in with the password, so the test proves nothing")
	}

	// A server that opens no session says why, and the pool keeps that text.
	server.RefuseSessionFrom.Store(1)
	for form, echo := range echoes {
		server.SetRefusal("no session for " + echo + ", says the server")
		fresh := sftpTestPasswordSource(t, server, password, "/echo", 5*time.Second)
		if _, err := fresh.List(ctx); err == nil {
			t.Fatal("the listing worked without a session")
		} else {
			sftpEchoNone(t, form+": the error without a session", err.Error(), password, echoes)
		}
		state := fresh.PoolState().Read.LastError
		sftpEchoNone(t, form+": the state of the pool", state, password, echoes)
		if !strings.HasPrefix(state, "sources.drop: the server did not start SFTP: ") {
			t.Errorf("%s: the state of the pool does not say what failed: %q", form, state)
		}
	}

	records, err := json.Marshal(got.all())
	must(t, err)
	for form, echo := range echoes {
		if strings.Contains(string(records), echo) {
			t.Fatalf("a log record repeats the password (%s)", form)
		}
	}
	sftpTestLeft(t, server, src)
}

// TestSFTPFixHideKeepsWhatTheErrorIs: the text loses the password, before any
// cut, and errors.Is still finds what the error is.
func TestSFTPFixHideKeepsWhatTheErrorIs(t *testing.T) {
	const password = "S1-unit-pass-0123456789"
	inner := fmt.Errorf("the server said %s twice, %s: %w", password, password, os.ErrNotExist)
	err := sftpHide(inner, password)
	if err.Error() != sftpHiddenText || !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("sftpHide = %q, is os.ErrNotExist: %v", err.Error(), errors.Is(err, os.ErrNotExist))
	}
	if sftpHide(nil, password) != nil || sftpHide(inner, "") != inner || sftpHide(inner, "another") != inner {
		t.Fatal("sftpHide changed an error that has nothing to hide")
	}
	// The password sits where the cut to 300 bytes falls: no start of it stays.
	long := sftpHide(errors.New(strings.Repeat("x", sftpDetailLimit-4)+password), password)
	for what, text := range map[string]string{"detail": sftpDetail(long), "short error": sftpShort(long).Error(), "state of the pool": sftpPoolScrub(long)} {
		if strings.Contains(text, "S1-") || len(text) > sftpDetailLimit {
			t.Fatalf("the %s is %d bytes and keeps a start of the password: %q", what, len(text), text)
		}
	}
	wrapped := &sftpConnectError{step: sftpStepSignIn, err: inner}
	var failure *sftpConnectError
	if hiddenErr := sftpHide(wrapped, password); !errors.As(hiddenErr, &failure) || failure.step != sftpStepSignIn {
		t.Fatal("the step of a failed connect is lost")
	}
}
