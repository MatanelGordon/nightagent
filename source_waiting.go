package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

type waitingFile struct {
	Name       string         `json:"name"`
	Bytes      int64          `json:"bytes"`
	Modified   time.Time      `json:"modified"`
	Title      string         `json:"title"`
	Issue      string         `json:"issue"`
	Queued     bool           `json:"queued"`
	Runs       bool           `json:"runs"` // a start takes this file by its name
	Blocked    bool           `json:"blocked,omitempty"`
	Files      map[string]any `json:"files,omitempty"`
	FilesIssue string         `json:"files_issue,omitempty"`
	parsed     prompt
	left       bool // a run had its text: a start removes it and does not run it
}

type sourceListingCacheKey struct {
	engine *engine
	id     string
}

type sourceListingCacheEntry struct {
	mu        sync.Mutex
	signature [sha256.Size]byte
	valid     bool
	items     []sourceEntry
	listedAt  time.Time
}

var sourceListingCache = struct {
	sync.Mutex
	items map[sourceListingCacheKey]*sourceListingCacheEntry
}{items: map[sourceListingCacheKey]*sourceListingCacheEntry{}}

var sourceListingNow = time.Now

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
	return s, &observedSource{source: src, engine: e}, nil
}

type observedSource struct {
	source
	engine *engine
}

func (s *observedSource) underlyingSource() source { return s.source }

func (s *observedSource) CopyFiles(ctx context.Context, name, to string, limits filesLimits) (*filesManifest, error) {
	started := sourceUseNow()
	manifest, err := s.source.CopyFiles(ctx, name, to, limits)
	if sourceUseCounts(err) {
		s.engine.recordSourceUse(s.source, started, err)
	}
	return manifest, err
}

