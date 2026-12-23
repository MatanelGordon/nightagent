package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
)

type s3Claim struct {
	Instance string    `json:"instance"`
	Token    string    `json:"token"`
	Name     string    `json:"name"`
	ETag     string    `json:"etag"`
	At       time.Time `json:"at"`
}

type s3OwnedClaim struct {
	record     s3Claim
	key        string
	claimETag  string
	promptETag string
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
		owned := s3OwnedClaim{record: claim, key: object.Key, claimETag: current.ETag, promptETag: claim.ETag}
		if claim.Instance != start.Instance {
			held[s.claimID(claim.Name, claim.ETag)] = true
			continue
		}
		if start.Committed[claim.Token] {
			if left := s.finishClaim(ctx, owned); left != nil {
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

func (s *s3Source) Claim(ctx context.Context, lease sourceLease, entries []sourceEntry) ([]sourceEntry, error) {
	state, ok := lease.state.(*s3LeaseState)
	if !ok || state == nil {
		return nil, errors.New("invalid S3 source lease")
	}
	var lost []sourceEntry
	for _, entry := range entries {
		claim := s3Claim{Instance: lease.Start.Instance, Token: lease.Start.Token, Name: entry.Name, ETag: entry.Version, At: time.Now().UTC()}
		body, err := json.Marshal(claim)
		if err != nil {
			return lost, err
		}
		key := s.claimKey(entry)
		created, err := s.client.Put(ctx, key, body, s3PutOptions{IfNoneMatch: true, ContentType: "application/json"})
		if s3Status(err) == http.StatusPreconditionFailed {
			existingBody, existing, readErr := s.client.Get(ctx, key, 64<<10)
			if readErr != nil {
				return lost, readErr
			}
			var existingClaim s3Claim
			if json.Unmarshal(existingBody, &existingClaim) == nil && existingClaim.Instance == claim.Instance && existingClaim.Token == claim.Token {
				state.claims[s.claimID(entry.Name, entry.Version)] = s3OwnedClaim{record: claim, key: key, claimETag: existing.ETag, promptETag: entry.Version}
				continue
			}
			lost = append(lost, entry)
			continue
		}
		if err != nil {
			return lost, err
		}
		state.claims[s.claimID(entry.Name, entry.Version)] = s3OwnedClaim{record: claim, key: key, claimETag: created.ETag, promptETag: entry.Version}
	}
	return lost, nil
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
	if err == nil && object.ETag != claim.promptETag {
		if deleteErr := s.deleteClaim(ctx, claim); deleteErr != nil {
			return &sourceLeft{Name: name, Why: "claim_kept", Err: deleteErr}
		}
		return &sourceLeft{Name: name, Why: "changed", Err: errors.New("the prompt changed after the run took it")}
	}
	if err == nil {
		err = s.client.Delete(ctx, promptKey, claim.promptETag)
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
	if err := s.removeFiles(ctx, name); err != nil {
		return &sourceLeft{Name: name, Why: "not_removed", Err: err}
	}
	if err := s.deleteClaim(ctx, claim); err != nil {
		return &sourceLeft{Name: name, Why: "claim_kept", Err: err}
	}
	return nil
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
