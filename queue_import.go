package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"time"
)

const maxImportedLeft = 20

func (e *engine) queueImportOnce(now time.Time) {
	marker := filepath.Join(queueDir(e.s), "imported")
	if _, err := os.Stat(marker); err == nil || !errors.Is(err, os.ErrNotExist) || e.queueFault != nil {
		return
	}
	if len(e.runs) > 0 {
		if _, _, err := e.queueImport(context.Background(), "", "upgrade", false, now); err != nil {
			return
		}
	}
	_ = atomic(marker, []byte(now.UTC().Format(time.RFC3339)), 0600)
}

// queueImport copies the waiting prompts of a source into the queue. The caller
// does not hold e.mu: a remote source is read and copied within ctx.
func (e *engine) queueImport(ctx context.Context, sourceID, from string, requireRun bool, now time.Time) (added []queueEntry, left []string, err error) {
	why := "api"
	if from == "upgrade" {
		why = "upgrade"
	}
	sourceID = canonicalWaitingSource(sourceID)
	ran, end := e.scheduleWaiting()
	defer end()
	e.mu.Lock()
	s := e.s
	err = e.checkQueueRun(requireRun)
	e.mu.Unlock()
	if err != nil {
		return nil, nil, err
	}
	var items []prompt
	var read map[string]fs.FileInfo
	var src source
	changed := map[string]time.Time{}
	if sourceID == "" {
		// An upgrade takes what a start by name ran before. Anyone else is
		// refused as for one waiting file while the Inbox is switched off.
		if why == "api" {
			_, _, err = e.waitingSource("")
		}
		if err != nil {
			return nil, nil, queueSourceError(err)
		}
		items, read, err = e.scanWaitingPrompts(s)
		for name, info := range read {
			changed[name] = info.ModTime()
		}
	} else {
		_, src, err = e.waitingSource(sourceID)
		if err == nil {
			items, err = scanSourcePrompts(ctx, s, timedSource{src, changed})
		}
		if err != nil {
			return nil, nil, queueSourceError(waitingSourceError(ctx, err))
		}
	}
	if err != nil {
		return nil, nil, err
	}
	queueSourceRead()
	badChains := map[string]bool{}
	for _, item := range items {
		// By name runs a longer name than the queue keeps, so such a file stays waiting.
		if !item.Ignored && (item.Issue != "" || !validQueueName(item.Name)) {
			badChains[item.Chain] = true
		}
	}
	var runnable []prompt
	for _, item := range items {
		if item.Ignored {
			continue
		}
		item.Source, item.File = sourceID, item.Name
		if badChains[item.Chain] {
			left = append(left, item.Name)
			continue
		}
		runnable = append(runnable, item)
	}
	if why == "api" && len(left) > 0 {
		issue := newScheduleError(http.StatusUnprocessableEntity, "invalid_prompt", "One or more waiting prompts cannot run, so nothing was imported.")
		issue.Fields = map[string]string{}
		for _, name := range left {
			issue.Fields[name] = "This prompt or another prompt in its chain has an issue."
		}
		for _, item := range items {
			if !item.Ignored && item.Issue != "" {
				issue.Fields[item.Name] = item.Issue
			}
		}
		return nil, left, issue
	}
	options := make([]overrides, len(runnable))
	for i, item := range runnable {
		options[i] = item.Options
	}
	e.mu.Lock()
	usable := e.projectsUsable(options...)
	e.mu.Unlock()

	for {
		e.mu.Lock()
		if e.queueFault != nil {
			err := e.queueFault
			e.mu.Unlock()
			return nil, left, err
		}
		revision, holds := e.queue.Revision, e.sourceHolds()
		var pending []prompt
		for _, item := range runnable {
			sum := digest(item.Raw)
			// The text of an original that a run left has run: a copy would run it again.
			if !e.queue.holds(sourceID, item.File, sum) && !holds.leftByRun(sourceID, sourceEntry{Name: item.File, Digest: sum, Changed: changed[item.File]}) {
				pending = append(pending, item)
			}
		}
		next, entries, err := queueFromNames(e.queue, pending, from)
		if err != nil {
			e.mu.Unlock()
			if why != "upgrade" {
				return nil, left, err
			}
			// An upgrade imports all or nothing. What does not fit stays waiting, and
			// scheduling by name, which an upgrade keeps on, still runs it.
			for _, item := range pending {
				left = append(left, item.Name)
			}
			noteImported(why, nil, left, "No waiting prompts were imported, because the chain cannot take them all: "+err.Error())
			return nil, left, nil
		}
		for i := range entries {
			entries[i].Added = now.UTC()
			for j := range next.Entries {
				if next.Entries[j].ID == entries[i].ID {
					next.Entries[j].Added = entries[i].Added
				}
			}
		}
		if len(entries) == 0 {
			err = e.checkQueueRun(requireRun)
			e.mu.Unlock()
			return nil, left, err
		}
		e.mu.Unlock()
		staged := map[string]string{}
		for i, entry := range entries {
			var manifest *filesManifest
			if src == nil {
				staged[entry.ID], manifest, err = queueStageFiles(s, pending[i].Raw, pending[i].FilesDir, limitsOf(s))
			} else {
				candidate := queueCandidate{raw: pending[i].Raw, file: pending[i].File, files: src}
				staged[entry.ID], manifest, err = queueStageSource(ctx, s, candidate, false)
			}
			if err != nil {
				for _, path := range staged {
					_ = os.RemoveAll(path)
				}
				var issue *filesError
				if errors.As(err, &issue) {
					return nil, left, invalidFiles(entry.Name, entry.Source, err)
				}
				return nil, left, queueSourceError(waitingSourceError(ctx, err))
			}
			entries[i].Files = manifest
			for j := range next.Entries {
				if next.Entries[j].ID == entry.ID {
					next.Entries[j].Files = manifest
				}
			}
		}
		queueFilesStaged()
		e.mu.Lock()
		if e.queue.Revision != revision {
			e.mu.Unlock()
			for _, path := range staged {
				_ = os.RemoveAll(path)
			}
			continue
		}
		// As for scheduling one waiting file: the prompts and files that were
		// copied must still be the ones in the inbox when the import commits.
		sources := make([]queueCandidate, len(pending))
		for i, item := range pending {
			sources[i] = queueCandidate{file: item.File, waiting: read[item.Name]}
		}
		if src == nil {
			err = waitingSourcesKept(s.folder("inbox"), sources, entries, limitsOf(s))
		} else {
			err = e.queueSourceKept(src)
		}
		for i := 0; err == nil && i < len(pending); i++ {
			if ran(sourceID, pending[i].File, digest(pending[i].Raw)) {
				err = errJustRan
			}
		}
		if err != nil {
			e.mu.Unlock()
			for _, path := range staged {
				_ = os.RemoveAll(path)
			}
			return nil, left, err
		}
		if err = e.checkQueueRun(requireRun); err == nil {
			err = e.projectsGone(usable)
		}
		if err == nil {
			err = e.queueCommit(next, staged)
		}
		e.mu.Unlock()
		if err != nil {
			for _, path := range staged {
				_ = os.RemoveAll(path)
			}
			return nil, left, err
		}
		noteImported(why, entries, left, "")
		return entries, left, nil
	}
}

