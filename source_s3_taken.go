package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path"
	"strings"
	"time"
)

// s3TakenFile is one file of a prompt, as the run took it.
type s3TakenFile struct {
	Path         string    `json:"path"`
	ETag         string    `json:"etag"`
	LastModified time.Time `json:"last_modified"`
}

func (f s3TakenFile) names(object s3Object) bool {
	return object.ETag == f.ETag && s3Modified(object.Changed).Equal(s3Modified(f.LastModified))
}

// takenFiles is never nil: no objects are no files.
func (s *s3Source) takenFiles(name string, objects []s3Object) []s3TakenFile {
	files := make([]s3TakenFile, 0, len(objects))
	for _, object := range objects {
		files = append(files, s3TakenFile{
			Path: strings.TrimPrefix(object.Key, s.filesPrefix(name)), ETag: object.ETag, LastModified: s3Modified(object.Changed),
		})
	}
	return files
}

// claimCollected claims the prompts of a start. Their files are copied after
// that, so a claim begins without a list of them. The original of a queued copy
// is only taken out of the inbox, and its claim lists the files of the copy from
// the beginning: an empty list when it has none.
func (s *s3Source) claimCollected(ctx context.Context, lease sourceLease, entries []sourceEntry) ([]sourceEntry, error) {
	return s.claim(ctx, lease, entries, func(entry sourceEntry) ([]s3TakenFile, error) {
		if entry.Files == nil {
			if entry.Copied {
				return []s3TakenFile{}, nil
			}
			return nil, nil
		}
		if entry.Files.Count == 0 {
			return []s3TakenFile{}, nil // The copy has no files. Limit 0 means no limit, so nothing is read.
		}
		// The copy decides, not the limit of today, which may be lower than its files.
		// What is over the copy is not its files, and is not downloaded.
		have := filesLimits{MaxCount: entry.Files.Count, MaxBytes: max(1, entry.Files.Bytes)}
		current, err := s.readFiles(ctx, entry.Name, have, func(string, []byte) error { return nil })
		var refused *filesError
		if err != nil && !errors.As(err, &refused) {
			return nil, err
		}
		if err != nil || !sameFilesManifest(entry.Files, current) {
			return []s3TakenFile{}, nil // Other files than the copy has, so they are not ours.
		}
		return s.takenFiles(entry.Name, current.objects), nil
	})
}

// refreshCollected writes into the claims which files the start has copied.
// After a crash that is the only record of them.
func (s *s3Source) refreshCollected(ctx context.Context, lease sourceLease, entries []sourceEntry) error {
	state, ok := lease.state.(*s3LeaseState)
	if !ok || state == nil {
		return errors.New("invalid S3 source lease")
	}
	for _, entry := range entries {
		id := s.entryID(entry)
		claim, ours := state.claims[id]
		if !ours || entry.Copied {
			// The files of a queued copy are in its claim already. When they changed,
			// another NightAgent can have the prompt by now, with a claim of its own.
			continue
		}
		var objects []s3Object
		if entry.Files != nil {
			objects = entry.Files.objects
		}
		claim.record.Files = s.takenFiles(entry.Name, objects)
		err := s.writeClaim(ctx, &claim)
		state.claims[id] = claim
		if err != nil {
			return fmt.Errorf("record the files of %s: %w", entry.Name, err)
		}
	}
	return nil
}

// writeClaim writes a claim that is ours again. Nobody takes over a claim that
// lists no files yet, as long as its prompt is there. Without an answer it is
// not known which of the two claims is there, so its ETag is empty then.
func (s *s3Source) writeClaim(ctx context.Context, claim *s3OwnedClaim) error {
	body, err := json.Marshal(claim.record)
	if err != nil {
		return err
	}
	written, err := s.client.Put(ctx, claim.key, body, s3PutOptions{Repeat: true, ContentType: "application/json"})
	claim.claimETag = written.ETag
	return err
}

var (
	errS3PromptChanged = errors.New("the prompt changed after the run took it")
	errS3FilesChanged  = errors.New("the prompt's files changed after the run took them")
)

