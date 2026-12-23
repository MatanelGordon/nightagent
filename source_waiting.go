package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

type waitingFile struct {
	Name       string         `json:"name"`
	Bytes      int64          `json:"bytes"`
	Modified   time.Time      `json:"modified"`
	Title      string         `json:"title"`
	Issue      string         `json:"issue"`
	Queued     bool           `json:"queued"`
	Files      map[string]any `json:"files,omitempty"`
	FilesIssue string         `json:"files_issue,omitempty"`
	parsed     prompt
}

func canonicalWaitingSource(id string) string {
	if id == "" || id == defaultSourceID {
		return ""
	}
	return id
}

func (e *engine) waitingSource(id string) (*settings, source, error) {
	canonical := canonicalWaitingSource(id)
	lookup := canonical
	if lookup == "" {
		lookup = defaultSourceID
	}
	e.mu.Lock()
	s := e.s
	e.mu.Unlock()
	src, ok := e.sourceNamed(lookup)
	if !ok {
		return s, nil, fmt.Errorf("%w: %q", errSourceGone, id)
	}
	return s, src, nil
}

// waitingFiles lists the Markdown prompts that scheduling can copy from a
// source. Source I/O is bounded and happens without engine.mu.
func (e *engine) waitingFiles(ctx context.Context, sourceID string) ([]waitingFile, error) {
	s, src, err := e.waitingSource(sourceID)
	if err != nil {
		return nil, err
	}
	config := src.Config()
	ctx, cancel := sourceTimeout(ctx, config.Timeout)
	defer cancel()
	entries, err := src.List(ctx)
	if err != nil {
		return nil, waitingSourceError(ctx, err)
	}
	e.mu.Lock()
	q := cloneQueue(e.queue)
	e.mu.Unlock()
	pattern := regexp.MustCompile(s.str("chains", "pattern"))
	items := make([]waitingFile, 0, len(entries))
	for _, entry := range entries {
		if !safeName(entry.Name) || !strings.HasSuffix(strings.ToLower(entry.Name), ".md") {
			continue
		}
		item := waitingFile{Name: entry.Name, Bytes: entry.Size, Modified: entry.Changed}
		raw, current, readErr := src.Read(ctx, entry)
		if readErr != nil {
			item.Issue = oneLine(readErr.Error())
			items = append(items, item)
			continue
		}
		item.Bytes, item.Modified = current.Size, current.Changed
		item.Title = promptTitle(raw)
		if config.ScheduleByName {
			item.parsed = parsePrompt(pattern, entry.Name, raw)
		} else {
			item.parsed = parsePrompt(snapshotPattern, "0"+entry.Name, raw)
		}
		item.Issue = item.parsed.Issue
		canonical := canonicalWaitingSource(sourceID)
		for _, queued := range q.Entries {
			if canonicalWaitingSource(queued.Source) == canonical && queued.File == entry.Name && queued.Digest == digest(raw) {
				item.Queued = true
			}
		}
		if src.HasFiles(entry.Name) {
			files, filesErr := src.ListFiles(ctx, entry.Name)
			if filesErr != nil {
				item.FilesIssue = oneLine(filesErr.Error())
			} else if len(files) > 0 {
				var bytes int64
				for _, file := range files {
					bytes += file.Bytes
				}
				item.Files = map[string]any{"count": len(files), "bytes": bytes}
			}
		}
		items = append(items, item)
	}
	if config.ScheduleByName {
		groups := map[string][]int{}
		for i, item := range items {
			if !item.parsed.Ignored {
				key := fmt.Sprintf("%s/%d", item.parsed.Chain, item.parsed.Order)
				groups[key] = append(groups[key], i)
			}
		}
		for _, indexes := range groups {
			if len(indexes) > 1 {
				for _, i := range indexes {
					items[i].Issue = fmt.Sprintf("Duplicate step %d in chain %s", items[i].parsed.Order, items[i].parsed.Chain)
				}
			}
		}
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Name < items[j].Name })
	return items, nil
}