// timedSource notes the time of each prompt as it was read, which a prompt does
// not keep.
type timedSource struct {
	source
	changed map[string]time.Time
}

func (t timedSource) Read(ctx context.Context, entry sourceEntry) ([]byte, sourceEntry, error) {
	raw, current, err := t.source.Read(ctx, entry)
	if err == nil {
		t.changed[entry.Name] = current.Changed
	}
	return raw, current, err
}

func scanSourcePrompts(ctx context.Context, s *settings, src source) ([]prompt, error) {
	ctx, cancel := sourceTimeout(ctx, src.Config().Timeout)
	defer cancel()
	entries, err := src.List(ctx)
	if err != nil {
		return nil, err
	}
	items, err := checkPrompts(s, entries, func(entry sourceEntry) ([]byte, error) {
		raw, _, err := src.Read(ctx, entry)
		return raw, err
	}, src)
	if err == nil {
		// A read that was cut off is no issue of its prompt.
		err = ctx.Err()
	}
	return items, err
}

// queueSourceKept checks under e.mu, just before the queue commit, that the
// source whose prompts were copied is still configured with this connection.
// Otherwise its removal has not detached them, and a new source with its ID
// would get their answers. A nil src is the inbox or no source.
func (e *engine) queueSourceKept(src source) error {
	if src == nil {
		return nil
	}
	before := src.Config()
	if current, ok := e.sourceNamed(before.ID); ok {
		if now := current.Config(); now.Kind == before.Kind && reflect.DeepEqual(now.Fields, before.Fields) {
			return nil
		}
	}
	return queueSourceError(errSourceGone)
}

// detachUnknownSources marks new entries from the history whose source is no
// longer configured, so that a later source with its ID does not get their
// answers. A source that is switched off is still known. The caller holds e.mu.
func (e *engine) detachUnknownSources(build queueBuild) {
	known := e.currentSources().byID
	for i := range build.entries {
		entry := &build.entries[i]
		if canonicalWaitingSource(entry.Source) == "" || known[entry.Source] != nil {
			continue
		}
		entry.Detached = true
		for j := range build.next.Entries {
			if build.next.Entries[j].ID == entry.ID {
				build.next.Entries[j].Detached = true
			}
		}
	}
}

