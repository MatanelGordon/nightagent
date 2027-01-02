package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
)

var (
	_ promptRemover = (*sftpSource)(nil)
	_ promptRenamer = (*sftpSource)(nil)

	errSFTPDeleteHeld = newScheduleError(http.StatusConflict, "prompt_held", "A start or another NightAgent has this prompt now, so it cannot be deleted. Try again later.")
)

// removeListed deletes a prompt if it is still the version that was listed.
// SFTP has no delete with a condition: a change between the look and the delete
// is lost with the prompt.
func (s *sftpSource) removeListed(ctx context.Context, _ string, listed sourceEntry) error {
	full, err := sftpRemotePath(s.folder, listed.Name)
	if err != nil {
		return err
	}
	if listed.Held && !s.config.ReadOnly {
		return errSFTPDeleteHeld // it is not in the folder but in the claims, and it may run now
	}
	return s.withWrite(ctx, func(conn *sftpConn) error {
		err := sftpIsListed(conn, full, listed, errDeleteChanged)
		if err == nil {
			err = sftpRemoveFile(conn, full)
		}
		if errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("%w: %s", errPromptGone, conn.named(listed.Name))
		}
		return err
	})
}

// sftpIsListed says whether the file at full is the version that was listed. A
// missing one gives fs.ErrNotExist, another one gives changed.
func sftpIsListed(conn *sftpConn, full string, listed sourceEntry, changed error) error {
	conn.allow(sftpAnswerBytes)
	info, err := conn.Lstat(full)
	if err != nil {
		return conn.problem(err)
	}
	if !info.Mode().IsRegular() || sftpVersion(info) != listed.Version {
		return changed
	}
	return nil
}

// renamePrompt gives a prompt its new name and its new text. The new text is
// complete in a temp file first. Then, in one call, the prompt is renamed, its
// version is checked, and the new text replaces it. So one name exists at every
// moment: no look finds both, and none finds a part of a text.
//
// A crash between the two renames leaves the old text under the new name, as in
// a folder source. A start that claims the prompt in that instant runs the old
// text, and the new text then comes in as a new prompt: SFTP has no lock that
// could hold the start back.
func (s *sftpSource) renamePrompt(ctx context.Context, _ string, listed sourceEntry, to string, raw []byte, _ bool) error {
	from, err := sftpRemotePath(s.folder, listed.Name)
	if err != nil {
		return err
	}
	target, err := sftpRemotePath(s.folder, to)
	if err != nil {
		return err
	}
	if len(raw) > sftpMaxPromptBytes {
		return wrongInput{fmt.Errorf("%s is larger than %d bytes", to, sftpMaxPromptBytes)}
	}
	if s.config.ReadOnly {
		return errSFTPReadOnly
	}
	if listed.Held {
		return errRenameHeld
	}
	moved := false // the old text may have the new name
	move := func(conn *sftpConn) error {
		// The connection may have been lost after an earlier try was done.
		if moved && sftpIsListed(conn, target, listed, errRenameChanged) == nil {
			return nil
		}
		if err := sftpIsListed(conn, from, listed, errRenameChanged); err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				moved = false // what has the new name, if anything, is not this prompt
				return fmt.Errorf("%w: %s", errPromptGone, conn.named(listed.Name))
			}
			return err
		}
		moved = true
		err := sftpMoveNew(conn, from, target)
		if errors.Is(err, fs.ErrExist) {
			// Taken by another program: the name is not ours, so nothing goes back.
			moved = false
			return err
		}
		// A start may have claimed it, or another program changed it, since the
		// look. And a server can do the rename and answer with an error all the
		// same, so what has the new name decides, not the answer.
		there := sftpIsListed(conn, target, listed, errRenameChanged)
		missing, changed := errors.Is(there, fs.ErrNotExist), errors.Is(there, errRenameChanged)
		switch {
		case errors.Is(err, fs.ErrNotExist) && (missing || changed), err == nil && missing:
			// A start claimed it before or after the move. A file that has the new
			// name now belongs to another program.
			moved = false
			return errRenameHeld
		case err != nil && there != nil:
			moved = !missing // it was refused, and there is nothing to undo
			return err
		}
		return there
	}
	job := sftpWrite{Root: s.folder, Rel: []string{to}, Content: bytes.NewReader(raw), Size: int64(len(raw)), Replace: true}
	err = s.writeAfter(ctx, job, move)
	if err == nil || !moved || errors.Is(err, errSFTPUncertain) {
		return err
	}
	back, cancel := context.WithTimeout(context.WithoutCancel(ctx), sftpSettleTime)
	defer cancel()
	if backErr := s.withWrite(back, func(conn *sftpConn) error { return sftpMoveBack(conn, target, from) }); backErr != nil {
		return sftpShort(fmt.Errorf("%w; the prompt may have the name %s now: %w", err, sftpCut(to, 80), backErr))
	}
	return err
}

// sftpMoveBack undoes a rename whose prompt did not get its new text. Without a
// file at the new name there is nothing to undo.
func sftpMoveBack(conn *sftpConn, target, from string) error {
	conn.allow(sftpAnswerBytes)
	if _, err := conn.Lstat(target); errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return conn.problem(err)
	}
	err := sftpMoveNew(conn, target, from)
	if err == nil || errors.Is(err, fs.ErrExist) {
		return err
	}
	// Here too the server may have done what it answered with an error.
	_, targetErr := conn.Lstat(target)
	if _, fromErr := conn.Lstat(from); fromErr == nil && errors.Is(targetErr, fs.ErrNotExist) {
		return nil
	}
	return err
}
