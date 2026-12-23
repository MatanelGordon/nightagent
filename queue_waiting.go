package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// queueSourceRead is a test hook: scheduling has read its prompts and has not
// copied their files yet.
var queueSourceRead = func() {}

// waitingFolder is the files folder of a waiting prompt before scheduling
// copies it, nil when there is none.
func waitingFolder(path string) fs.FileInfo {
	info, err := os.Lstat(path)
	if err != nil {
		return nil
	}
	return info
}

// waitingSourcesKept checks under e.mu, just before the queue commit, that
// each scheduled waiting file is still the unchanged file that was read and
// that the files folder copied with it, if it had one, is still in place. A
// rename, delete or upload of a waiting prompt holds e.mu too, so the commit
// is on one side of it: otherwise the prompt is gone (404) or changed (400).
func waitingSourcesKept(inbox string, candidates []queueCandidate, folders []fs.FileInfo) error {
	for i, c := range candidates {
		if c.waiting == nil {
			continue
		}
		now, err := os.Lstat(filepath.Join(inbox, c.file))
		if errors.Is(err, fs.ErrNotExist) {
			return newScheduleError(http.StatusNotFound, "not_found", "This waiting file does not exist.")
		}
		same := err == nil && os.SameFile(c.waiting, now) && now.Size() == c.waiting.Size() && now.ModTime().Equal(c.waiting.ModTime())
		if same && folders[i] != nil {
			current, err := os.Lstat(filepath.Join(inbox, filesFolder(c.file)))
			same = err == nil && os.SameFile(folders[i], current)
		}
		if !same {
			return invalidRequest("The waiting file or its files changed while they were being scheduled. Try again.")
		}
	}
	return nil
}

func (e *engine) readWaitingPrompt(source, name string) ([]byte, fs.FileInfo, error) {
	if source != "" {
		return nil, nil, newScheduleError(http.StatusNotFound, "not_found", "This source does not exist.")
	}
	if err := queueNameError(name); err != nil {
		return nil, nil, err
	}
	e.mu.Lock()
	root := e.s.folder("inbox")
	e.mu.Unlock()
	path := filepath.Join(root, name)
	before, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, newScheduleError(http.StatusNotFound, "not_found", "This waiting file does not exist.")
	}
	if err != nil {
		return nil, nil, err
	}
	if !before.Mode().IsRegular() {
		return nil, nil, invalidRequest("The waiting file must be a regular file, not a link, folder, or pipe.")
	}
	if before.Size() > maxRequestBytes {
		return nil, before, newScheduleError(http.StatusRequestEntityTooLarge, "too_large", "The waiting prompt is over 8 MiB.")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, before, err
	}
	defer f.Close()
	after, err := f.Stat()
	if err != nil {
		return nil, before, err
	}
	if !after.Mode().IsRegular() || !os.SameFile(before, after) {
		return nil, before, invalidRequest("The waiting file changed while it was being read.")
	}
	raw, err := readWaitingFile(io.LimitReader(f, maxRequestBytes+1))
	if err != nil {
		return nil, before, err
	}
	if len(raw) > maxRequestBytes {
		return nil, before, newScheduleError(http.StatusRequestEntityTooLarge, "too_large", "The waiting prompt is over 8 MiB.")
	}
	// An editor that saves the file in place during the read can leave a mixture
	// of two versions, so the bytes count only when the file stayed as it was.
	done, err := f.Stat()
	if err != nil {
		return nil, before, err
	}
	if int64(len(raw)) != after.Size() || done.Size() != after.Size() || !done.ModTime().Equal(after.ModTime()) {
		return nil, before, invalidRequest("The waiting file changed while it was being read.")
	}
	return raw, after, nil
}

// readWaitingFile reads an open waiting file. Tests replace it.
var readWaitingFile = io.ReadAll

type queueWaitingView struct {
	Name     string    `json:"name"`
	Bytes    int64     `json:"bytes"`
	Modified time.Time `json:"modified"`
	Title    string    `json:"title"`
	Issue    string    `json:"issue"`
	Queued   bool      `json:"queued"`
	parsed   prompt
}

func (e *engine) queueWaiting(_ http.ResponseWriter, _ *http.Request, _ string) (any, int, error) {
	e.mu.Lock()
	q, s := cloneQueue(e.queue), e.s
	e.mu.Unlock()
	entries, err := os.ReadDir(s.folder("inbox"))
	if err != nil {
		return nil, 0, err
	}
	byName := s.flag("folders", "schedule_by_name")
	pattern := regexp.MustCompile(s.str("chains", "pattern"))
	items := make([]queueWaitingView, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		info, infoErr := entry.Info()
		if infoErr != nil || !safeName(name) || !strings.HasSuffix(strings.ToLower(name), ".md") || !info.Mode().IsRegular() {
			continue
		}
		item := queueWaitingView{Name: name, Bytes: info.Size(), Modified: info.ModTime()}
		raw, _, readErr := e.readWaitingPrompt("", name)
		if readErr != nil {
			item.Issue = oneLine(readErr.Error())
			items = append(items, item)
			continue
		}
		item.Title = promptTitle(raw)
		if byName {
			item.parsed = parsePrompt(pattern, name, raw)
		} else {
			item.parsed = parsePrompt(snapshotPattern, "0"+name, raw)
		}
		item.Issue = item.parsed.Issue
		for _, queued := range q.Entries {
			if queued.Source == "" && queued.File == name && queued.Digest == digest(raw) {
				item.Queued = true
			}
		}
		items = append(items, item)
	}
	if byName {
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
	return map[string]any{"source": "", "by_name": byName, "items": items}, 0, nil
}
