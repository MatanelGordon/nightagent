package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"sync"
)

// s3Renames are the tokens of the renames that this process does now. A claim
// for a rename that is not among them was left by a crash.
var s3Renames sync.Map

// renamePrompt puts the prompt listed under its new name with the text raw. A
// bucket has no rename, so for a moment both names are there. The claim on the
// old one keeps every start from it until it is gone. The new name appears last,
// when its files are complete, and only the claimed version of the old one is
// removed.
//
// Before the new name appears the claim says so. After a crash the next start
// of this NightAgent finishes or undoes the rename by that, see settleRename.
func (s *s3Source) renamePrompt(ctx context.Context, instance string, listed sourceEntry, to string, raw []byte, withFiles bool) error {
	token, err := randomSourceID()
	if err != nil {
		return err
	}
	s3Renames.Store(token, true)
	defer s3Renames.Delete(token)
	if _, err = s.client.Head(ctx, s.inbox+to); err == nil {
		return &fs.PathError{Op: "rename", Path: to, Err: fs.ErrExist}
	} else if s3Status(err) != http.StatusNotFound {
		return err
	}
	if err = s.settleEarlierRename(ctx, instance, listed); err != nil {
		return err
	}
	state := &s3LeaseState{claims: map[string]s3OwnedClaim{}, renamedTo: to}
	lease := sourceLease{Start: sourceStart{Token: token, Instance: instance}, state: state}
	lost, err := s.Claim(ctx, lease, []sourceEntry{listed})
	var copies []string
	undo := func(cause error) error {
		back, cancel := sourceTimeout(context.WithoutCancel(ctx), s.config.Timeout)
		defer cancel()
		problems := []error{cause, s.removeMarked(back, copies, token)}
		for _, claim := range state.claims {
			problems = append(problems, s.deleteClaim(back, claim))
		}
		return errors.Join(problems...)
	}
	if err != nil {
		return undo(err)
	}
	if len(lost) > 0 {
		if _, current, readErr := s.Read(ctx, listed); readErr != nil {
			return readErr
		} else if s.entryID(current) != s.entryID(listed) {
			return errRenameChanged
		}
		return errRenameHeld
	}
	claim := state.claims[s.entryID(listed)]
	if withFiles && filesFolder(listed.Name) != filesFolder(to) {
		var copied []s3Object
		if copied, copies, err = s.copyFilesTo(ctx, listed.Name, to, token); err != nil {
			return undo(err)
		}
		if !s.sameFiles(claim.record, copied) {
			return undo(errRenameChanged)
		}
	}
	claim.record.Moving = true
	err = s.writeClaim(ctx, &claim)
	state.claims[s.entryID(listed)] = claim
	if err != nil {
		return undo(err)
	}
	err = s.putNew(ctx, s.inbox+to, raw, "text/markdown; charset=utf-8", token)
	if errors.Is(err, fs.ErrExist) {
		return undo(err)
	}
	// From here on a start can have the new name, so the old one has to go, also
	// when the time of the request is over.
	back, cancel := sourceTimeout(context.WithoutCancel(ctx), s.config.Timeout)
	defer cancel()
	if err != nil {
		object, headErr := s.client.Head(back, s.inbox+to)
		if s3Status(headErr) == http.StatusNotFound {
			return undo(err)
		}
		if headErr != nil || object.Mark != token {
			s.hold(claim)
			return errors.Join(err, headErr)
		}
	}
	if left := s.finishClaim(back, claim); left != nil && left.Why != "changed" {
		s.hold(claim)
		return &leftBehindError{fmt.Errorf("%s is still there, and goes at the next start: %w", listed.Name, left.Err)}
	}
	return nil
}

// hold shows a prompt as held until the next start looks at its claim.
func (s *s3Source) hold(claim s3OwnedClaim) {
	s.mu.Lock()
	defer s.mu.Unlock()
	held := map[string]string{claim.record.id(s): ""}
	for id, by := range s.held {
		held[id] = by
	}
	s.held = held
}

// settleEarlierRename ends an earlier rename of the same prompt that was cut
// off. A source that no start reads has nobody else to do it.
func (s *s3Source) settleEarlierRename(ctx context.Context, instance string, listed sourceEntry) error {
	claim, etag, err := s.readClaim(ctx, s.claimKey(listed))
	if s3Status(err) == http.StatusNotFound {
		return nil
	}
	if err != nil {
		return err
	}
	if claim.Instance != instance || claim.RenamedTo == "" {
		return nil // Claim decides about it.
	}
	if _, holds := s.settleRename(ctx, s3OwnedClaim{record: claim, key: s.claimKey(listed), claimETag: etag}); holds {
		return errRenameHeld
	}
	return nil
}

// settleRename decides about a claim for a rename of this instance. While the
// rename goes on it holds the prompt. After a crash it is finished when the new
// name is there, and undone when that was never written. When it may have been
// written but is not there, it was not reached, or another NightAgent has run it
// already. Running a prompt twice is worse than holding it, so it is held then.
func (s *s3Source) settleRename(ctx context.Context, claim s3OwnedClaim) (by string, holds bool) {
	record := claim.record
	if _, active := s3Renames.Load(record.Token); active {
		return "", true
	}
	stuck := fmt.Sprintf("an interrupted rename to %s, claim %s", record.RenamedTo, claim.key)
	target, err := s.client.Head(ctx, s.inbox+record.RenamedTo)
	if err != nil && s3Status(err) != http.StatusNotFound {
		return stuck, true
	}
	there := err == nil && target.Mark == record.Token
	if there {
		left := s.finishClaim(ctx, claim)
		return stuck, left != nil && left.Why != "changed"
	}
	if record.Moving && !s.claimIsOver(ctx, record) {
		return stuck, true
	}
	if !record.Moving {
		copies, err := s.client.List(ctx, s.filesPrefix(record.RenamedTo), "")
		keys := make([]string, 0, len(copies))
		for _, object := range copies {
			keys = append(keys, object.Key)
		}
		if err != nil || s.removeMarked(ctx, keys, record.Token) != nil {
			return stuck, true
		}
	}
	return stuck, s.deleteClaim(ctx, claim) != nil
}
