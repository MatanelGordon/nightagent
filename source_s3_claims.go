package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// s3Claim is the body of a claim. It names one object by its name, ETag and
// Last-Modified: a prompt put back with the same bytes has the same ETag, but
// it is another object, and no claim of the earlier one may remove it.
type s3Claim struct {
	Instance     string    `json:"instance"`
	Token        string    `json:"token"`
	Name         string    `json:"name"`
	ETag         string    `json:"etag"`
	LastModified time.Time `json:"last_modified"`
	At           time.Time `json:"at"`
	// Files are the files that go with the prompt. It is null until the start has
	// copied them, and empty when the prompt has none.
	Files []s3TakenFile `json:"files"`
	// RenamedTo is the new name when the claim is for a rename, and Moving says
	// that the prompt may be there under that name already.
	RenamedTo string `json:"renamed_to,omitempty"`
	Moving    bool   `json:"moving,omitempty"`
}

// s3MaxClaimBytes is far above a claim with the most files, which it lists.
const s3MaxClaimBytes = 16 << 20

// s3Modified is a Last-Modified as every answer gives it: a header has whole
// seconds, and a listing may have fractions.
func s3Modified(value time.Time) time.Time { return value.UTC().Truncate(time.Second) }

// names says whether object is the one the claim was made for.
func (c s3Claim) names(object s3Object) bool {
	return object.ETag == c.ETag && s3Modified(object.Changed).Equal(s3Modified(c.LastModified))
}

type s3OwnedClaim struct {
	record    s3Claim
	key       string
	claimETag string
}

type s3LeaseState struct {
	claims    map[string]s3OwnedClaim
	renamedTo string // when the lease is for a rename
}

func (s *s3Source) claimsPrefix() string { return s.root + ".nightagent/claims/" }

// claimID names one version of a prompt. The time is part of it, since a prompt
// that is put again with the same bytes keeps its ETag.
func (s *s3Source) claimID(name, etag string, changed time.Time) string {
	return fmt.Sprintf("%s@%s@%d", name, etag, s3Modified(changed).Unix())
}

func (c s3Claim) id(s *s3Source) string { return s.claimID(c.Name, c.ETag, c.LastModified) }

func (s *s3Source) entryID(entry sourceEntry) string {
	return s.claimID(entry.Name, entry.Version, entry.Changed)
}

func (s *s3Source) claimKey(entry sourceEntry) string { return s.claimsPrefix() + s.entryID(entry) }

func (s *s3Source) Begin(ctx context.Context, start sourceStart) (sourceLease, error) {
	state := &s3LeaseState{claims: map[string]s3OwnedClaim{}}
	objects, err := s.client.List(ctx, s.claimsPrefix(), "")
	if err != nil {
		return sourceLease{}, err
	}
	held := map[string]string{}
	for _, object := range objects {
		claim, claimETag, err := s.readClaim(ctx, object.Key)
		if err != nil {
			held[strings.TrimPrefix(object.Key, s.claimsPrefix())] = "a claim that cannot be read, " + object.Key
			continue
		}
		owned := s3OwnedClaim{record: claim, key: object.Key, claimETag: claimETag}
		if claim.Instance != start.Instance {
			if !s.claimIsOver(ctx, claim) {
				held[claim.id(s)] = "NightAgent " + claim.Instance + ", claim " + object.Key
			}
			continue
		}
		if claim.RenamedTo != "" {
			if by, holds := s.settleRename(ctx, owned); holds {
				held[claim.id(s)] = by
			}
			continue
		}
		end, err := s.claimedEnd(ctx, start, claim)
		if err != nil {
			held[claim.id(s)] = ""
			continue
		}
		if end != claimBack {
			// One that changed has lost its claim, so what is there now is free.
			if left := s.finishClaim(ctx, owned); left != nil && left.Why != "changed" {
				held[claim.id(s)] = ""
			}
			continue
		}
		if err := s.deleteClaim(ctx, owned); err != nil {
			return sourceLease{}, err
		}
	}
	s.mu.Lock()
	s.held = held
	s.mu.Unlock()
	return sourceLease{Start: start, state: state}, nil
}

// claimedEnd says what becomes of the prompt of an earlier claim of this
// instance: claimBack when its run does not have the text that is there now. A
// prompt that is gone or was replaced is no reason to read more, since
// finishClaim looks at both itself. A run of an earlier release did not record
// its texts (claimAside): then the ETag of the claim has to do, or it would be
// held for ever.
func (s *s3Source) claimedEnd(ctx context.Context, start sourceStart, claim s3Claim) (claimEnd, error) {
	if !start.ran(claim.Token, claim.Name) {
		return claimBack, nil
	}
	if start.Took == nil { // Every claim of a committed token counts.
		return claimDelete, nil
	}
	body, object, err := s.client.Get(ctx, s.inbox+claim.Name, s3MaxPromptBytes)
	if s3Status(err) == http.StatusNotFound || err == nil && !claim.names(object) {
		return claimDelete, nil
	}
	if err != nil {
		return claimStays, err
	}
	return start.claimEnd(claim.Token, claim.Name, claimText{digest: digest(body), rested: true}), nil
}

