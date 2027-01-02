// U2 owns this file: how a start takes prompts from an SFTP source.

package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"time"
)

// A claim moves the prompt out of the folder, with one rename to
//
//	<path>/.nightagent/claims/<instance>/<token>.<source ID>/<name>
//
// Of several NightAgents that want one prompt, the name in the folder decides:
// it exists once, so only one rename can take it away. The new path is of this
// start alone (an instance and a random token), so no claim meets another. The
// path is the whole record of the claim: there is no second file that a crash
// could leave half written or out of step.
//
// Where a crash can come, and what the next Begin of this instance does:
//   - before the rename: the prompt is in the folder, and nothing happened;
//   - after the rename and before the run is saved: no run has the prompt, so it
//     goes back to the folder;
//   - after the run is saved: the prompt ran, so the claimed file is deleted, but
//     only when it has the text that the run has and has rested (settleInstance).
//     Until it has rested it only gets a mark (source_sftp_mark.go).
//
// Nobody else touches a claim, and no clock ends one.

// sftpLease is what a start has in the claims folder of a source that may write.
// One start uses it from one goroutine at a time.
type sftpLease struct {
	folder  []string          // the claim folder of the start, below the folder of the source
	claimed bool              // Claim has begun, so there may be something to settle
	sent    map[string]bool   // the prompts whose rename was sent: true while one may be claimed
	digests map[string]string // the text of each claimed prompt, as it was read in the claim folder; empty when that is not settled
	made    time.Time         // the time of the claim folder, which is the clock of the server
	// For the report of Finish:
	aside     []sourceLeft // what Begin set aside or had to leave
	left      []sourceLeft // what Claim left in the folder, because it was written to just now
	refused   []sourceLeft // what Claim moved and gave back, because the server did not let it be read, with its chain
	unsettled bool         // Begin did not get to every earlier claim, by its time or its limits
}

var errSFTPLease = errors.New("invalid SFTP source lease")

// sftpClaimFolder names the folders of one start below the folder of the source.
func sftpClaimFolder(instance, token, source string) []string {
	return []string{sftpOwnFolder, sftpClaimsFolder, instance, token + "." + source}
}

// Begin settles what earlier starts of this instance left in the claims folder.
// A source that is read only has no claims and is not written to.
//
// Every claim that is found here is of a start that is over. The engine collects
// for one start at a time (engine.startToken). Only a start that it gave up,
// because the server did not answer in time, can still be at work: no run is
// made of what that one takes, so giving its claims back is right as well, and
// both may do it. The Finish of an earlier start can also be late. Its run is
// known by then, so both delete the same files.
func (s *sftpSource) Begin(ctx context.Context, start sourceStart) (sourceLease, error) {
	instance := instanceName(start.Instance)
	s.mu.Lock()
	s.instance = instance
	s.mu.Unlock()
	if s.config.ReadOnly {
		return sourceLease{Start: start}, nil
	}
	// The name of the claim folder must give the token back after a crash.
	if instanceName(start.Token) != start.Token {
		return sourceLease{}, errors.New("the token of the start is not a file name")
	}
	var aside []sourceLeft
	unsettled := false
	err := s.withWrite(ctx, func(conn *sftpConn) (err error) {
		aside, unsettled, err = s.settleInTime(conn, start, instance)
		if err != nil {
			return fmt.Errorf("the earlier claims cannot be settled: %w", err)
		}
		// What a broken write left behind only takes room, and the next start
		// tries again, so a failure here stops no start.
		_, _ = sftpSweepTemp(conn, s.folder, time.Now())
		return nil
	})
	if err != nil {
		return sourceLease{}, err
	}
	state := &sftpLease{folder: sftpClaimFolder(instance, start.Token, s.config.ID), sent: map[string]bool{}, digests: map[string]string{}, aside: aside, unsettled: unsettled}
	return sourceLease{Start: start, state: state}, nil
}

