package main

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"
	"sync"
	"time"
)

// errSFTPUnsettled is a claim of an earlier start that Begin did not get to, by its
// time or by its limits (settleInstance).
var errSFTPUnsettled = errors.New("the start had too little time or found too many claims to end this claim of an earlier start, so it stays claimed and the next start goes on with it")

// errSFTPNoClock is a claimed file whose text ran, and whose age is not known.
var errSFTPNoClock = errors.New("the time of the server is not known, so the file stays claimed and the next start looks at it again")

// errSFTPNotRested is the original that an earlier run left. Under the token of this
// start no run has its text, so a claim that stays would only go back at the next
// Begin, and run then. It goes back at once, and the mark of its run stays.
var errSFTPNotRested = errors.New("an upload may still have it open, so it went back to its source, and a later start removes it")

// errSFTPTextUnknown is the original of a copy that was claimed unread.
var errSFTPTextUnknown = errors.New("its text was not known when it was claimed, so it stays claimed and the next start compares it with the one that ran")

// beginClock gives the time of the server, which is that of the claim folder of
// the new start, made just now as Claim does it. It is asked for once, and only
// when a file needs it. From then on it goes on by our own clock, because a file
// that is looked at later can be written to meanwhile. An empty folder from before
// would show an older time, so that one goes first, and this one goes after the
// look: Claim makes it anew, with the time of then.
func (s *sftpSource) beginClock(conn *sftpConn, names []string) func() (time.Time, error) {
	var asked time.Time
	ask := sync.OnceValues(func() (time.Time, error) {
		full, err := sftpBelow(s.folder, names...)
		if err != nil {
			return time.Time{}, err
		}
		sftpDropFolder(conn, full)
		if _, err = sftpMakeFolders(conn, s.folder, names...); err == nil {
			conn.allow(sftpAnswerBytes)
			info, lookErr := conn.Lstat(full)
			asked = time.Now()
			sftpDropFolder(conn, full)
			if lookErr == nil {
				return info.ModTime(), nil
			}
			err = conn.problem(lookErr)
		}
		if conn.Dead() || conn.ctx.Err() != nil {
			return time.Time{}, err
		}
		return time.Time{}, fmt.Errorf("%w: %w", errSFTPNoClock, err)
	})
	return func() (time.Time, error) {
		made, err := ask()
		if err != nil {
			return time.Time{}, err
		}
		return made.Add(time.Since(asked)), nil
	}
}

// sftpRunAge is how long ago a run started, by our own clock. Without a time it is
// not known, and then it counts as new.
func sftpRunAge(started time.Time) time.Duration {
	if started.IsZero() {
		return 0
	}
	return time.Since(started)
}

// sftpKeptAtBegin says what of the files that stay claimed is for the report. An
// error ends Begin.
func sftpKeptAtBegin(conn *sftpConn, left []sourceLeft) (kept []sourceLeft, err error) {
	for _, item := range left {
		switch {
		case errors.Is(item.Err, errSFTPClaimChanged), errors.Is(item.Err, errSFTPReadChanged):
			// Somebody writes to it right now. It stays held, and the next start
			// compares it again.
			kept = append(kept, item)
		case errors.Is(item.Err, errSFTPNoClock):
			kept = append(kept, item) // Its text ran, so nothing waits in it.
		case item.Why != "not_removed" || conn.Dead() || conn.ctx.Err() != nil:
			// One that did not run, or has a new text, must not wait unseen.
			return kept, item.Err
		}
		// A prompt that ran and cannot be deleted stays claimed: it is held and
		// does not run again.
	}
	return kept, nil
}

// settleInTime is settleInstance with half of the time that Begin has. A file that
// is too large for the link would otherwise use all of it, at this start and at
// every later one, and no prompt of the source would run any more. When that half
// ends, unsettled is true and the start goes on: what is not settled stays
// claimed, so it is held and cannot run. Its end closes the connection, as the
// end of every call does. A connection that fails, and the end of the whole
// time, are errors as before.
func (s *sftpSource) settleInTime(conn *sftpConn, start sourceStart, instance string) (aside []sourceLeft, unsettled bool, err error) {
	whole := conn.ctx
	end, limited := whole.Deadline()
	if !limited {
		return s.settleInstance(conn, start, instance)
	}
	half, cancel := context.WithTimeout(whole, time.Until(end)/2)
	defer cancel()
	done := conn.use(half)
	aside, unsettled, err = s.settleInstance(conn, start, instance)
	done()
	conn.ctx = whole
	if err != nil && half.Err() != nil && whole.Err() == nil {
		return aside, true, nil
	}
	return aside, unsettled, err
}

// unsettled names the earlier claims of this source that Begin did not get to, as
// the list of the start found them.
func (s *sftpSource) unsettled(state *sftpLease) []sourceLeft {
	if !state.unsettled {
		return nil
	}
	instance, own := state.folder[len(state.folder)-2], state.folder[len(state.folder)-1]
	s.mu.Lock()
	held := maps.Clone(s.held)
	s.mu.Unlock()
	var left []sourceLeft
	for _, name := range slices.Sorted(maps.Keys(held)) {
		claim := path.Base(held[name])
		if path.Base(path.Dir(held[name])) == instance && claim != own && strings.HasSuffix(claim, "."+s.config.ID) {
			left = append(left, sourceLeft{Name: name, Why: "claim_kept", Err: errSFTPUnsettled})
		}
	}
	return left
}