// readClaim reads a claim and gives its own ETag.
func (s *s3Source) readClaim(ctx context.Context, key string) (s3Claim, string, error) {
	body, object, err := s.client.Get(ctx, key, s3MaxClaimBytes)
	if err != nil {
		return s3Claim{}, "", err
	}
	var claim s3Claim
	if err = json.Unmarshal(body, &claim); err != nil {
		return s3Claim{}, "", err
	}
	if !safeName(claim.Name) || claim.ETag == "" {
		return s3Claim{}, "", errors.New("the claim names no prompt")
	}
	return claim, object.ETag, nil
}

// claimIsOver says whether something else came in the place of what a claim was
// made for: another prompt, or other files. The files count from when the
// claim lists them; until then its owner is still copying. What cannot be
// looked at is held.
func (s *s3Source) claimIsOver(ctx context.Context, claim s3Claim) bool {
	object, err := s.client.Head(ctx, s.inbox+claim.Name)
	if err != nil {
		return s3Status(err) == http.StatusNotFound
	}
	if !claim.names(object) {
		return true
	}
	if claim.Files == nil || claim.RenamedTo != "" { // A rename moves the files itself.
		return false
	}
	files, err := s.client.List(ctx, s.filesPrefix(claim.Name), "")
	return err == nil && !s.sameFiles(claim, files)
}

// Claim is for a caller that copies no files itself: those that are there now
// go with their prompt. A start uses claimCollected.
func (s *s3Source) Claim(ctx context.Context, lease sourceLease, entries []sourceEntry) ([]sourceEntry, error) {
	return s.claim(ctx, lease, entries, func(entry sourceEntry) ([]s3TakenFile, error) {
		objects, err := s.client.List(ctx, s.filesPrefix(entry.Name), "")
		return s.takenFiles(entry.Name, objects), err
	})
}

// claim takes the entries in their order, which is the same for every
// NightAgent: by chain, and by step within it. After the first step of a chain
// that is lost it asks for no later one. So of two that start together, the one
// that gets the first step gets the whole chain. If each took a part, both would
// give their part back, and the chain could wait like that every night.
func (s *s3Source) claim(ctx context.Context, lease sourceLease, entries []sourceEntry, filesOf func(sourceEntry) ([]s3TakenFile, error)) ([]sourceEntry, error) {
	state, ok := lease.state.(*s3LeaseState)
	if !ok || state == nil {
		return nil, errors.New("invalid S3 source lease")
	}
	seen := s.client.now() // every entry was read before this
	chainOf, err := sourceChainNames(s.s)
	if err != nil {
		return nil, err
	}
	var lost []sourceEntry
	lostChains := map[string]bool{}
	for _, entry := range entries {
		chain := chainOf(entry.Name)
		if lostChains[chain] {
			lost = append(lost, entry)
			continue
		}
		files, err := filesOf(entry)
		if err != nil {
			return lost, err
		}
		claim, served, taken, err := s.takeClaim(ctx, lease, entry, files)
		if err != nil {
			return lost, err
		}
		if !taken {
			lostChains[chain] = true
			lost = append(lost, entry)
			continue
		}
		id := s.entryID(entry)
		state.claims[id] = claim
		present, err := s.claimedPresent(ctx, claim, served, seen)
		if err != nil {
			return lost, err
		}
		if !present {
			if err = s.deleteClaim(ctx, claim); err != nil {
				return lost, err
			}
			delete(state.claims, id)
			lostChains[chain] = true
			lost = append(lost, entry)
		}
	}
	return lost, nil
}

