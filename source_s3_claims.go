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
}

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
		body, current, readErr := s.client.Get(ctx, object.Key, 64<<10)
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

// Claim takes the entries in their order, which is the same for every
// NightAgent: by chain, and by step within it. After the first step of a chain
// that is lost it asks for no later one. So of two that start together, the one
// that gets the first step gets the whole chain. If each took a part, both would
// give their part back, and the chain could wait like that every night.
func (s *s3Source) Claim(ctx context.Context, lease sourceLease, entries []sourceEntry) ([]sourceEntry, error) {
	state, ok := lease.state.(*s3LeaseState)
	if !ok || state == nil {
		return nil, errors.New("invalid S3 source lease")
	}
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
		claim, taken, err := s.takeClaim(ctx, lease, entry)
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
		present, err := s.claimedPresent(ctx, claim)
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
func (s *s3Source) takeClaim(ctx context.Context, lease sourceLease, entry sourceEntry) (owned s3OwnedClaim, taken bool, err error) {
	record := s3Claim{
		Instance: lease.Start.Instance, Token: lease.Start.Token, Name: entry.Name, ETag: entry.Version,
		LastModified: s3Modified(entry.Changed), At: time.Now().UTC(),
	}
	body, err := json.Marshal(record)
	if err != nil {
		return s3OwnedClaim{}, false, err
	}
	owned = s3OwnedClaim{record: record, key: s.claimKey(entry)}
	created, err := s.client.Put(ctx, owned.key, body, s3PutOptions{IfNoneMatch: true, ContentType: "application/json"})
	if s3Status(err) != http.StatusPreconditionFailed {
		owned.claimETag = created.ETag
		return owned, err == nil, err
	}
	existingBody, existing, err := s.client.Get(ctx, owned.key, 64<<10)
	if s3Status(err) == http.StatusNotFound {
		return s3OwnedClaim{}, false, nil // its holder has just finished
	}
	if err != nil {
		return s3OwnedClaim{}, false, err
	}
	var current s3Claim
	if json.Unmarshal(existingBody, &current) != nil || current.Instance != record.Instance || current.Token != record.Token {
		return s3OwnedClaim{}, false, nil
	}
	owned.claimETag = existing.ETag
	return owned, true, nil
}

// claimedPresent looks at the prompt again once its claim is held. Another
// NightAgent may have run and removed it after this start read it, and then its
// claim is gone too, so the claim alone does not say that the prompt is free.
func (s *s3Source) claimedPresent(ctx context.Context, claim s3OwnedClaim) (bool, error) {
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

func (s *s3Source) finishClaim(ctx context.Context, claim s3OwnedClaim) *sourceLeft {
	name := claim.record.Name
	promptKey := s.inbox + name
	object, err := s.client.Head(ctx, promptKey)
	if err != nil && s3Status(err) != http.StatusNotFound {
		return &sourceLeft{Name: name, Why: "unreachable", Err: err}
	}
	if err == nil && !claim.record.names(object) {
		if deleteErr := s.deleteClaim(ctx, claim); deleteErr != nil {
			return &sourceLeft{Name: name, Why: "claim_kept", Err: deleteErr}
		}
		return &sourceLeft{Name: name, Why: "changed", Err: errors.New("the prompt changed after the run took it")}
	}
	if err == nil {
		err = s.client.Delete(ctx, promptKey, claim.record.ETag)
		if s3Status(err) == http.StatusPreconditionFailed {
			if deleteErr := s.deleteClaim(ctx, claim); deleteErr != nil {
				return &sourceLeft{Name: name, Why: "claim_kept", Err: deleteErr}
			}
			return &sourceLeft{Name: name, Why: "changed", Err: errors.New("the prompt changed after the run took it")}
		}
		if s3Status(err) == http.StatusNotFound {
			err = nil
		}
		if err != nil {
			return &sourceLeft{Name: name, Why: "not_removed", Err: err}
		}
	}
	if err := s.removeOwnFiles(ctx, name); err != nil {
		return &sourceLeft{Name: name, Why: "not_removed", Err: err}
	}
	if err := s.deleteClaim(ctx, claim); err != nil {
		return &sourceLeft{Name: name, Why: "claim_kept", Err: err}
	}
	return nil
}

// removeOwnFiles removes the files of a taken prompt. A folder that another
// waiting prompt maps to as well stays with it, as filesSharer says.
func (s *s3Source) removeOwnFiles(ctx context.Context, name string) error {
	files, err := s.client.List(ctx, s.filesPrefix(name), "")
	if err != nil || len(files) == 0 {
		return err
	}
	waiting, err := s.client.List(ctx, s.inbox, "/")
	if err != nil {
		return err
	}
	for _, object := range waiting {
		other := strings.TrimPrefix(object.Key, s.inbox)
		if other != name && safeName(other) && filesFolder(other) == filesFolder(name) {
			return nil
		}
	}
	return s.removeFiles(ctx, name)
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
