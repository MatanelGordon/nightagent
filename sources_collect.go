package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const maxSourcePrompts = 10000

type sourceCollection struct {
	source   source
	lease    sourceLease
	prompts  []prompt
	taken    []sourceEntry
	chains   []string
	held     int
	started  time.Time
	reason   string
	file     string
	err      error
	staging  string
	finished bool
}

type collectedStart struct {
	token        string
	items        []*sourceCollection
	firstSkipped *startError
	remote       bool
}

type sourceHold struct {
	source, file, digest string
}

func (e *engine) collectStart(by string, releaseLock bool) (*collectedStart, error) {
	var selected []source
	remote := false
	for _, src := range e.currentSources().list {
		config := src.Config()
		if !config.Enabled || !config.ScheduleByName {
			continue
		}
		selected = append(selected, src)
		if kind, ok := sourceKindNamed(config.Kind); ok && kind.Remote {
			remote = true
		}
	}
	if len(selected) == 0 {
		return &collectedStart{}, nil
	}

	token, err := randomSourceID()
	if err != nil {
		return nil, err
	}
	instance, err := sourceInstance(e.s)
	if err != nil {
		return nil, err
	}
	committed := map[string]bool{}
	for _, r := range e.runs {
		if r.Token != "" {
			committed[r.Token] = true
		}
	}
	holds := map[sourceHold]bool{}
	if e.queue != nil {
		for _, entry := range e.queue.Entries {
			key := sourceHold{source: entry.Source, file: entry.File, digest: entry.Digest}
			holds[key] = holds[key] || entry.From == "source" || entry.From == "import" || entry.From == "upgrade"
		}
	}
	start := sourceStart{Token: token, Instance: instance, Committed: committed, Trigger: by}
	result := &collectedStart{token: token, remote: remote, items: make([]*sourceCollection, len(selected))}
	e.startToken = token

	if remote && releaseLock {
		e.mu.Unlock()
		defer e.mu.Lock()
	}
	var group sync.WaitGroup
	for i, src := range selected {
		group.Add(1)
		go func(index int, item source) {
			defer group.Done()
			result.items[index] = e.collectSource(item, start, holds)
		}(i, src)
	}
	group.Wait()

	for _, item := range result.items {
		config := item.source.Config()
		legacyDefault := config.ID == defaultSourceID && len(e.currentSources().list) == 1
		state := e.sourceStates[config.ID]
		state.LastStart = &sourceStartResult{
			At: time.Now(), Trigger: by, Taken: len(item.prompts), Held: item.held,
			Skipped: item.reason, Error: fieldText(item.err),
		}
		e.sourceStates[config.ID] = state
		elapsed := time.Since(item.started).Milliseconds()
		if item.reason == "" {
			if !legacyDefault {
				events.emit(sourceCollected, where{}, fmt.Sprintf("Source %s supplied %d prompts for this start", config.ID, len(item.prompts)), fields{
					"source": config.ID, "taken": len(item.prompts), "held": item.held, "duration_ms": elapsed,
				})
			}
		} else {
			data := fields{"source": config.ID, "reason": item.reason, "duration_ms": elapsed, "err": item.err}
			if item.file != "" {
				data["file"] = item.file
			}
			events.emit(sourceSkipped, where{}, fmt.Sprintf("Source %s was skipped for this start: %s", config.ID, item.reason), data)
		}
		if item.reason != "" && result.firstSkipped == nil {
			reason := "error"
			if item.reason == "invalid_prompt" {
				reason = "invalid_prompt"
			}
			result.firstSkipped = &startError{Reason: reason, File: item.file, Err: item.err}
		}
	}
	return result, nil
}