// scanWaitingPrompts scans the inbox for an import. It reads each file as a
// waiting file is read for scheduling: at most 8 MiB, and only while the file
// stays as it was, so an edit during the import is never copied half done. A
// file that cannot be read so is an issue of its chain. read has each file
// that was read as it was then.
func (e *engine) scanWaitingPrompts(s *settings) (items []prompt, read map[string]fs.FileInfo, err error) {
	unreadable, read := map[string]string{}, map[string]fs.FileInfo{}
	items, err = scanPromptsWith(s, s.folder("inbox"), func(name string) ([]byte, error) {
		raw, info, err := e.readWaitingPrompt("", name)
		if err != nil {
			unreadable[name] = oneLine(err.Error())
		} else {
			read[name] = info
		}
		return raw, nil
	})
	for i := range items {
		if issue := unreadable[items[i].Name]; issue != "" {
			items[i].Issue = issue
		}
		// Probe even non-directories: a link or special file refuses import.
		items[i].FilesDir = filepath.Join(s.folder("inbox"), filesFolder(items[i].Name))
	}
	return items, read, err
}

// noteImported records queue.imported. An empty message says how many were imported.
func noteImported(why string, added []queueEntry, left []string, message string) {
	chains := map[string]bool{}
	for _, entry := range added {
		chains[entry.Chain] = true
	}
	data := fields{"why": why, "entries": len(added), "chains": len(chains)}
	if len(left) > 0 {
		data["left"] = slices.Clone(left[:min(len(left), maxImportedLeft)])
	}
	if message == "" {
		message = fmt.Sprintf("%d waiting prompts were added to the chain, in %d lines", len(added), len(chains))
	}
	events.emit(queueImported, where{}, message, data)
}

func (e *engine) queueImportAPI(w http.ResponseWriter, r *http.Request, _ string) (any, int, error) {
	var input struct {
		Source     string `json:"source"`
		RequireRun bool   `json:"require_run"`
	}
	if err := readScheduleBody(w, r, &input); err != nil {
		return nil, 0, err
	}
	added, _, err := e.queueImport(r.Context(), input.Source, "import", input.RequireRun, time.Now())
	if err != nil {
		return nil, 0, err
	}
	e.mu.Lock()
	q, s := cloneQueue(e.queue), e.s
	e.mu.Unlock()
	views := make([]queueEntryView, 0, len(added))
	for _, entry := range added {
		view, _ := e.queueEntryViewOf(s, q, entry.ID)
		views = append(views, view)
	}
	queueSetTag(w, q)
	return map[string]any{"entries": views, "queue": e.queueView(s, q)}, 0, nil
}

// queueFromNames is q with items added as by-name chains, or the error of the
// first that does not fit, such as queue_full.
func queueFromNames(q *queueState, items []prompt, from string) (*queueState, []queueEntry, error) {
	next := cloneQueue(q)
	usedNames, usedChains := map[string]bool{}, map[string]bool{}
	for _, entry := range next.Entries {
		usedNames[foldedName(entry.Name)], usedChains[entry.Chain] = true, true
	}
	chains, previous := map[string]string{}, map[string]string{}
	var added []queueEntry
	for _, item := range items {
		chain, ok := chains[item.Chain]
		if !ok {
			chain = item.Chain
			if chain == "default" || usedChains[chain] {
				chain = queueNewChain(&queueState{Chains: mapKeysInOrder(usedChains)})
			}
			chains[item.Chain], usedChains[chain] = chain, true
		}
		name := freePromptName(item.Name, usedNames)
		usedNames[foldedName(name)] = true
		entry := queueEntry{
			ID: newQueueEntryID(next), Name: name, Chain: chain, Title: promptTitle(item.Raw),
			Digest: digest(item.Raw), Bytes: int64(len(item.Raw)), Added: time.Now().UTC(),
			From: from, Source: item.Source, File: item.File, RerunOf: item.RerunOf,
			RequiresSuccess: from == "upgrade" || item.RequiresSuccess,
		}
		if parent := previous[item.Chain]; parent != "" {
			entry.After = []string{parent}
		}
		var err error
		next, err = queueWith(next, entry)
		if err != nil {
			return nil, nil, err
		}
		previous[item.Chain] = entry.ID
		added = append(added, entry)
	}
	return next, added, nil
}

func newQueueEntryID(q *queueState) string {
	used := map[string]bool{}
	for _, entry := range q.Entries {
		used[entry.ID] = true
	}
	for {
		id := newQueueRevision()
		if !used[id] {
			return id
		}
	}
}
