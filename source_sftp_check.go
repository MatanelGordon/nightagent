package main

import (
	"context"
	"errors"
	"strings"
	"time"
)

// sftpDetailLimit is how much of an error a health check shows: a server can
// put a text of any length into it.
const sftpDetailLimit = 300

// sftpDetail is the text of an error in a health check: one line of valid
// UTF-8, sftpDetailLimit bytes at most with the "…" of a cut.
func sftpDetail(err error) string {
	text := oneLine(err.Error())
	if len(text) > sftpDetailLimit {
		text = strings.ToValidUTF8(text[:sftpDetailLimit-len("…")], "") + "…"
	}
	return text
}

// sftpCheck opens one connection and reports the health checks "connect",
// "host key", "sign in" and "folder", up to the first that fails. A server
// that lets the account in and does not start SFTP fails "sign in". Every step
// has a time limit, and the connection is closed before it returns.
func sftpCheck(ctx context.Context, target sftpTarget, folder string) sourceHealth {
	started := time.Now()
	conn, err := sftpConnect(ctx, target)
	took := time.Since(started).Milliseconds()
	if err != nil {
		return sourceHealth{Checks: sftpFailedChecks(err, took)}
	}
	checks := []sourceCheck{{Name: "connect", OK: true, LatencyMS: took}, {Name: "host key", OK: true}, {Name: "sign in", OK: true}}
	started = time.Now()
	info, err := conn.Stat(folder)
	err = conn.problem(err)
	check := sourceCheck{Name: "folder", OK: err == nil && info.IsDir()}
	switch {
	case err != nil:
		check.Detail = "the folder cannot be opened: " + sftpDetail(err)
	case !info.IsDir():
		check.Detail = "this is not a folder"
	}
	check.LatencyMS = time.Since(started).Milliseconds()
	health := sourceHealth{OK: check.OK, Checks: append(checks, check)}
	if err := conn.Close(); err != nil {
		health.Warnings = append(health.Warnings, "the connection did not close: "+sftpDetail(err))
	}
	return health
}

// sftpFolderError is a failed "folder" check on a connection that works.
type sftpFolderError struct {
	detail string
	err    error
}

func (e *sftpFolderError) Error() string { return e.detail }
func (e *sftpFolderError) Unwrap() error { return e.err }

// sftpFolderCheck asks an open connection for the folder.
func sftpFolderCheck(conn *sftpConn, folder string) error {
	conn.allow(sftpAnswerBytes)
	info, err := conn.Stat(folder)
	switch err = conn.problem(err); {
	case err != nil:
		return &sftpFolderError{detail: "the folder cannot be opened: " + sftpDetail(err), err: err}
	case !info.IsDir():
		return &sftpFolderError{detail: "this is not a folder"}
	}
	return nil
}

// sftpPooledHealth makes the health checks of what the health connection of a
// pool found: nil, a failed folder, or why no connection opened.
func sftpPooledHealth(err error, took int64) sourceHealth {
	working := []sourceCheck{{Name: "connect", OK: true, LatencyMS: took}, {Name: "host key", OK: true}, {Name: "sign in", OK: true}}
	var folder *sftpFolderError
	switch {
	case err == nil:
		return sourceHealth{OK: true, Checks: append(working, sourceCheck{Name: "folder", OK: true})}
	case errors.As(err, &folder):
		return sourceHealth{Checks: append(working, sourceCheck{Name: "folder", Detail: sftpDetail(folder)})}
	}
	return sourceHealth{Checks: sftpFailedChecks(err, took)}
}

// sftpFailedChecks says which check an error of sftpConnect belongs to: the
// one of the step that was reached. A server that proves its key and then
// stalls fails "sign in", and a port that is not SSH fails "connect". It
// goes by the step that sftpConnect names and never by the text of the error:
// "host key" passes only when NightAgent itself compared the key and it was
// the saved one.
func sftpFailedChecks(err error, took int64) []sourceCheck {
	failed := func(name string) sourceCheck {
		return sourceCheck{Name: name, Detail: sftpDetail(err), LatencyMS: took}
	}
	passed := func(name string) sourceCheck { return sourceCheck{Name: name, OK: true} }
	connected := sourceCheck{Name: "connect", OK: true, LatencyMS: took}
	var failure *sftpConnectError
	if !errors.As(err, &failure) {
		return []sourceCheck{failed("connect")}
	}
	switch failure.step {
	case sftpStepConnect:
		return []sourceCheck{failed("connect")}
	case sftpStepHostKey:
		return []sourceCheck{connected, failed("host key")}
	case sftpStepSignIn:
		return []sourceCheck{connected, passed("host key"), failed("sign in")}
	case sftpStepStart:
		// The account may sign in and may not use SFTP. That is a matter of
		// the account, not of the folder, so it is not a failed folder check.
		return []sourceCheck{connected, passed("host key"), failed("sign in")}
	}
	// The key could not be loaded, so nothing was sent to the server.
	return []sourceCheck{failed("sign in")}
}
