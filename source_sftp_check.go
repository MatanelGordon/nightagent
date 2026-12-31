package main

import (
	"context"
	"errors"
	"strings"
	"time"
)

// sftpCheck opens one connection and reports the health checks "connect",
// "host key", "sign in" and "folder", up to the first that fails. The
// connection is closed before it returns.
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
	check := sourceCheck{Name: "folder", OK: err == nil && info.IsDir()}
	switch {
	case err != nil:
		check.Detail = "the folder cannot be opened: " + err.Error()
	case !info.IsDir():
		check.Detail = "this is not a folder"
	}
	check.LatencyMS = time.Since(started).Milliseconds()
	health := sourceHealth{OK: check.OK, Checks: append(checks, check)}
	if err := conn.Close(); err != nil {
		health.Warnings = append(health.Warnings, "the connection did not close: "+err.Error())
	}
	return health
}

// sftpFailedChecks says which check an error of sftpConnect belongs to. A
// server that shows only a key of another type than the saved one fails in the
// choice of the algorithm, before any key is compared: that is "host key" too.
func sftpFailedChecks(err error, took int64) []sourceCheck {
	text := err.Error()
	failed := func(name string) sourceCheck {
		return sourceCheck{Name: name, Detail: text, LatencyMS: took}
	}
	connected := sourceCheck{Name: "connect", OK: true, LatencyMS: took}
	switch {
	case strings.Contains(text, "the server cannot be reached"), strings.Contains(text, "the server did not answer in time"):
		return []sourceCheck{failed("connect")}
	case errors.Is(err, errSFTPHostKey), strings.Contains(text, "no common algorithm for host key"):
		return []sourceCheck{connected, failed("host key")}
	case strings.Contains(text, "unable to authenticate"):
		return []sourceCheck{connected, {Name: "host key", OK: true}, failed("sign in")}
	case strings.Contains(text, "the server did not start SFTP"):
		return []sourceCheck{connected, {Name: "host key", OK: true}, {Name: "sign in", OK: true}, failed("folder")}
	case strings.Contains(text, "sign in failed"):
		return []sourceCheck{connected, failed("sign in")}
	}
	// The key could not be loaded, so nothing was sent to the server.
	return []sourceCheck{failed("sign in")}
}
