package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
)

func (e *engine) queuePrompts() ([]prompt, error) {
	byID := map[string]queueEntry{}
	for _, entry := range e.queue.Entries {
		byID[entry.ID] = entry
	}
	numbers, lines := queueNumbers(e.queue), queueLines(e.queue)
	items := make([]prompt, 0, len(e.queue.Entries))
	for _, entry := range e.queue.Entries {
		path := filepath.Join(queueDir(e.s), entry.ID, "prompt.md")
		raw, tooLarge, err := readQueueAPIPrompt(e.s, entry)
		if err != nil {
			return nil, fmt.Errorf("read queued prompt %s: %w", path, err)
		}
		if tooLarge {
			return nil, fmt.Errorf("queued prompt %s does not match queue.json", path)
		}
		parsed := parsePrompt(snapshotPattern, "0"+entry.Name, raw)
		parsed.Name, parsed.Chain, parsed.Slug = entry.Name, entry.Chain, strings.TrimSuffix(entry.Name, filepath.Ext(entry.Name))
		parsed.Entry, parsed.Source, parsed.File, parsed.RerunOf = entry.ID, entry.Source, entry.File, entry.RerunOf
		parsed.AfterSteps, parsed.Number, parsed.Line = entry.AfterSteps, numbers[entry.ID], lines[entry.ID]
		parsed.RequiresSuccess = entry.RequiresSuccess
		if entry.Files != nil {
			manifest := *entry.Files
			parsed.Files = &manifest
			parsed.FilesDir, err = queuedFilesDir(e.s, entry)
			if err != nil {
				return nil, err
			}
		}
		for _, parent := range entry.After {
			parsed.After = append(parsed.After, byID[parent].Name)
		}
		items = append(items, parsed.withProject(entry.Project))
	}
	return items, nil
}

func byNamePrompts(items []prompt) []prompt {
	result := slices.Clone(items)
	previous := map[string]string{}
	for i := range result {
		result[i].After = nil
		if name := previous[result[i].Chain]; name != "" {
			result[i].After = []string{name}
		}
		previous[result[i].Chain] = result[i].Name
	}
	return result
}

func mergeQueuePrompts(queued, named []prompt) []prompt {
	usedNames, usedChains := map[string]bool{}, map[string]bool{}
	for _, item := range queued {
		usedNames[foldedName(item.Name)], usedChains[item.Chain] = true, true
	}
	chainMap := map[string]string{}
	for i := range named {
		item := &named[i]
		item.File = item.Name
		chain, decided := chainMap[item.Chain]
		if !decided {
			chain = item.Chain
			if usedChains[chain] {
				q := &queueState{Chains: mapKeysInOrder(usedChains)}
				chain = queueNewChain(q)
			}
			chainMap[item.Chain], usedChains[chain] = chain, true
		}
		item.Chain = chain
		item.Name = freePromptName(item.Name, usedNames)
		usedNames[foldedName(item.Name)] = true
	}
	named = byNamePrompts(named)
	return append(slices.Clone(queued), named...)
}

func mapKeysInOrder(values map[string]bool) []string {
	var result []string
	for chain := 'a'; chain <= 'z'; chain++ {
		if values[string(chain)] {
			result = append(result, string(chain))
		}
	}
	for name := range values {
		if len(name) != 1 || name[0] < 'a' || name[0] > 'z' {
			result = append(result, name)
		}
	}
	return result
}

// freePromptName is name, or name with -2, -3 and so on, whose folded name is
// not in used.
func freePromptName(name string, used map[string]bool) string {
	if !used[foldedName(name)] {
		return name
	}
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	for n := 2; ; n++ {
		candidate := fmt.Sprintf("%s-%d%s", stem, n, ext)
		if !used[foldedName(candidate)] {
			return candidate
		}
	}
}

func waitingPromptCount(dir string) int {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	return countWaitingPrompts(entries)
}

func countWaitingPrompts(entries []os.DirEntry) int {
	count := 0
	for _, entry := range entries {
		if safeName(entry.Name()) && entry.Type().IsRegular() && strings.HasSuffix(strings.ToLower(entry.Name()), ".md") {
			count++
		}
	}
	return count
}

