// U2 owns this file: how a start takes prompts from an SFTP source.

package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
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
//     only when it has the text that the run has (settleInstance).
//
// Nobody else touches a claim, and no clock ends one.

// sftpLease is what a start has in the claims folder of a source that may write.
// One start uses it from one goroutine at a time.
type sftpLease struct {
	folder  []string          // the claim folder of the start, below the folder of the source
	claimed bool              // Claim has begun, so there may be something to settle
	sent    map[string]bool   // the prompts whose rename was sent: true while one may be claimed
	digests map[string]string // the text of each claimed prompt, as it was read in the claim folder
	aside   []sourceLeft      // what Begin set aside or had to leave, for the report of Finish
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
	err := s.withWrite(ctx, func(conn *sftpConn) error {
		moved, err := s.settleInstance(conn, start, instance)
		aside = append(aside, moved...)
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
	state := &sftpLease{folder: sftpClaimFolder(instance, start.Token, s.config.ID), sent: map[string]bool{}, digests: map[string]string{}, aside: aside}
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
// and stays in the folder untouched.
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
	chainOf, err := sourceChainNames(s.settings)
	if err != nil {
		return nil, err
	}
	var lost, watch []sourceEntry
	err = s.withWrite(ctx, func(conn *sftpConn) error {
		if s.claimMode == sftpClaimAtomic && !conn.renamesAtomically() {
			return errSFTPNotAtomic
		}
		state.claimed = true
		folder, err := sftpMakeFolders(conn, s.folder, state.folder...)
		if err != nil {
			return err
		}
		conn.allow(sftpAnswerBytes)
		made, err := conn.Lstat(folder)
		if err != nil {
			return fmt.Errorf("the claim folder cannot be looked at: %w", conn.problem(err))
		}
		var quiet []sourceEntry
		quiet, watch = sftpQuietSplit(entries, made.ModTime(), chainOf)
		lost, err = s.takePrompts(conn, lease.Start.Token, state, folder, quiet, chainOf)
		return err
	})
	if err != nil || len(watch) == 0 {
		return lost, err
	}
	// No connection is held here: the answers of other runs need them.
	enough, err := sftpQuietWait(ctx)
	if err != nil {
		return nil, err
	}
	if !enough {
		return append(lost, watch...), nil
	}
	err = s.withWrite(ctx, func(conn *sftpConn) error {
		folder, err := sftpMakeFolders(conn, s.folder, state.folder...)
		if err != nil {
			return err
		}
		quiet, changed, err := s.stillQuiet(conn, state, watch, chainOf)
		if err != nil {
			return err
		}
		more, err := s.takePrompts(conn, lease.Start.Token, state, folder, quiet, chainOf)
		lost = append(append(lost, changed...), more...)
		return err
	})
	return lost, err
}

// takePrompts takes prompts in their order and returns those that are lost.
func (s *sftpSource) takePrompts(conn *sftpConn, token string, state *sftpLease, folder string, entries []sourceEntry, chainOf func(string) string) (lost []sourceEntry, err error) {
	lostChains := map[string]bool{}
	for _, entry := range entries {
		chain := chainOf(entry.Name)
		if !lostChains[chain] {
			taken, err := s.takePrompt(conn, token, state, folder, entry)
			if err != nil {
				return lost, fmt.Errorf("%s cannot be claimed: %w", sftpClaimLabel(conn, entry.Name), err)
			}
			if taken {
				continue
			}
			lostChains[chain] = true
		}
		lost = append(lost, entry)
	}
	return lost, nil
}

// takePrompt moves one prompt into the claim folder and looks at it there. It is
// this start's only when taken is true. What was moved and is not the entry goes
// back at once.
func (s *sftpSource) takePrompt(conn *sftpConn, token string, state *sftpLease, folder string, entry sourceEntry) (taken bool, err error) {
	from, err := sftpRemotePath(s.folder, entry.Name)
	if err != nil {
		return false, err
	}
	to, err := sftpBelow(folder, entry.Name)
	if err != nil {
		return false, err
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
			return false, err
		}
		if state.sent[entry.Name] = claimed; !claimed || waiting {
			return false, nil
		}
	}
	// The prompt is out of the way of its writers now. SFTP gives the time in
	// whole seconds, so only the digest shows a replacement of the same size
	// that came between the reading and the rename.
	_, current, err := sftpRead(conn, folder, entry.Name, sftpMaxPromptBytes)
	if errors.Is(err, errPromptGone) {
		state.sent[entry.Name] = false
		return false, nil
	}
	if err == nil && current.Version == entry.Version && (entry.Digest == "" || current.Digest == entry.Digest) {
		state.digests[entry.Name] = current.Digest
		return true, nil
	}
	// It is another prompt, or cannot be read, or the connection is lost. In the
	// last case this fails as well, and Finish or the next Begin does it.
	_, err = s.giveBack(conn, token, folder, entry.Name)
	state.sent[entry.Name] = err != nil
	return false, err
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