// Claim takes the entries in their order, which is the same for every
// NightAgent: by chain, and by step within it. After the first step of a chain
// that is lost it asks for no later one. So of two that start together, the one
// that gets the first step gets the whole chain.
//
// A chain with a prompt that was written just now is taken last, after one wait
// for all of them (source_sftp_quiet.go). When one is still being written, or the
// time of the start is not enough for the wait, its chain is lost for this start
// and stays in the folder untouched. The same holds for all of them when the
// claim after the wait fails: what was taken before runs all the same, and Finish
// or the next Begin gives back what that claim may have moved.
//
// The original of a copy in the chain is a chain of its own: no other prompt
// decides about it, and it decides about none. One from just now is claimed at
// once, because its copy runs in any case. The same holds for one that an earlier
// run left (Left), but only the very file that was read is that one.
//
// On an error some prompts may be claimed, also one whose answer was lost. The
// caller then ends the lease with Finish, which gives them all back.
func (s *sftpSource) Claim(ctx context.Context, lease sourceLease, entries []sourceEntry) ([]sourceEntry, error) {
	if s.config.ReadOnly || len(entries) == 0 {
		return nil, nil
	}
	state, _ := lease.state.(*sftpLease)
	if state == nil {
		return nil, errSFTPLease
	}
	named, err := sourceChainNames(s.settings)
	if err != nil {
		return nil, err
	}
	chainOf := func(entry sourceEntry) string {
		if entry.Copied {
			return "/" + entry.Name // No chain has a slash in its name.
		}
		return named(entry.Name)
	}
	state.left, state.refused = nil, nil
	var lost, watch, changed []sourceEntry // changed are of a chain with another text than was read
	var young, others []string             // others are the names of these texts
	err = s.withClaims(ctx, state, func(conn *sftpConn, folder string) error {
		conn.allow(sftpAnswerBytes)
		made, err := conn.Lstat(folder)
		if err != nil {
			return fmt.Errorf("the claim folder cannot be looked at: %w", conn.problem(err))
		}
		state.made = made.ModTime()
		var quiet []sourceEntry
		quiet, watch, young = sftpQuietSplit(entries, state.made, chainOf)
		lost, changed, others, err = s.takePrompts(conn, lease.Start.Token, state, folder, quiet, chainOf)
		return err
	})
	if err != nil {
		return lost, err
	}
	leave := func(lost, left []sourceEntry, written []string) ([]sourceEntry, error) {
		return s.leavePrompts(state, entries, lost, append(changed, left...), append(others, written...), chainOf)
	}
	if len(watch) == 0 {
		return leave(lost, nil, nil)
	}
	// No connection is held here: the answers of other runs need them.
	enough, err := sftpQuietWait(ctx)
	if err != nil {
		return nil, err
	}
	if !enough {
		return leave(append(lost, watch...), watch, young)
	}
	var gone, left, refused, late []sourceEntry
	var written, lateNames []string
	err = s.withClaims(ctx, state, func(conn *sftpConn, folder string) (err error) {
		var quiet []sourceEntry
		if quiet, gone, left, written, err = s.stillQuiet(conn, state, watch, chainOf); err != nil {
			return err
		}
		refused, late, lateNames, err = s.takePrompts(conn, lease.Start.Token, state, folder, quiet, chainOf)
		return err
	})
	if err != nil {
		if lost = append(lost, watch...); sftpTookNothing(entries, lost, chainOf) {
			return lost, state.withRefused(err) // Nothing else was taken, so nothing would show the failure.
		}
		rest := slices.DeleteFunc(watch, func(entry sourceEntry) bool { // A refused one has its own report.
			return slices.ContainsFunc(state.refused, func(refused sourceLeft) bool { return refused.Name == entry.Name })
		})
		state.leave(rest, fmt.Errorf("it was written to just before the start, and it could not be claimed after the wait: %w", err))
		return leave(lost, nil, nil)
	}
	lost = append(append(append(lost, gone...), refused...), left...)
	return leave(lost, append(left, late...), append(written, lateNames...))
}

