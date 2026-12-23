package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

func (e *engine) queuePrompts() ([]prompt, error) {
	byID := map[string]queueEntry{}
	for _, entry := range e.queue.Entries {
		byID[entry.ID] = entry
	}
	items := make([]prompt, 0, len(e.queue.Entries))
	for _, entry := range e.queue.Entries {
		path := filepath.Join(queueDir(e.s), entry.ID, "prompt.md")
		raw, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("read queued prompt %s: %w", path, err)
		}
		if int64(len(raw)) != entry.Bytes || digest(raw) != entry.Digest {
			return nil, fmt.Errorf("queued prompt %s does not match queue.json", path)
		}
		parsed := parsePrompt(snapshotPattern, "0"+entry.Name, raw)
		parsed.Name, parsed.Chain, parsed.Slug = entry.Name, entry.Chain, strings.TrimSuffix(entry.Name, filepath.Ext(entry.Name))
		parsed.Entry, parsed.Source, parsed.File, parsed.RerunOf = entry.ID, entry.Source, entry.File, entry.RerunOf
		for _, parent := range entry.After {
			parsed.After = append(parsed.After, byID[parent].Name)
		}
		items = append(items, parsed)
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
	count := 0
	for _, entry := range entries {
		if safeName(entry.Name()) && entry.Type().IsRegular() && strings.HasSuffix(strings.ToLower(entry.Name()), ".md") {
			count++
		}
	}
	return count
}
