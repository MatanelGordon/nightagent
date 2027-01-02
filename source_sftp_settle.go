// U2 owns this file: how the claims of an SFTP source end.

package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"strings"
)

// Two rules hold for every path through this file:
//   - a claimed file is deleted only when a run has its prompt;
//   - a prompt goes back with sftpMoveNew, which never replaces a file.
// Every step can be done twice: what is gone already counts as done.

// settleInstance ends the claims that earlier starts of this instance left. It
// looks only into the folder of the instance, so it cannot touch a claim of
// another one. A claim of another source ID stays, because the runs of that
// source are not known here.
func (s *sftpSource) settleInstance(conn *sftpConn, start sourceStart, instance string) error {
	folder, err := sftpLookFolders(conn, s.folder, sftpOwnFolder, sftpClaimsFolder, instance)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	infos, err := sftpClaimListing(conn, folder)
	if err != nil {
		return err
	}
	kept := len(infos)
	for _, info := range infos {
		token, source, ok := sftpClaimOf(info)
		if !ok || source != s.config.ID {
			continue
		}
		below, err := sftpLookFolders(conn, s.folder, sftpClaimFolder(instance, token, source)...)
		if errors.Is(err, fs.ErrNotExist) { // A late Finish has just done it.
			kept--
			continue
		}
		if err != nil {
			return err
		}
		left, empty, err := s.settleFolder(conn, token, below, func(file os.FileInfo) bool {
			return !file.IsDir() && start.ran(token, file.Name())
		})
		if err != nil {
			return err
		}
		for _, item := range left {
			// A prompt that ran and cannot be deleted stays claimed: it is held and
			// does not run again. One that did not run must not wait unseen.
			if item.Why != "not_removed" {
				return item.Err
			}
		}
		if empty {
			kept--
		}
	}
	if kept == 0 {
		sftpDropFolder(conn, folder)
	}
	return nil
}

// settleFolder ends the claims in the folder of one start: it deletes those that
// ran and gives every other one back. It goes by what is on the server and not
// by what Claim remembers, so a claim whose answer was lost is settled too. What
// fails is in left, and stays claimed until the next Begin. empty says that the
// folder is gone or has nothing in it.
func (s *sftpSource) settleFolder(conn *sftpConn, token, folder string, ran func(os.FileInfo) bool) (left []sourceLeft, empty bool, err error) {
	infos, err := sftpClaimListing(conn, folder)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, true, nil
	}
	if err != nil {
		return nil, false, err
	}
	var remove, back []string
	for _, info := range infos {
		switch name := info.Name(); {
		case sftpName(name) != nil: // No claim has such a name, so it is not ours.
		case ran(info):
			remove = append(remove, name)
		default:
			back = append(back, name)
		}
	}
	kept := len(infos)
	// Finish has little time, and a prompt that ran matters most.
	for _, name := range remove {
		full, err := sftpBelow(folder, name)
		if err == nil {
			err = sftpRemoveFile(conn, full)
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			left = append(left, sourceLeft{Name: name, Why: "not_removed", Err: sftpShort(fmt.Errorf("%s cannot be deleted from %s: %w", name, folder, err))})
			continue
		}
		kept--
	}
	for _, name := range back {
		if err := s.giveBack(conn, token, folder, name); err != nil {
			left = append(left, sourceLeft{Name: name, Why: "claim_kept", Err: sftpShort(err)})
			continue
		}
		kept--
	}
	if kept == 0 {
		sftpDropFolder(conn, folder)
	}
	return left, kept == 0, nil
}

// sftpDropFolder removes a folder that was seen to be empty. It may fail: an
// empty folder does no harm, and the next Begin finds it again.
func sftpDropFolder(conn *sftpConn, folder string) {
	conn.allow(sftpAnswerBytes)
	_ = conn.RemoveDirectory(folder)
}

// giveBack moves a prompt that did not run from its claim folder back to the
// folder of the source. When a new prompt has the name by now, the new one wins,
// and the old one goes to .nightagent/replaced/<token>/, where it is kept for
// the person and never runs by itself.
func (s *sftpSource) giveBack(conn *sftpConn, token, folder, name string) error {
	failed := func(err error) error {
		return fmt.Errorf("%s cannot be given back from %s: %w", name, folder, err)
	}
	from, err := sftpBelow(folder, name)
	if err != nil {
		return failed(err)
	}
	to, err := sftpRemotePath(s.folder, name)
	if err != nil {
		return failed(err)
	}
	err = sftpMoveNew(conn, from, to)
	if errors.Is(err, fs.ErrExist) {
		aside, makeErr := sftpMakeFolders(conn, s.folder, sftpOwnFolder, sftpReplacedFolder, token)
		if makeErr != nil {
			return failed(makeErr)
		}
		if to, err = sftpBelow(aside, name); err != nil {
			return failed(err)
		}
		err = sftpMoveNew(conn, from, to)
	}
	if errors.Is(err, fs.ErrNotExist) {
		// The claimed file is gone, which is done. A server says the same when the
		// folder to move to is gone, and then the prompt is still here.
		there, lookErr := sftpIsThere(conn, from)
		if lookErr != nil {
			return failed(lookErr)
		}
		if !there {
			return nil
		}
	}
	if err != nil {
		return failed(err)
	}
	return nil
}