// finishClaim removes a prompt that ran, with the files that the run took. When
// the prompt or its files are not the ones of the run any more, all of it stays
// and runs next time, as in a folder source.
func (s *s3Source) finishClaim(ctx context.Context, claim s3OwnedClaim) *sourceLeft {
	name := claim.record.Name
	promptKey := s.inbox + name
	object, err := s.client.Head(ctx, promptKey)
	if err != nil && s3Status(err) != http.StatusNotFound {
		return &sourceLeft{Name: name, Why: "unreachable", Err: err}
	}
	if err == nil {
		if !claim.record.names(object) {
			return s.giveUpClaim(ctx, claim, errS3PromptChanged)
		}
		files, listErr := s.client.List(ctx, s.filesPrefix(name), "")
		if listErr != nil {
			return &sourceLeft{Name: name, Why: "unreachable", Err: listErr}
		}
		// After a rename the prompt has gone to its new name, whatever came to its
		// old files since.
		if claim.record.RenamedTo == "" && claim.record.Files != nil && !s.sameFiles(claim.record, files) {
			return s.giveUpClaim(ctx, claim, errS3FilesChanged)
		}
		err = s.client.Delete(ctx, promptKey, claim.record.ETag)
		if s3Status(err) == http.StatusPreconditionFailed {
			return s.giveUpClaim(ctx, claim, errS3PromptChanged)
		}
		if err != nil && s3Status(err) != http.StatusNotFound {
			return &sourceLeft{Name: name, Why: "not_removed", Err: err}
		}
	}
	kept, err := s.removeTakenFiles(ctx, claim.record)
	if err != nil {
		return &sourceLeft{Name: name, Why: "not_removed", Err: err}
	}
	if len(kept) > 0 {
		return s.giveUpClaim(ctx, claim, fmt.Errorf("the prompt was removed, but these files are not the ones the run took, so they stay: %s", strings.Join(kept, ", ")))
	}
	if err := s.deleteClaim(ctx, claim); err != nil {
		return &sourceLeft{Name: name, Why: "claim_kept", Err: err}
	}
	return nil
}

// giveUpClaim ends a claim whose prompt or files changed, for the reason why.
func (s *s3Source) giveUpClaim(ctx context.Context, claim s3OwnedClaim, why error) *sourceLeft {
	if err := s.deleteClaim(ctx, claim); err != nil {
		return &sourceLeft{Name: claim.record.Name, Why: "claim_kept", Err: err}
	}
	return &sourceLeft{Name: claim.record.Name, Why: "changed", Err: why}
}

func (s *s3Source) takenByPath(claim s3Claim) map[string]s3TakenFile {
	taken := make(map[string]s3TakenFile, len(claim.Files))
	for _, file := range claim.Files {
		taken[s.filesPrefix(claim.Name)+file.Path] = file
	}
	return taken
}

func (s *s3Source) sameFiles(claim s3Claim, objects []s3Object) bool {
	taken := s.takenByPath(claim)
	for _, object := range objects {
		if file, ok := taken[object.Key]; !ok || !file.names(object) {
			return false
		}
	}
	return len(objects) == len(taken)
}

// removeTakenFiles removes the files of a taken prompt that are still the ones
// the run took, and names the others. A folder that another waiting prompt maps
// to as well stays with it, as filesSharer says.
func (s *s3Source) removeTakenFiles(ctx context.Context, claim s3Claim) (kept []string, err error) {
	files, err := s.client.List(ctx, s.filesPrefix(claim.Name), "")
	if err != nil || len(files) == 0 {
		return nil, err
	}
	waiting, err := s.client.List(ctx, s.inbox, "/")
	if err != nil {
		return nil, err
	}
	for _, object := range waiting {
		other := strings.TrimPrefix(object.Key, s.inbox)
		if other != claim.Name && safeName(other) && filesFolder(other) == filesFolder(claim.Name) {
			return nil, nil
		}
	}
	taken := s.takenByPath(claim)
	for _, object := range files {
		file, ok := taken[object.Key]
		if ok && file.names(object) {
			err = s.client.Delete(ctx, object.Key, file.ETag)
			if err == nil || s3Status(err) == http.StatusNotFound {
				continue
			}
			if s3Status(err) != http.StatusPreconditionFailed {
				return kept, err
			}
		}
		kept = append(kept, path.Join(filesFolder(claim.Name), strings.TrimPrefix(object.Key, s.filesPrefix(claim.Name))))
	}
	return kept, nil
}
