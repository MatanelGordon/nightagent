package main

import (
	"context"
	"errors"
	"path/filepath"
)

// stageQueueCandidates makes the prompt-and-files copies used by a queue
// commit or a direct run. The caller removes every returned folder.
func stageQueueCandidates(ctx context.Context, s *settings, candidates []queueCandidate, build *queueBuild, dry bool) (map[string]string, error) {
	staged := map[string]string{}
	for i, entry := range build.entries {
		candidate := candidates[i]
		var manifest *filesManifest
		var err error
		if candidate.files != nil {
			staged[entry.ID], manifest, err = queueStageSource(ctx, s, candidate, dry)
			if err != nil {
				removeQueueAPIStages(s, staged)
				var issue *filesError
				if errors.As(err, &issue) {
					return nil, invalidFiles(entry.File, entry.Source, err)
				}
				return nil, queueSourceError(waitingSourceError(ctx, err))
			}
			if dry {
				delete(staged, entry.ID)
			}
		} else {
			path := ""
			switch {
			case entry.From == "source":
				path = filepath.Join(s.folder("inbox"), filesFolder(entry.File))
			case entry.From == "upload":
				path = candidate.uploadFiles
			case candidate.historyFiles:
				path, err = archivedFilesDir(s, entry.RerunOf.Run, entry.RerunOf.Step)
			}
			if err == nil && dry {
				if path != "" {
					manifest, err = filesManifestAt(path, limitsOf(s))
				}
			} else if err == nil {
				staged[entry.ID], manifest, err = queueStageFiles(s, candidate.raw, path, limitsOf(s))
			}
			if err == nil && candidate.historyFiles && manifest == nil {
				err = &filesError{Why: "unreadable", Path: entry.RerunOf.Step}
			}
			if err != nil {
				removeQueueAPIStages(s, staged)
				return nil, invalidFiles(entry.File, entry.Source, err)
			}
		}
		build.entries[i].Files = manifest
		for j := range build.next.Entries {
			if build.next.Entries[j].ID == entry.ID {
				build.next.Entries[j].Files = manifest
			}
		}
	}
	queueFilesStaged()
	return staged, nil
}

// queueCandidatesKept checks under e.mu that the waiting inputs still belong
// to the same source, still have the staged bytes and files, and were not just
// taken by another run.
func (e *engine) queueCandidatesKept(s *settings, candidates []queueCandidate, entries []queueEntry, ran func(string, string, string) bool) error {
	if err := waitingSourcesKept(s.folder("inbox"), candidates, entries, limitsOf(s)); err != nil {
		return err
	}
	for _, candidate := range candidates {
		if err := e.queueSourceKept(candidate.files); err != nil {
			return err
		}
		if candidate.from == "source" && ran(candidate.source, candidate.file, digest(candidate.raw)) {
			return errJustRan
		}
	}
	return nil
}