func (e *engine) collectSource(src source, start sourceStart, holds map[sourceHold]bool) *sourceCollection {
	item := &sourceCollection{source: src, started: time.Now()}
	config := src.Config()
	ctx, cancel := context.WithTimeout(context.Background(), config.Timeout)
	defer cancel()
	go func() {
		select {
		case <-e.stop:
			cancel()
		case <-ctx.Done():
		}
	}()

	lease, err := src.Begin(ctx, start)
	if err != nil {
		item.skip(sourceFailureReason(err), "", err)
		return item
	}
	item.lease = lease
	entries, err := src.List(ctx)
	if err != nil {
		item.release()
		item.skip(sourceFailureReason(err), "", err)
		return item
	}
	if len(entries) > maxSourcePrompts {
		item.release()
		item.skip("too_many", "", fmt.Errorf("source %s has more than %d prompts", config.ID, maxSourcePrompts))
		return item
	}
	available := make([]sourceEntry, 0, len(entries))
	for _, entry := range entries {
		if entry.Held {
			item.held++
			continue
		}
		available = append(available, entry)
	}
	current := map[string]sourceEntry{}
	parsed, err := checkPrompts(e.s, available, func(entry sourceEntry) ([]byte, error) {
		raw, read, readErr := src.Read(ctx, entry)
		if readErr == nil {
			current[entry.Name] = read
		}
		return raw, readErr
	}, src)
	if err != nil {
		item.release()
		item.skip(sourceFailureReason(err), "", err)
		return item
	}
	entryByName := map[string]sourceEntry{}
	for _, entry := range available {
		entryByName[entry.Name] = entry
	}
	for i := range parsed {
		p := &parsed[i]
		if p.Ignored {
			continue
		}
		if p.Issue != "" {
			item.release()
			item.skip("invalid_prompt", p.Name, fmt.Errorf("%s: %s", p.Name, p.Issue))
			return item
		}
		entry := current[p.Name]
		if entry.Name == "" {
			entry = entryByName[p.Name]
		}
		sourceID := config.ID
		if sourceID == defaultSourceID {
			sourceID = ""
		}
		if remove, held := holds[sourceHold{source: sourceID, file: p.Name, digest: entry.Digest}]; held {
			if remove {
				item.taken = append(item.taken, entry)
				item.chains = append(item.chains, "")
			}
			continue
		}
		p.Source, p.File = sourceID, p.Name
		if sourceID != "" {
			p.Name = sourceID + "." + p.Name
			p.Chain = sourceID + "." + p.Chain
		}
		if len([]byte(p.Name)) > 200 {
			item.release()
			item.skip("invalid_prompt", p.File, fmt.Errorf("%s: its source-prefixed name is longer than 200 bytes", p.File))
			return item
		}
		item.prompts = append(item.prompts, *p)
		item.taken = append(item.taken, entry)
		item.chains = append(item.chains, p.Chain)
	}

	claims := !config.ReadOnly && sourceSnapshot(config, e.s) == "move"
	if claims && len(item.taken) > 0 {
		lost, claimErr := src.Claim(ctx, lease, item.taken)
		if claimErr != nil {
			item.release()
			item.skip(sourceFailureReason(claimErr), "", claimErr)
			return item
		}
		item.dropLost(lost)
	}
	if len(item.prompts) > 0 {
		var failedPrompt *prompt
		item.staging, err = os.MkdirTemp(e.s.folder("archive"), ".files-staging-*")
		if err == nil {
			for i := range item.prompts {
				p := &item.prompts[i]
				failedPrompt = p
				to := filepath.Join(item.staging, p.Name)
				p.Files, err = src.CopyFiles(ctx, p.File, to, limitsOf(e.s))
				p.FilesDir = to
				if err != nil {
					break
				}
			}
		}
		if err != nil {
			item.release()
			var issue *filesError
			if errors.As(err, &issue) {
				file := ""
				if failedPrompt != nil {
					file = failedPrompt.File
					noteFilesRefused(file, failedPrompt.Source, issue)
				}
				item.skip("invalid_prompt", file, fmt.Errorf("%s: its files were refused: %w", file, issue))
			} else {
				item.skip(sourceFailureReason(err), "", err)
			}
			return item
		}
	}
	return item
}

func (item *sourceCollection) dropLost(lost []sourceEntry) {
	if len(lost) == 0 {
		return
	}
	lostNames := map[string]bool{}
	for _, entry := range lost {
		lostNames[entry.Name] = true
	}
	lostChains := map[string]bool{}
	for i, entry := range item.taken {
		if lostNames[entry.Name] && item.chains[i] != "" {
			lostChains[item.chains[i]] = true
		}
	}
	keptPrompts := make([]prompt, 0, len(item.prompts))
	for _, p := range item.prompts {
		if !lostChains[p.Chain] {
			keptPrompts = append(keptPrompts, p)
		}
	}
	keptEntries := make([]sourceEntry, 0, len(item.taken))
	keptChains := make([]string, 0, len(item.chains))
	var release []sourceEntry
	for i, entry := range item.taken {
		if lostNames[entry.Name] || lostChains[item.chains[i]] {
			if !lostNames[entry.Name] {
				release = append(release, entry)
			}
			continue
		}
		keptEntries = append(keptEntries, entry)
		keptChains = append(keptChains, item.chains[i])
	}
	if len(release) > 0 {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		item.source.Finish(ctx, item.lease, false, release)
		cancel()
	}
	item.prompts, item.taken, item.chains = keptPrompts, keptEntries, keptChains
}

func (item *sourceCollection) release() {
	if item.finished {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	item.source.Finish(ctx, item.lease, false, item.taken)
	cancel()
	item.finished = true
	if item.staging != "" {
		_ = os.RemoveAll(item.staging)
	}
}

func (item *sourceCollection) skip(reason, file string, err error) {
	item.reason, item.file, item.err = reason, file, err
	item.prompts, item.taken = nil, nil
}

func sourceFailureReason(err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return "timeout"
	}
	return "unavailable"
}

func (e *engine) finishStart(collected *collectedStart, committed bool, releaseLock bool) map[string][]sourceLeft {
	left := map[string][]sourceLeft{}
	if collected == nil {
		return left
	}
	if collected.remote && releaseLock {
		e.mu.Unlock()
		defer e.mu.Lock()
	}
	var group sync.WaitGroup
	var lock sync.Mutex
	for _, item := range collected.items {
		if item == nil || item.finished || item.reason != "" {
			continue
		}
		group.Add(1)
		go func(current *sourceCollection) {
			defer group.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			remaining := current.source.Finish(ctx, current.lease, committed, current.taken)
			cancel()
			current.finished = true
			if current.staging != "" {
				_ = os.RemoveAll(current.staging)
			}
			if len(remaining) > 0 {
				lock.Lock()
				left[current.source.Config().ID] = remaining
				lock.Unlock()
			}
		}(item)
	}
	group.Wait()
	return left
}