func removeQueueAPIStages(s *settings, staged map[string]string) {
	for _, path := range staged {
		removeQueueAPIPath(s, path, "")
	}
}

// removeQueueAPIPath only removes a staging folder or the known folder that
// queueDrop returned. Paths are checked again because cleanup must never turn
// a damaged queue path into an arbitrary RemoveAll.
func removeQueueAPIPath(s *settings, path, id string) bool {
	clean, root := filepath.Clean(path), filepath.Clean(queueDir(s))
	if filepath.Dir(clean) != root {
		return false
	}
	name := filepath.Base(clean)
	allowed := id == "" && strings.HasPrefix(name, ".staging-")
	if id != "" && queueIDPattern.MatchString(id) {
		allowed = name == id || strings.HasPrefix(name, ".removing-"+id+"-")
	}
	return allowed && os.RemoveAll(clean) == nil
}

func openQueueAPIPrompt(s *settings, id string) (*os.File, fs.FileInfo, error) {
	folder := filepath.Join(queueDir(s), id)
	dirInfo, err := os.Lstat(folder)
	if err != nil {
		return nil, nil, err
	}
	if !dirInfo.IsDir() || dirInfo.Mode()&os.ModeSymlink != 0 {
		return nil, nil, errRefused
	}
	path := filepath.Join(folder, "prompt.md")
	before, err := os.Lstat(path)
	if err != nil {
		return nil, nil, err
	}
	if !before.Mode().IsRegular() {
		return nil, nil, errRefused
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, err
	}
	after, err := f.Stat()
	if err != nil || !after.Mode().IsRegular() || !os.SameFile(before, after) {
		_ = f.Close()
		if err == nil {
			err = errRefused
		}
		return nil, nil, err
	}
	return f, after, nil
}

func readQueueAPIPrompt(s *settings, entry queueEntry) ([]byte, bool, error) {
	f, info, err := openQueueAPIPrompt(s, entry.ID)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = f.Close() }()
	if info.Size() > maxRequestBytes {
		return nil, true, nil
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxRequestBytes+1))
	if err != nil {
		return nil, false, err
	}
	if int64(len(raw)) != entry.Bytes || digest(raw) != entry.Digest {
		return nil, false, errors.New("queued prompt does not match queue.json")
	}
	return raw, false, nil
}

// A prompt and its files share the staging folder and queue commit.
func queueStageFiles(s *settings, raw []byte, files string, lim filesLimits) (string, *filesManifest, error) {
	staged, err := queueStage(s, raw)
	if err != nil || files == "" {
		return staged, nil, err
	}
	manifest, err := filesWalk(files, filepath.Join(staged, "files"), lim)
	if err == nil && manifest != nil {
		err = syncFolder(staged)
	}
	if err != nil {
		_ = os.RemoveAll(staged)
		return "", nil, err
	}
	return staged, manifest, nil
}

// The queue owns a clean copy. Check its shape before taking or replacing
// the entry, without hashing the whole tree again under the engine lock.
func queuedFilesDir(s *settings, entry queueEntry) (string, error) {
	dir, err := filesResolve(queueDir(s), entry.ID+"/files")
	if err != nil {
		return "", err
	}
	if err := checkFilesShape(dir, entry.Files); err != nil {
		var issue *filesError
		if errors.As(err, &issue) {
			return "", err
		}
		return "", fmt.Errorf("queued files for %s do not match queue.json", entry.Name)
	}
	return dir, nil
}

func queueStageExisting(s *settings, raw []byte, entry queueEntry) (string, error) {
	if entry.Files == nil {
		return queueStage(s, raw)
	}
	files, err := queuedFilesDir(s, entry)
	if err != nil {
		return "", err
	}
	staged, err := queueStage(s, raw)
	if err != nil {
		return staged, err
	}
	if err = filesLink(files, filepath.Join(staged, "files")); err == nil {
		err = syncFolder(staged)
	}
	if err != nil {
		_ = os.RemoveAll(staged)
		return "", err
	}
	return staged, nil
}