// withClaims runs a part of Claim in the claim folder, which it makes. Each part
// has its own connection, and the server behind the address can be another one by
// then, so each checks that the server renames as claim_mode asks.
func (s *sftpSource) withClaims(ctx context.Context, state *sftpLease, do func(conn *sftpConn, folder string) error) error {
	return s.withWrite(ctx, func(conn *sftpConn) error {
		if s.claimMode == sftpClaimAtomic && !conn.renamesAtomically() {
			return errSFTPNotAtomic
		}
		state.claimed = true
		folder, err := sftpMakeFolders(conn, s.folder, state.folder...)
		if err != nil {
			return err
		}
		return do(conn, folder)
	})
}

// takePrompts takes prompts in their order and returns those that are lost. left
// are those of them whose chain has a prompt with another text than was read, and
// written names these prompts: somebody writes to them, so the next start has to
// come back for them. A prompt that the server does not let it read is noted in
// state.refused, with the lost ones of its chain.
func (s *sftpSource) takePrompts(conn *sftpConn, token string, state *sftpLease, folder string, entries []sourceEntry, chainOf func(sourceEntry) string) (lost, left []sourceEntry, written []string, err error) {
	lostChains, writtenChains, refusedChains := map[string]bool{}, map[string]bool{}, map[string]error{}
	for _, entry := range entries {
		chain := chainOf(entry)
		if !lostChains[chain] {
			taken, why, err := s.takePrompt(conn, token, state, folder, entry)
			if err != nil {
				return lost, left, written, fmt.Errorf("%s cannot be claimed: %w", sftpClaimLabel(conn, entry.Name), err)
			}
			if taken {
				continue
			}
			lostChains[chain] = true
			switch {
			case errors.Is(why, errSFTPBeingWritten):
				writtenChains[chain] = true
				written = append(written, entry.Name)
			case why != nil:
				refusedChains[chain] = why
			}
		}
		lost = append(lost, entry)
		if writtenChains[chain] {
			left = append(left, entry)
		}
		if why := refusedChains[chain]; why != nil {
			state.refused = append(state.refused, sourceLeft{Name: entry.Name, Why: "read_refused", Err: why})
		}
	}
	return lost, left, written, nil
}

// takePrompt moves one prompt into the claim folder and looks at it there. It is
// this start's only when taken is true. What was moved and is not the entry goes
// back at once, and why says the reason: errSFTPBeingWritten for another version or
// text than the one that was read, or what the server said when it refused to read
// it. Another text of a copy in the chain is no news for the start, whose copy
// runs, and neither is a prompt that another NightAgent has: then why is nil.
func (s *sftpSource) takePrompt(conn *sftpConn, token string, state *sftpLease, folder string, entry sourceEntry) (taken bool, why, err error) {
	from, err := sftpRemotePath(s.folder, entry.Name)
	if err != nil {
		return false, nil, err
	}
	to, err := sftpBelow(folder, entry.Name)
	if err != nil {
		return false, nil, err
	}
	var refused error
	if _, again := state.sent[entry.Name]; again {
		// This lease sent the rename before, and it may have worked without its
		// answer. A rename that replaces could now put a new prompt of that name
		// over the claimed one, so this one does not replace.
		state.sent[entry.Name] = true
		refused = sftpMoveNew(conn, from, to)
	} else {
		state.sent[entry.Name] = true
		refused = conn.renameClaim(from, to)
	}
	if refused != nil {
		claimed, waiting, err := sftpClaimMoved(conn, from, to, refused)
		if err != nil {
			return false, nil, err
		}
		if state.sent[entry.Name] = claimed; !claimed || waiting {
			return false, nil, nil
		}
	}
	// The prompt is out of the way of its writers now. SFTP gives the time in
	// whole seconds, so only the digest shows a replacement of the same size
	// that came between the reading and the rename.
	_, current, readErr := sftpRead(conn, folder, entry.Name, sftpMaxPromptBytes)
	if errors.Is(readErr, errPromptGone) {
		state.sent[entry.Name] = false
		return false, nil, nil
	}
	changed := errors.Is(readErr, errSFTPReadChanged)
	refusedRead := readErr != nil && !changed && !conn.Dead() && conn.ctx.Err() == nil && !sftpIsFolder(conn, to)
	copied := entry.Copied && !entry.Left // No copy of an original that a run left runs now.
	if copied && (entry.Digest == "" || changed || refusedRead) {
		// Its copy runs, so the original must not run again from the folder. Whether
		// it has the text of the copy is not known, also when the server refuses to
		// read it, so it must not be deleted either: Finish names it, and the next
		// Begin compares it with the run.
		state.digests[entry.Name] = ""
		return true, nil, nil
	}
	same := current.Version == entry.Version && (entry.Digest == "" || current.Digest == entry.Digest)
	if copied { // Its text runs from the chain, whatever its time is now.
		same = current.Digest == entry.Digest
	}
	if readErr == nil && same {
		state.digests[entry.Name] = current.Digest
		return true, nil, nil
	}
	// It is another prompt, or cannot be read, or the connection is lost. In the
	// last case this fails as well, and Finish or the next Begin does it.
	replaced, err := s.giveBack(conn, token, folder, entry.Name)
	state.sent[entry.Name] = err != nil
	switch {
	case err != nil:
		return false, nil, err
	case readErr != nil && !changed:
		return false, sftpReadRefused(conn, entry.Name, replaced, readErr), nil
	case !copied:
		why = errSFTPBeingWritten
	}
	return false, why, nil
}