func sourceUseCounts(err error) bool {
	if err == nil {
		return true
	}
	var files *filesError
	var wrong wrongInput
	return !errors.Is(err, context.Canceled) && !errors.Is(err, errPromptGone) && !errors.Is(err, errRefused) && !errors.Is(err, errSFTPBeingWritten) && !errors.As(err, &files) && !errors.As(err, &wrong)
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
	entries, _, err := e.listSourceEntries(ctx, sourceID, src, false)
	if err != nil {
		return nil, waitingSourceError(ctx, err)
	}
	e.mu.Lock()
	q, holds := cloneQueue(e.queue), e.sourceHolds()
	e.mu.Unlock()
	pattern := regexp.MustCompile(s.str("chains", "pattern"))
	items := make([]waitingFile, 0, len(entries))
	for _, entry := range entries {
		if !safeName(entry.Name) || !strings.HasSuffix(strings.ToLower(entry.Name), ".md") {
			continue
		}
		item := waitingFile{Name: entry.Name, Bytes: entry.Size, Modified: entry.Changed}
		raw, current, readErr := src.Read(ctx, entry)
		if errors.Is(readErr, errPromptGone) {
			continue // it went away after the listing: not a waiting file any more
		}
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
		item.Queued = q.holds(canonicalWaitingSource(sourceID), entry.Name, digest(raw))
		item.left = holds.leftByRun(canonicalWaitingSource(sourceID), current)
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
	runs := startsByName(s, config, entries)
	// Collection validates the whole available source before taking any step.
	for _, item := range items {
		if runs[item.Name] && (item.Issue != "" || !item.Queued && !item.left && item.FilesIssue != "") {
			runs = nil
			break
		}
	}
	for i := range items {
		item := &items[i]
		item.Runs = runs[item.Name] && !item.Queued && !item.left
		item.Blocked = config.ScheduleByName && !runs[item.Name] && pattern.MatchString(item.Name)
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

// listSourceEntries caches remote listings with a refresh_interval. A forced
// refresh bypasses that interval, but never causes more than one list in five
// seconds. The cache lock is independent of engine.mu.
func (e *engine) listSourceEntries(ctx context.Context, sourceID string, src source, refresh bool) ([]sourceEntry, time.Time, error) {
	config := src.Config()
	interval := sourceRefreshInterval(config)
	key := sourceListingCacheKey{engine: e, id: canonicalWaitingSource(sourceID)}
	sourceListingCache.Lock()
	entry := sourceListingCache.items[key]
	if entry == nil {
		entry = &sourceListingCacheEntry{}
		sourceListingCache.items[key] = entry
	}
	sourceListingCache.Unlock()

	signature := sourceListingSignature(config)
	now := sourceListingNow()
	entry.mu.Lock()
	defer entry.mu.Unlock()
	if entry.signature != signature {
		entry.signature = signature
		entry.valid = false
	}
	if interval > 0 && entry.valid {
		age := now.Sub(entry.listedAt)
		if !refresh && age < interval || refresh && age < 5*time.Second {
			return append([]sourceEntry(nil), entry.items...), entry.listedAt, nil
		}
	}
	started := sourceUseNow()
	items, err := src.List(ctx)
	if sourceUseCounts(err) {
		e.recordSourceUse(baseSource(src), started, err)
	}
	if err != nil {
		return nil, time.Time{}, err
	}
	entry.items = append(entry.items[:0], items...)
	entry.listedAt = now
	entry.valid = true
	return append([]sourceEntry(nil), items...), now, nil
}

func sourceRefreshInterval(config sourceConfig) time.Duration {
	kind, ok := sourceKindNamed(config.Kind)
	if !ok || !kind.Remote {
		return 0
	}
	switch value := config.Fields["refresh_interval"].(type) {
	case time.Duration:
		return value
	case string:
		interval, _ := time.ParseDuration(value)
		return interval
	default:
		return 0
	}
}

func sourceListingSignature(config sourceConfig) [sha256.Size]byte {
	b, _ := json.Marshal(config)
	return sha256.Sum256(b)
}

func invalidateSourceWaitingCache(e *engine, sourceID string) {
	key := sourceListingCacheKey{engine: e, id: canonicalWaitingSource(sourceID)}
	sourceListingCache.Lock()
	entry := sourceListingCache.items[key]
	sourceListingCache.Unlock()
	if entry != nil {
		entry.mu.Lock()
		entry.valid = false
		entry.mu.Unlock()
	}
}

func sourceWaitingCacheStatus(e *engine, sourceID string) (int, time.Time, bool) {
	key := sourceListingCacheKey{engine: e, id: canonicalWaitingSource(sourceID)}
	sourceListingCache.Lock()
	entry := sourceListingCache.items[key]
	sourceListingCache.Unlock()
	if entry == nil {
		return 0, time.Time{}, false
	}
	if !entry.mu.TryLock() {
		return 0, time.Time{}, false
	}
	defer entry.mu.Unlock()
	if !entry.valid {
		return 0, time.Time{}, false
	}
	return len(entry.items), entry.listedAt, true
}

// readWaiting returns one stable version selected from the source listing.
func (e *engine) readWaiting(ctx context.Context, sourceID, file string) ([]byte, sourceEntry, error) {
	// Keep the landed scheduling error contract for the implicit inbox. The
	// folder source uses the same bytes, but this path also distinguishes links,
	// folders, pipes, oversized files and an in-place editor exactly as before.
	if canonicalWaitingSource(sourceID) == "" {
		started := sourceUseNow()
		raw, info, err := e.readWaitingPrompt("", file)
		if src, ok := e.currentSources().byID[defaultSourceID]; ok && sourceUseCounts(err) {
			e.mu.Lock()
			s := e.s
			e.mu.Unlock()
			if err != nil || validSourcePrompt(s, src.Config(), file, raw) {
				e.recordSourceUse(src, started, err)
			}
		}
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
	started := sourceUseNow()
	ctx, cancel := sourceTimeout(ctx, src.Config().Timeout)
	defer cancel()
	entries, err := src.List(ctx)
	if err != nil {
		recordObservedRead(src, started, nil, file, err)
		return nil, sourceEntry{}, waitingSourceError(ctx, err)
	}
	for _, entry := range entries {
		if entry.Name != file {
			continue
		}
		raw, current, err := src.Read(ctx, entry)
		if err != nil {
			recordObservedRead(src, started, nil, file, err)
			return nil, sourceEntry{}, waitingSourceError(ctx, err)
		}
		recordObservedRead(src, started, raw, file, nil)
		return raw, current, nil
	}
	return nil, sourceEntry{}, fmt.Errorf("%w: %s", errPromptGone, file)
}

func recordObservedRead(src source, started time.Time, raw []byte, file string, err error) {
	observed, ok := src.(*observedSource)
	if !ok || !sourceUseCounts(err) {
		return
	}
	observed.engine.mu.Lock()
	s := observed.engine.s
	observed.engine.mu.Unlock()
	if err == nil && !validSourcePrompt(s, src.Config(), file, raw) {
		return
	}
	observed.engine.recordSourceUse(observed.source, started, err)
}

func validSourcePrompt(s *settings, config sourceConfig, file string, raw []byte) bool {
	pattern := snapshotPattern
	name := "0" + file
	if config.ScheduleByName {
		pattern = regexp.MustCompile(s.str("chains", "pattern"))
		name = file
	}
	prompt := parsePrompt(pattern, name, raw)
	return !prompt.Ignored && prompt.Issue == ""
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
	var folder *folderError
	if errors.As(err, &folder) {
		return fmt.Errorf("%w: %w", errSourceUnavailable, err)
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
		return sourceUnavailable(err)
	case errors.Is(err, errPromptGone):
		return newScheduleError(http.StatusNotFound, "not_found", "This waiting file does not exist.")
	default:
		return err
	}
}
