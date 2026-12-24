package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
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
	// Files are the files that go with the prompt. It is null when the claim
	// does not know them, and empty when the run took none.
	Files []s3TakenFile `json:"files"`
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
	claims map[string]s3OwnedClaim
}

func (s *s3Source) claimsPrefix() string { return s.root + ".nightagent/claims/" }

func (s *s3Source) claimID(name, etag string) string { return name + "@" + etag }

func (s *s3Source) claimKey(entry sourceEntry) string {
	return s.claimsPrefix() + s.claimID(entry.Name, entry.Version)
}

func (s *s3Source) Begin(ctx context.Context, start sourceStart) (sourceLease, error) {
	state := &s3LeaseState{claims: map[string]s3OwnedClaim{}}
	objects, err := s.client.List(ctx, s.claimsPrefix(), "")
	if err != nil {
		return sourceLease{}, err
	}
	held := map[string]bool{}
	for _, object := range objects {
		body, current, readErr := s.client.Get(ctx, object.Key, s3MaxClaimBytes)
		if readErr != nil {
			name, etag, ok := s.parseClaimKey(object.Key)
			if ok {
				held[s.claimID(name, etag)] = true
			}
			continue
		}
		var claim s3Claim
		if json.Unmarshal(body, &claim) != nil || !safeName(claim.Name) || claim.ETag == "" {
			name, etag, ok := s.parseClaimKey(object.Key)
			if ok {
				held[s.claimID(name, etag)] = true
			}
			continue
		}
		owned := s3OwnedClaim{record: claim, key: object.Key, claimETag: current.ETag}
		if claim.Instance != start.Instance {
			held[s.claimID(claim.Name, claim.ETag)] = true
			continue
		}
		if start.ran(claim.Token, claim.Name) {
			// One that changed has lost its claim, so what is there now is free.
			if left := s.finishClaim(ctx, owned); left != nil && left.Why != "changed" {
				held[s.claimID(claim.Name, claim.ETag)] = true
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
	chainOf, err := s.chainNames()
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
		id := s.claimID(entry.Name, entry.Version)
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

// chainNames gives the chain of a prompt by its name, as a start reads it. A
// name that does not fit the pattern is a chain of its own.
func (s *s3Source) chainNames() (func(string) string, error) {
	if s.s == nil {
		return func(name string) string { return "file " + name }, nil
	}
	pattern, err := regexp.Compile(s.s.str("chains", "pattern"))
	if err != nil {
		return nil, fmt.Errorf("chains.pattern: %w", err)
	}
	return func(name string) string {
		if item := parsePrompt(pattern, name, nil); !item.Ignored {
			return "chain " + item.Chain
		}
		return "file " + name
	}, nil
}

// takeClaim creates the claim of one entry. taken is false when another start
// holds it. A claim of this start is there already when its reply was lost.
// served is the server's time at which the claim was there.
func (s *s3Source) takeClaim(ctx context.Context, lease sourceLease, entry sourceEntry, files []s3TakenFile) (owned s3OwnedClaim, served time.Time, taken bool, err error) {
	record := s3Claim{
		Instance: lease.Start.Instance, Token: lease.Start.Token, Name: entry.Name, ETag: entry.Version,
		LastModified: s3Modified(entry.Changed), At: time.Now().UTC(), Files: files,
	}
	body, err := json.Marshal(record)
	if err != nil {
		return s3OwnedClaim{}, time.Time{}, false, err
	}
	owned = s3OwnedClaim{record: record, key: s.claimKey(entry)}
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
	if json.Unmarshal(existingBody, &current) != nil || current.Instance != record.Instance || current.Token != record.Token {
		return s3OwnedClaim{}, time.Time{}, false, nil
	}
	owned.claimETag = existing.ETag
	return owned, existing.Served, true, nil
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
		claim, ours := state.claims[s.claimID(entry.Name, entry.Version)]
		if !ours {
			continue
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

func (s *s3Source) deleteClaim(ctx context.Context, claim s3OwnedClaim) error {
	err := s.client.Delete(ctx, claim.key, claim.claimETag)
	if s3Status(err) == http.StatusNotFound {
		return nil
	}
	return err
}

func (s *s3Source) parseClaimKey(key string) (string, string, bool) {
	rel := strings.TrimPrefix(key, s.claimsPrefix())
	at := strings.LastIndex(rel, "@")
	if rel == key || at <= 0 || at == len(rel)-1 {
		return "", "", false
	}
	return rel[:at], rel[at+1:], true
}