// Finish ends the claims of a start. When its run is saved and the source gives
// its prompts away, those in taken are deleted. Everything else in the claim
// folder goes back, because it did not run: that is also a claim which the start
// gave up before and could not release.
func (s *sftpSource) Finish(ctx context.Context, lease sourceLease, committed bool, taken []sourceEntry) []sourceLeft {
	state, _ := lease.state.(*sftpLease)
	if s.config.ReadOnly || state == nil || !state.claimed {
		return nil
	}
	ran := map[string]sourceEntry{}
	if committed && s.snapshot() == "move" {
		for _, entry := range taken {
			ran[entry.Name] = entry
		}
	}
	var left []sourceLeft
	changed := map[string]bool{}
	err := s.withWrite(ctx, func(conn *sftpConn) error {
		folder, err := sftpLookFolders(conn, s.folder, state.folder...)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		left, _, err = s.settleFolder(conn, lease.Start.Token, folder, func(file os.FileInfo) bool {
			entry, took := ran[file.Name()]
			if took && sftpClaimChanged(conn, folder, file, entry) {
				changed[file.Name()] = true
				return false
			}
			return took
		})
		return err
	})
	if err != nil { // Nothing is known, so every prompt is named.
		why := "claim_kept"
		if len(ran) > 0 {
			why = "not_removed"
		}
		left = make([]sourceLeft, 0, len(taken))
		for _, entry := range taken {
			left = append(left, sourceLeft{Name: entry.Name, Why: why, Err: err})
		}
		return left
	}
	for _, item := range left {
		delete(changed, item.Name) // It is not back in the folder, which its item says.
	}
	for _, entry := range taken {
		if changed[entry.Name] {
			left = append(left, sourceLeft{Name: entry.Name, Why: "changed", Err: errTakenChanged})
		}
	}
	return left
}

// sftpClaimChanged says whether somebody wrote into a claimed file after the run
// took it, such as an upload that still had the file open. The times of a listing
// can be less exact than those of one file, so a difference is looked at again:
// a prompt that ran must not go back for that.
func sftpClaimChanged(conn *sftpConn, folder string, file os.FileInfo, entry sourceEntry) bool {
	if sftpVersion(file) == entry.Version {
		return false
	}
	full, err := sftpBelow(folder, file.Name())
	if err != nil {
		return false
	}
	conn.allow(sftpAnswerBytes)
	info, err := conn.Lstat(full)
	return err == nil && sftpVersion(info) != entry.Version
}

// releasePart gives back these claims of a start. The others stay until Finish.
func (s *sftpSource) releasePart(ctx context.Context, lease sourceLease, entries []sourceEntry) []sourceLeft {
	state, _ := lease.state.(*sftpLease)
	if s.config.ReadOnly || state == nil || !state.claimed {
		return nil
	}
	var left []sourceLeft
	err := s.withWrite(ctx, func(conn *sftpConn) error {
		folder, err := sftpLookFolders(conn, s.folder, state.folder...)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if err := s.giveBack(conn, lease.Start.Token, folder, entry.Name); err != nil {
				left = append(left, sourceLeft{Name: entry.Name, Why: "claim_kept", Err: sftpShort(err)})
			}
		}
		return nil
	})
	if err != nil {
		left = make([]sourceLeft, 0, len(entries))
		for _, entry := range entries {
			left = append(left, sourceLeft{Name: entry.Name, Why: "claim_kept", Err: err})
		}
	}
	return left
}

// snapshot says what a start does with the prompts that it takes.
func (s *sftpSource) snapshot() string {
	if s.config.Snapshot == "" && s.settings == nil {
		return "move"
	}
	return sourceSnapshot(s.config, s.settings)
}

// sftpClaimOf reads the name of a claim folder, <token>.<source ID>. A source ID
// has no dot, so the last dot ends the token. Anything that NightAgent would not
// have made itself is not ok.
func sftpClaimOf(info os.FileInfo) (token, source string, ok bool) {
	name := info.Name()
	dot := strings.LastIndex(name, ".")
	if !info.IsDir() || dot < 0 || sftpName(name) != nil {
		return "", "", false
	}
	token, source = name[:dot], name[dot+1:]
	return token, source, instanceName(token) == token && sourceIDPattern.MatchString(source)
}

// sftpLookFolders is the path of these folders below root. Each one must be a
// folder itself: a link could lead out of the folder of the source. One that is
// missing gives fs.ErrNotExist.
func sftpLookFolders(conn *sftpConn, root string, names ...string) (string, error) {
	full, err := sftpBelow(root, names...)
	if err != nil {
		return "", err
	}
	current := path.Clean(root)
	for _, name := range names {
		conn.allow(sftpAnswerBytes)
		current = path.Join(current, name)
		info, err := conn.Lstat(current)
		if err != nil {
			return "", fmt.Errorf("the folder %s cannot be looked at: %w", name, conn.problem(err))
		}
		if !info.IsDir() {
			return "", fmt.Errorf("%s: %w", name, errSFTPNotFolder)
		}
	}
	return full, nil
}

// sftpClaimListing lists one folder of the claims, with the limits of a listing
// of prompts. A listing that is too long is an error: a part of it would say
// that the other claims are not there.
func sftpClaimListing(conn *sftpConn, folder string) ([]os.FileInfo, error) {
	conn.allow(sftpListBytes)
	infos, err := conn.ReadDirContext(conn.ctx, folder)
	if err = conn.problem(err); err != nil {
		return nil, fmt.Errorf("the claims in %s cannot be listed: %w", folder, err)
	}
	if len(infos) > sftpMaxEntries {
		return nil, fmt.Errorf("the claims in %s cannot be listed: %w", folder, errSFTPManyClaims)
	}
	return infos, nil
}