// readWaiting returns one stable version selected from the source listing.
func (e *engine) readWaiting(ctx context.Context, sourceID, file string) ([]byte, sourceEntry, error) {
	// Keep the landed scheduling error contract for the implicit inbox. The
	// folder source uses the same bytes, but this path also distinguishes links,
	// folders, pipes, oversized files and an in-place editor exactly as before.
	if canonicalWaitingSource(sourceID) == "" {
		raw, info, err := e.readWaitingPrompt("", file)
		if err != nil {
			return nil, sourceEntry{}, err
		}
		return raw, sourceEntry{Name: file, Version: folderVersion(info), Digest: digest(raw), Size: info.Size(), Changed: info.ModTime()}, nil
	}
	_, src, err := e.waitingSource(sourceID)
	if err != nil {
		return nil, sourceEntry{}, err
	}
	return readSourceWaiting(ctx, src, file)
}

// readSourceWaiting reads the prompt through the same immutable source value
// that will copy its files, so a settings reload cannot mix two source states.
func readSourceWaiting(ctx context.Context, src source, file string) ([]byte, sourceEntry, error) {
	ctx, cancel := sourceTimeout(ctx, src.Config().Timeout)
	defer cancel()
	entries, err := src.List(ctx)
	if err != nil {
		return nil, sourceEntry{}, waitingSourceError(ctx, err)
	}
	for _, entry := range entries {
		if entry.Name != file {
			continue
		}
		raw, current, err := src.Read(ctx, entry)
		if err != nil {
			return nil, sourceEntry{}, waitingSourceError(ctx, err)
		}
		return raw, current, nil
	}
	return nil, sourceEntry{}, fmt.Errorf("%w: %s", errPromptGone, file)
}

func sourceTimeout(ctx context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	return context.WithTimeout(ctx, timeout)
}

func waitingSourceError(ctx context.Context, err error) error {
	if err == nil || errors.Is(err, errPromptGone) || errors.Is(err, errSourceGone) {
		return err
	}
	if ctx.Err() != nil {
		return fmt.Errorf("%w: %v", errSourceUnavailable, ctx.Err())
	}
	return fmt.Errorf("%w: %v", errSourceUnavailable, err)
}

func queueStageSource(ctx context.Context, s *settings, candidate queueCandidate, dry bool) (string, *filesManifest, error) {
	ctx, cancel := sourceTimeout(ctx, candidate.files.Config().Timeout)
	defer cancel()
	if dry {
		staging, err := os.MkdirTemp(s.folder("results"), ".nightagent-source-files-*")
		if err != nil {
			return "", nil, err
		}
		defer func() { _ = os.RemoveAll(staging) }()
		manifest, err := candidate.files.CopyFiles(ctx, candidate.file, filepath.Join(staging, "files"), limitsOf(s))
		return "", manifest, err
	}
	staged, _, err := queueStageFiles(s, candidate.raw, "", limitsOf(s))
	if err != nil {
		return "", nil, err
	}
	keep := true
	defer func() {
		if !keep {
			_ = os.RemoveAll(staged)
		}
	}()
	manifest, err := candidate.files.CopyFiles(ctx, candidate.file, filepath.Join(staged, "files"), limitsOf(s))
	if err == nil && manifest != nil {
		err = syncFolder(staged)
	}
	if err != nil {
		keep = false
		return "", nil, err
	}
	return staged, manifest, nil
}

func queueSourceError(err error) error {
	switch {
	case errors.Is(err, errSourceGone):
		return newScheduleError(http.StatusConflict, "source_gone", "This source is no longer configured.")
	case errors.Is(err, errSourceUnavailable):
		issue := newScheduleError(http.StatusServiceUnavailable, "source_unavailable", "This source cannot be reached now.")
		issue.Retryable = true
		return issue
	case errors.Is(err, errPromptGone):
		return newScheduleError(http.StatusNotFound, "not_found", "This waiting file does not exist.")
	default:
		return err
	}
}
