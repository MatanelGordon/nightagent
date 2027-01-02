package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"time"
)

// SFTP cannot say that somebody still has a file open. But an upload writes, and
// every write gives the file a new time. So a start takes only a prompt that
// was quiet for a while: one that is young is watched first, and one that
// changes meanwhile stays in the folder for the next start. An upload that
// stalls for longer than sftpQuiet is not seen; then the text that ran is what
// decides about the rest (settleInstance).

// sftpQuiet is how long nobody may have written to a prompt that a start takes.
// Tests shorten it.
var sftpQuiet = 10 * time.Second

// sftpQuietSplit parts the prompts of a claim. A chain goes as a whole, so one
// young prompt makes its chain wait: with a step taken already, the start would
// have to give it back when the other one is still being written.
//
// now is the time of the claim folder, which was made or changed just before. It
// is of the same clock as the times of the prompts, and never later than the
// real time there, so no prompt looks older than it is, apart from the whole
// seconds of SFTP. A time in the future, or none at all, says nothing about the
// age, so such a prompt is watched too.
func sftpQuietSplit(entries []sourceEntry, now time.Time, chainOf func(string) string) (quiet, watch []sourceEntry) {
	waits := map[string]bool{}
	for _, entry := range entries {
		if !sftpIsQuiet(entry, now) {
			waits[chainOf(entry.Name)] = true
		}
	}
	for _, entry := range entries {
		if waits[chainOf(entry.Name)] {
			watch = append(watch, entry)
		} else {
			quiet = append(quiet, entry)
		}
	}
	return quiet, watch
}

func sftpIsQuiet(entry sourceEntry, now time.Time) bool {
	return entry.Changed.Unix() > 0 && !entry.Changed.After(now.Add(-sftpQuiet))
}

// sftpQuietWait waits until the watched prompts are old enough, or until the
// start is over. ok is false, at once, when the start has not the time for it:
// the prompts are claimed after the wait, which takes a while as well.
func sftpQuietWait(ctx context.Context) (ok bool, err error) {
	if end, limited := ctx.Deadline(); limited && time.Until(end) < sftpQuiet+sftpQuiet/2 {
		return false, nil
	}
	timer := time.NewTimer(sftpQuiet)
	defer timer.Stop()
	select {
	case <-timer.C:
		return true, nil
	case <-ctx.Done():
		return false, sftpShort(fmt.Errorf("the start ended while it waited for a prompt that may still be uploaded: %w", ctx.Err()))
	}
}

// stillQuiet parts the watched prompts after the wait: a chain is taken when
// each of its prompts is as it was read. This looks before the rename, because a
// file that is being written must not move. What comes between the look and the
// rename is found by the read in the claim folder.
func (s *sftpSource) stillQuiet(conn *sftpConn, state *sftpLease, entries []sourceEntry, chainOf func(string) string) (quiet, lost []sourceEntry, err error) {
	changed := map[string]bool{}
	for _, entry := range entries {
		chain := chainOf(entry.Name)
		if changed[chain] {
			continue
		}
		full, err := sftpRemotePath(s.folder, entry.Name)
		if err != nil {
			return nil, nil, err
		}
		conn.allow(sftpAnswerBytes)
		info, err := conn.Lstat(full)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			// Another NightAgent was faster, unless this start sent its rename before
			// and did not get the answer. takePrompt finds that out.
			changed[chain] = !state.sent[entry.Name]
		case err != nil:
			return nil, nil, fmt.Errorf("%s cannot be looked at: %w", sftpClaimLabel(conn, entry.Name), conn.problem(err))
		default:
			changed[chain] = sftpVersion(info) != entry.Version
		}
	}
	for _, entry := range entries {
		if changed[chainOf(entry.Name)] {
			lost = append(lost, entry)
		} else {
			quiet = append(quiet, entry)
		}
	}
	return quiet, lost, nil
}