// sftpIsFolder says whether a claimed name is a folder by now. No start settles one,
// so it must not stay claimed, and it cannot run from the folder of the source.
func sftpIsFolder(conn *sftpConn, full string) bool {
	conn.allow(sftpAnswerBytes)
	info, err := conn.Lstat(full)
	return err == nil && info.IsDir()
}

// sftpReadRefused says that a claimed prompt could not be read and where it is now:
// in the folder again, or in replaced when a new prompt has its name.
func sftpReadRefused(conn *sftpConn, name, replaced string, err error) error {
	where := "it went back to its source"
	if replaced != "" {
		where = fmt.Sprintf("a new prompt has its name, and it is kept in %s/%s/%s", sftpOwnFolder, sftpReplacedFolder, sftpClaimLabel(conn, replaced))
	}
	return sftpShort(fmt.Errorf("%s cannot be claimed, so %s, and the next start tries again: %w", sftpClaimLabel(conn, name), where, sftpHide(err, conn.secret)))
}

// renameClaim is the one step that decides who has a prompt.
func (c *sftpConn) renameClaim(from, to string) error {
	c.allow(sftpAnswerBytes)
	if c.renamesAtomically() {
		return c.problem(c.PosixRename(from, to))
	}
	return c.problem(c.Rename(from, to))
}

// sftpClaimMoved finds out whether the prompt is this start's after a rename
// that gave an error: an earlier one may have moved it. It is this start's only
// when it has the new name and not the old one any more. With both names
// the old one may be a new prompt, or the same one on a server that stopped half
// way, which others can still take. Then it counts as lost, and Finish sets the
// claimed file aside.
func sftpClaimMoved(conn *sftpConn, from, to string, refused error) (claimed, waiting bool, err error) {
	claimed, err = sftpIsThere(conn, to)
	if err != nil {
		return false, false, errors.Join(refused, err)
	}
	waiting, err = sftpIsThere(conn, from)
	if err != nil {
		return false, false, errors.Join(refused, err)
	}
	if waiting && !claimed && !errors.Is(refused, fs.ErrNotExist) {
		return false, true, refused // Nobody took it: the server does not let NightAgent do so.
	}
	return claimed, waiting, nil
}

// sftpIsThere says whether a name exists, as a file, a folder or a link.
func sftpIsThere(conn *sftpConn, full string) (bool, error) {
	conn.allow(sftpAnswerBytes)
	_, err := conn.Lstat(full)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, conn.problem(err)
}