// takeClaim creates the claim of one entry. taken is false when another start
// holds it. A claim of this start is there already when its reply was lost. One
// for files that were replaced since is taken over.
// served is the server's time at which the claim was there.
func (s *s3Source) takeClaim(ctx context.Context, lease sourceLease, entry sourceEntry, files []s3TakenFile) (owned s3OwnedClaim, served time.Time, taken bool, err error) {
	record := s3Claim{
		Instance: lease.Start.Instance, Token: lease.Start.Token, Name: entry.Name, ETag: entry.Version,
		LastModified: s3Modified(entry.Changed), At: time.Now().UTC(), Files: files,
	}
	if state, ok := lease.state.(*s3LeaseState); ok {
		record.RenamedTo = state.renamedTo
	}
	body, err := json.Marshal(record)
	if err != nil {
		return s3OwnedClaim{}, time.Time{}, false, err
	}
	owned = s3OwnedClaim{record: record, key: s.claimKey(entry)}
	for try := 0; ; try++ {
		created, err := s.client.Put(ctx, owned.key, body, s3PutOptions{IfNoneMatch: true, ContentType: "application/json"})
		if s3Status(err) != http.StatusPreconditionFailed {
			owned.claimETag = created.ETag
			return owned, created.Served, err == nil, err
		}
		existingBody, existing, err := s.client.Get(ctx, owned.key, s3MaxClaimBytes)
		if s3Status(err) == http.StatusNotFound {
			return s3OwnedClaim{}, time.Time{}, false, nil // its holder has just finished
		}
		if err != nil {
			return s3OwnedClaim{}, time.Time{}, false, err
		}
		var current s3Claim
		if json.Unmarshal(existingBody, &current) != nil {
			return s3OwnedClaim{}, time.Time{}, false, nil
		}
		if current.Instance == record.Instance && current.Token == record.Token {
			owned.claimETag = existing.ETag
			return owned, existing.Served, true, nil
		}
		if try > 0 || current.Name != record.Name || !s.claimIsOver(ctx, current) {
			return s3OwnedClaim{}, time.Time{}, false, nil
		}
		// Of two that do this, only the first can delete it, and then only one can
		// make the new claim.
		if err = s.deleteClaim(ctx, s3OwnedClaim{record: current, key: owned.key, claimETag: existing.ETag}); err != nil {
			return s3OwnedClaim{}, time.Time{}, false, err
		}
	}
}

// claimedPresent looks at the prompt again once its claim is held. Another
// NightAgent may have run and removed it after this start read it, and then its
// claim is gone too, so the claim alone does not say that the prompt is free.
//
// The look counts only when the second in which the prompt was written was over
// before it: then any later write has another Last-Modified, and Finish sees
// the difference also when the bytes are the same. served, the time of an
// earlier answer, can show that. The Date of the same answer cannot, since the
// object may have been read before it. Otherwise, and without a Date, a second
// after seen is enough, so a start waits at most one second for all prompts.
func (s *s3Source) claimedPresent(ctx context.Context, claim s3OwnedClaim, served, seen time.Time) (bool, error) {
	present, err := s.claimedObject(ctx, claim)
	if err != nil || !present || !served.Before(claim.record.LastModified.Add(time.Second)) {
		return present, err
	}
	if rest := seen.Add(time.Second).Sub(s.client.now()); rest > 0 {
		if err = s.client.wait(ctx, rest); err != nil {
			return false, err
		}
	}
	return s.claimedObject(ctx, claim)
}

func (s *s3Source) claimedObject(ctx context.Context, claim s3OwnedClaim) (bool, error) {
	object, err := s.client.Head(ctx, s.inbox+claim.record.Name)
	if s3Status(err) == http.StatusNotFound {
		return false, nil
	}
	return err == nil && claim.record.names(object), err
}

func (s *s3Source) Finish(ctx context.Context, lease sourceLease, committed bool, taken []sourceEntry) []sourceLeft {
	state, ok := lease.state.(*s3LeaseState)
	if !ok || state == nil {
		return []sourceLeft{{Why: "claim_kept", Err: errors.New("invalid S3 source lease")}}
	}
	var left []sourceLeft
	for _, entry := range taken {
		claim, ours := state.claims[s.entryID(entry)]
		if !ours {
			continue
		}
		if claim.record.Files == nil { // Nothing was copied, so no file is ours.
			claim.record.Files = []s3TakenFile{}
		}
		if !committed || s.config.ReadOnly || s.snapshot() != "move" {
			if err := s.deleteClaim(ctx, claim); err != nil {
				left = append(left, sourceLeft{Name: entry.Name, Why: "claim_kept", Err: err})
			}
			continue
		}
		if item := s.finishClaim(ctx, claim); item != nil {
			left = append(left, *item)
		}
	}
	return left
}

func (s *s3Source) snapshot() string {
	if s.config.Snapshot != "" {
		return s.config.Snapshot
	}
	if s.s != nil {
		return sourceSnapshot(s.config, s.s)
	}
	return "move"
}

// deleteClaim removes a claim of this start. One that somebody else has by now
// is gone as well.
func (s *s3Source) deleteClaim(ctx context.Context, claim s3OwnedClaim) error {
	if claim.claimETag == "" { // An answer was lost, so look which claim is there.
		current, etag, err := s.readClaim(ctx, claim.key)
		if s3Status(err) == http.StatusNotFound || err == nil && current.Token != claim.record.Token {
			return nil
		}
		if err != nil {
			return err
		}
		claim.claimETag = etag
	}
	err := s.client.Delete(ctx, claim.key, claim.claimETag)
	if status := s3Status(err); status == http.StatusNotFound || status == http.StatusPreconditionFailed {
		return nil
	}
	return err
}
