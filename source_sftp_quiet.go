package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"slices"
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

// errSFTPBeingWritten is a claim that took nothing, because what there is to take
// was written to just now. The source itself is well (sourceUseCounts).
var errSFTPBeingWritten = errors.New("it was written to just now")

// sftpQuietSplit parts the prompts of a claim. A chain goes as a whole, so one
// young prompt makes its chain wait: with a step taken already, the start would
// have to give it back when the other one is still being written.
//
// now is the time of the claim folder, which was made or changed just before. It
// is of the same clock as the times of the prompts, and never later than the
// real time there, so no prompt looks older than it is, apart from the whole
// seconds of SFTP (sftpIsQuiet). A time in the future, or none at all, says nothing about the
// age, so such a prompt is watched too.
//
// The original of a copy in the chain is claimed without the wait: its text runs
// in any case, so the start must take it away. lookAgain sees to one that is young.
//
// young are the names of the prompts that make the others wait.
func sftpQuietSplit(entries []sourceEntry, now time.Time, chainOf func(sourceEntry) string) (quiet, watch []sourceEntry, young []string) {
	waits := map[string]bool{}
	for _, entry := range entries {
		if !entry.Copied && !sftpIsQuiet(entry, now) {
			waits[chainOf(entry)] = true
			young = append(young, entry.Name)
		}
	}
	for _, entry := range entries {
		if waits[chainOf(entry)] {
			watch = append(watch, entry)
		} else {
			quiet = append(quiet, entry)
		}
	}
	return quiet, watch, young
}

// sftpIsQuiet asks for one second more than sftpQuiet: SFTP cuts the times to
// whole seconds, so a prompt can be almost that much younger than it looks.
func sftpIsQuiet(entry sourceEntry, now time.Time) bool {
	return entry.Changed.Unix() > 0 && !entry.Changed.After(now.Add(-sftpQuiet-time.Second))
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
//
// gone are the prompts of a chain that another NightAgent has, and left those of
// a chain with a prompt that is still being written. written names these.
func (s *sftpSource) stillQuiet(conn *sftpConn, state *sftpLease, entries []sourceEntry, chainOf func(sourceEntry) string) (quiet, gone, left []sourceEntry, written []string, err error) {
	isGone, isWritten := map[string]bool{}, map[string]bool{}
	for _, entry := range entries {
		chain := chainOf(entry)
		if isGone[chain] || isWritten[chain] {
			continue
		}
		full, err := sftpRemotePath(s.folder, entry.Name)
		if err != nil {
			return nil, nil, nil, nil, err
		}
		conn.allow(sftpAnswerBytes)
		info, err := conn.Lstat(full)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			// Another NightAgent was faster, unless this start sent its rename before
			// and did not get the answer. takePrompt finds that out.
			isGone[chain] = !state.sent[entry.Name]
		case err != nil:
			return nil, nil, nil, nil, fmt.Errorf("%s cannot be looked at: %w", sftpClaimLabel(conn, entry.Name), conn.problem(err))
		case sftpVersion(info) != entry.Version:
			isWritten[chain] = true
			written = append(written, entry.Name)
		}
	}
	for _, entry := range entries {
		switch chain := chainOf(entry); {
		case isGone[chain]:
			gone = append(gone, entry)
		case isWritten[chain]:
			left = append(left, entry)
		default:
			quiet = append(quiet, entry)
		}
	}
	return quiet, gone, left, written, nil
}

// lookAgain reads the claimed originals from just now once more, after the quiet
// time. One that is as it was at the first read is quiet, so Finish deletes it
// like every other prompt that ran. One with another text did not run from its
// copy: it goes back to the folder, and back has it. Everything else stays taken
// and young: the copies run whatever comes here, so a failure only leaves the
// originals claimed, and the next Begin compares them.
func (s *sftpSource) lookAgain(conn *sftpConn, token string, state *sftpLease, folder string, entries []sourceEntry) (back []sourceEntry) {
	for _, entry := range entries {
		_, current, err := sftpRead(conn, folder, entry.Name, sftpMaxPromptBytes)
		switch {
		case conn.Dead() || conn.ctx.Err() != nil:
			return back
		case err != nil || state.digests[entry.Name] == "":
			continue
		case current.Digest == state.digests[entry.Name]:
			if current.Version == state.young[entry.Name] {
				delete(state.young, entry.Name)
			}
			continue
		}
		if _, err = s.giveBack(conn, token, folder, entry.Name); err != nil {
			continue
		}
		delete(state.young, entry.Name)
		state.sent[entry.Name] = false
		back = append(back, entry)
	}
	return back
}

// sftpTookNothing says whether a claim that lost these entries leaves the start
// nothing. The first steps of a chain that lost a later one do not run either.
func sftpTookNothing(entries, lost []sourceEntry, chainOf func(sourceEntry) string) bool {
	lostChains := map[string]bool{}
	for _, entry := range lost {
		lostChains[chainOf(entry)] = true
	}
	return !slices.ContainsFunc(entries, func(entry sourceEntry) bool { return !lostChains[chainOf(entry)] })
}

// leavePrompts ends a claim that leaves prompts in the folder, because those in
// written are too young or have another text than was read. lost are all that it did not take, with left among them.
// When it took others, the report of Finish names what is left. When it took
// nothing, that is an error: a start that only finds nothing counts as the one of
// the working hours, and the prompts would wait for the next opening. After an
// error the chain tries again soon.
func (s *sftpSource) leavePrompts(state *sftpLease, entries, lost, left []sourceEntry, written []string, chainOf func(sourceEntry) string) ([]sourceEntry, error) {
	if len(left) == 0 {
		return lost, nil
	}
	names := sftpNamed(written[0], s.target.Password)
	if more := len(written) - 1; more > 0 {
		names = fmt.Sprintf("%s (and %d more)", names, more)
	}
	err := fmt.Errorf("%s: %w and may still be uploaded, so it stays in its source with its chain, and the next start takes it", names, errSFTPBeingWritten)
	if sftpTookNothing(entries, lost, chainOf) {
		return lost, err
	}
	state.leave(left, err)
	return lost, nil
}

// leave notes prompts that are not taken for the report of Finish.
func (l *sftpLease) leave(entries []sourceEntry, err error) {
	for _, entry := range entries {
		l.left = append(l.left, sourceLeft{Name: entry.Name, Why: "being_written", Err: sftpShort(err)})
	}
}
