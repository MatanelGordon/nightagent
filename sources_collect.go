package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"
)

const maxSourcePrompts = 10000

// collectGrace is how long after its own time limit a source may still answer.
// One on a file server that went away can block for good. Tests shorten it.
var collectGrace = 6 * time.Second

type sourceCollection struct {
	source   source
	lease    sourceLease
	prompts  []prompt
	taken    []sourceEntry
	chains   []string
	queued   map[string]sourceHoldState // the prompts whose copy in the queue runs instead
	held     int
	heldBy   []string
	started  time.Time
	reason   string
	file     string
	err      error
	staging  string
	finished bool
	dropped  bool
}

type collectedStart struct {
	token        string
	items        []*sourceCollection
	firstSkipped *startError
	remote       bool
	queueChanged bool
}

type sourceHold struct {
	source, file, digest string
}

type sourceHoldState struct {
	remove bool
	files  *filesManifest
}

// collectStart asks the sources that run by name for what a start takes. kept
// says whether it also asks those that leave their files where they are
// (takesKept).
func (e *engine) collectStart(by string, releaseLock, kept bool) (*collectedStart, error) {
	s := e.s
	currentSources := e.currentSources()
	var selected []source
	remote := false
	for _, src := range currentSources.list {
		config := src.Config()
		if !config.Enabled || !config.ScheduleByName || !kept && !sourceClaims(config, s) {
			continue
		}
		selected = append(selected, src)
		// Only the inbox of NightAgent's own share is known to be near. The folder
		// of any other source can be on a slow file server.
		if config.ID != defaultSourceID {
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
	instance, err := sourceInstance(s)
	if err != nil {
		return nil, err
	}
	took, texts := committedPrompts(e.runs), committedTexts(e.runs)
	holds := sourceQueueHolds(e.queue)
	result := &collectedStart{token: token, remote: remote, items: make([]*sourceCollection, len(selected))}
	e.startToken = token

	released := remote && releaseLock
	lockHeld := !released
	if released {
		e.mu.Unlock()
		defer func() {
			if !lockHeld {
				e.mu.Lock()
			}
		}()
	}
	var group sync.WaitGroup
	for i, src := range selected {
		start := sourceStart{
			Token: token, Instance: instance, Committed: map[string]bool{}, Took: map[string]map[string]bool{},
			Texts: texts[canonicalWaitingSource(src.Config().ID)], Trigger: by,
		}
		for runToken, names := range took[canonicalWaitingSource(src.Config().ID)] {
			start.Committed[runToken], start.Took[runToken] = true, names
		}
		group.Add(1)
		go func(index int, item source) {
			defer group.Done()
			if released {
				result.items[index] = e.collectWithin(item, start, holds, s)
			} else {
				result.items[index] = e.collectSource(item, start, holds, s)
			}
		}(i, src)
	}
	group.Wait()
	if released {
		e.mu.Lock()
		lockHeld = true
	}
	currentSources = e.currentSources()
	holds = sourceQueueHolds(e.queue)

	for _, item := range result.items {
		config := item.source.Config()
		current, configured := currentSources.byID[config.ID]
		if !configured || !collectionSourceCompatible(config, s, current.Config(), e.s) {
			item.dropped = true
			item.prompts = nil
			item.reason = "unavailable"
			item.err = errSourceGone
		} else if item.revalidateHolds(holds) {
			result.queueChanged = true
		}
		legacyDefault := config.ID == defaultSourceID && len(currentSources.list) == 1
		if configured {
			if item.reason != "invalid_prompt" && !item.dropped && (item.reason == "" || item.reason == "too_many" || sourceUseCounts(item.err)) {
				var healthErr error
				if item.reason == "unavailable" || item.reason == "timeout" {
					healthErr = item.err
				}
				e.recordSourceUseLocked(item.source, item.started, sourceUseNow(), healthErr)
			}
			state := e.sourceStates[config.ID]
			state.LastStart = &sourceStartResult{
				At: time.Now(), Trigger: by, Taken: len(item.prompts), Held: item.held, HeldBy: item.heldBy,
				Skipped: item.reason, Error: sourceProblem(item.err),
			}
			e.sourceStates[config.ID] = state
		}
		elapsed := time.Since(item.started).Milliseconds()
		if item.reason == "" {
			if !legacyDefault || len(item.heldBy) > 0 {
				message := fmt.Sprintf("Source %s supplied %d prompts for this start", config.ID, len(item.prompts))
				if len(item.heldBy) > 0 {
					message += "; others are held by " + strings.Join(item.heldBy, "; ")
				}
				events.emit(sourceCollected, where{}, message, fields{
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

// committedPrompts are the prompts that the runs took, by source and by the
// token of the run.
func committedPrompts(runs []*run) map[string]map[string]map[string]bool {
	took := map[string]map[string]map[string]bool{}
	for _, r := range runs {
		if r.Token == "" {
			continue
		}
		for _, p := range r.Steps {
			id := canonicalWaitingSource(p.Source)
			if took[id] == nil {
				took[id] = map[string]map[string]bool{}
			}
			if took[id][r.Token] == nil {
				took[id][r.Token] = map[string]bool{}
			}
			took[id][r.Token][p.sourceFile()] = true
		}
	}
	return took
}

// committedTexts are the digests of the texts that the runs took, like
// committedPrompts. One run can have two texts of a prompt.
func committedTexts(runs []*run) map[string]map[string]map[string][]string {
	texts := map[string]map[string]map[string][]string{}
	for _, r := range runs {
		if r.Token == "" {
			continue
		}
		for _, p := range r.Steps {
			id, name := canonicalWaitingSource(p.Source), p.sourceFile()
			if texts[id] == nil {
				texts[id] = map[string]map[string][]string{}
			}
			if texts[id][r.Token] == nil {
				texts[id][r.Token] = map[string][]string{}
			}
			texts[id][r.Token][name] = append(texts[id][r.Token][name], p.SourceDigest)
		}
	}
	return texts
}

// collectWithin is collectSource for a source that may never answer. What such
// a source still takes after it was given up is released again, and until then no
// other start asks it.
func (e *engine) collectWithin(src source, start sourceStart, holds map[sourceHold]sourceHoldState, s *settings) *sourceCollection {
	given := &sourceCollection{source: src, started: sourceUseNow(), finished: true}
	connection, err := sourceConnectionSignature(src.Config())
	if err != nil {
		given.skip("unavailable", "", err)
		return given
	}
	key := fmt.Sprintf("%s %x", src.Config().ID, connection)
	if _, stuck := e.stuckCollections.Load(key); stuck {
		given.skip("timeout", "", fmt.Errorf("an earlier start still waits for this source: %w", context.DeadlineExceeded))
		return given
	}
	collected := make(chan *sourceCollection, 1)
	go func() { collected <- e.collectSource(src, start, holds, s) }()
	timer := time.NewTimer(src.Config().Timeout + collectGrace)
	defer timer.Stop()
	select {
	case item := <-collected:
		return item
	case <-timer.C:
		e.stuckCollections.Store(key, true)
		go func() {
			(<-collected).release()
			e.stuckCollections.Delete(key)
		}()
		given.skip("timeout", "", context.DeadlineExceeded)
		return given
	}
}

func sourceQueueHolds(queue *queueState) map[sourceHold]sourceHoldState {
	holds := map[sourceHold]sourceHoldState{}
	if queue == nil {
		return holds
	}
	for _, entry := range queue.Entries {
		key := sourceHold{source: entry.Source, file: entry.File, digest: entry.Digest}
		state := holds[key]
		state.remove = state.remove || entry.From == "source" || entry.From == "import" || entry.From == "upgrade"
		if entry.Files != nil {
			copy := *entry.Files
			state.files = &copy
		}
		holds[key] = state
	}
	return holds
}

func collectionSourceCompatible(before sourceConfig, beforeSettings *settings, after sourceConfig, afterSettings *settings) bool {
	return after.Enabled && after.ScheduleByName && before.ID == after.ID && before.Kind == after.Kind &&
		sourceSnapshot(before, beforeSettings) == sourceSnapshot(after, afterSettings) && before.ReadOnly == after.ReadOnly && before.Timeout == after.Timeout &&
		reflect.DeepEqual(before.Fields, after.Fields) && beforeSettings.str("chains", "pattern") == afterSettings.str("chains", "pattern") &&
		beforeSettings.integer("files", "max_count") == afterSettings.integer("files", "max_count") &&
		beforeSettings.integer("files", "max_mb") == afterSettings.integer("files", "max_mb")
}

func (e *engine) collectSource(src source, start sourceStart, holds map[sourceHold]sourceHoldState, s *settings) *sourceCollection {
	item := &sourceCollection{source: src, started: sourceUseNow()}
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
		item.finished = true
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
	for _, entry := range entries {
		if entry.Held {
			item.held++
			if entry.HeldBy != "" && !slices.Contains(item.heldBy, entry.HeldBy) {
				item.heldBy = append(item.heldBy, entry.HeldBy)
			}
		}
	}
	available := unheldEntries(s, entries)
	current := map[string]sourceEntry{}
	parsed, err := checkPrompts(s, available, func(entry sourceEntry) ([]byte, error) {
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
		if hold, held := holds[sourceHold{source: sourceID, file: p.Name, digest: entry.Digest}]; held {
			if hold.remove {
				entry.Files, entry.Copied = hold.files, true
				item.taken = append(item.taken, entry)
				item.chains = append(item.chains, "")
				if item.queued == nil {
					item.queued = map[string]sourceHoldState{}
				}
				item.queued[p.Name] = hold
			}
			continue
		}
		p.Source, p.File = sourceID, p.Name
		if sourceID != "" {
			p.Chain = sourceID + "." + p.Chain
		}
		var fits bool
		if p.Name, fits = sourceStepName(sourceID, p.File); !fits {
			item.release()
			item.skip("invalid_prompt", p.File, fmt.Errorf("%s: its source-prefixed name is longer than 200 bytes", p.File))
			return item
		}
		item.prompts = append(item.prompts, *p)
		item.taken = append(item.taken, entry)
		item.chains = append(item.chains, p.Chain)
	}

	if sourceClaims(config, s) && len(item.taken) > 0 {
		lost, claimErr := claimCollectedSource(ctx, src, lease, item.taken)
		if claimErr != nil {
			item.release()
			item.skip(sourceFailureReason(claimErr), "", claimErr)
			return item
		}
		item.dropLost(lost)
	}
	if len(item.prompts) > 0 {
		var failedPrompt *prompt
		item.staging, err = os.MkdirTemp(s.folder("archive"), ".files-staging-*")
		if err == nil {
			for i := range item.prompts {
				p := &item.prompts[i]
				failedPrompt = p
				to := filepath.Join(item.staging, p.Name)
				p.Files, err = src.CopyFiles(ctx, p.File, to, limitsOf(s))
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
		for i := range item.prompts {
			for k := range item.taken {
				if item.taken[k].Name == item.prompts[i].File {
					item.taken[k].Files = item.prompts[i].Files
				}
			}
		}
		if err = refreshCollectedClaim(ctx, src, lease, item.taken); err != nil {
			item.release()
			item.skip(sourceFailureReason(err), "", err)
			return item
		}
	}
	return item
}

// revalidateHolds compares the collection with the queue as it is now, since the
// queue can change while a slow source is read. It says whether to collect again.
func (item *sourceCollection) revalidateHolds(holds map[sourceHold]sourceHoldState) bool {
	// The original of a queued prompt is removed because its copy runs. Without
	// that copy it has to wait, or run by its name.
	for _, entry := range item.taken {
		before, queued := item.queued[entry.Name]
		if !queued {
			continue
		}
		hold, held := holds[sourceHold{source: canonicalWaitingSource(item.source.Config().ID), file: entry.Name, digest: entry.Digest}]
		if !held || !hold.remove || !sameFilesManifest(before.files, hold.files) {
			return true
		}
	}
	dropped := map[string]bool{}
	for _, p := range item.prompts {
		key := sourceHold{source: p.Source, file: p.File, digest: digest(p.Raw)}
		if hold, held := holds[key]; held && !hold.remove {
			return true
		}
	}
	keptPrompts := item.prompts[:0]
	for _, p := range item.prompts {
		key := sourceHold{source: p.Source, file: p.File, digest: digest(p.Raw)}
		if _, held := holds[key]; held {
			dropped[p.File] = true
			continue
		}
		keptPrompts = append(keptPrompts, p)
	}
	item.prompts = keptPrompts
	if len(dropped) == 0 {
		return false
	}
	keptEntries := item.taken[:0]
	keptChains := item.chains[:0]
	for i, entry := range item.taken {
		key := sourceHold{source: canonicalWaitingSource(item.source.Config().ID), file: entry.Name, digest: entry.Digest}
		hold, held := holds[key]
		if !held || !dropped[entry.Name] {
			keptEntries = append(keptEntries, entry)
			keptChains = append(keptChains, item.chains[i])
			continue
		}
		if hold.remove {
			entry.Files = hold.files
			keptEntries = append(keptEntries, entry)
			keptChains = append(keptChains, "")
		}
	}
	item.taken, item.chains = keptEntries, keptChains
	return false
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
		// A claim that stays has a token whose run lacks the prompt, so the next
		// start gives it back.
		_ = releaseClaims(ctx, item.source, item.lease, release)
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

// abandonStart leaves every claim as a crash would. It is for a run whose
// run.json exists although saving it failed: releasing the claims would run the
// prompts again after the restart, and only the restart knows that the run stayed.
func (e *engine) abandonStart(collected *collectedStart) {
	for _, item := range collected.items {
		if item == nil || item.finished {
			continue
		}
		if leased, ok := item.source.(interface{ abandon(sourceLease) }); ok {
			leased.abandon(item.lease)
		}
		item.finished = true
		if item.staging != "" {
			_ = os.RemoveAll(item.staging)
		}
	}
}

// finishSource ends the lease of one source. With patience it goes on without a
// source that does not answer, whose claims the next start settles.
func finishSource(item *sourceCollection, committed, patience bool) []sourceLeft {
	finish := func() []sourceLeft {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return item.source.Finish(ctx, item.lease, committed, item.taken)
	}
	if !patience {
		return finish()
	}
	finished := make(chan []sourceLeft, 1)
	go func() { finished <- finish() }()
	timer := time.NewTimer(5*time.Second + collectGrace)
	defer timer.Stop()
	select {
	case left := <-finished:
		return left
	case <-timer.C:
		left := make([]sourceLeft, 0, len(item.taken))
		for _, entry := range item.taken {
			left = append(left, sourceLeft{Name: entry.Name, Why: "unreachable", Err: context.DeadlineExceeded})
		}
		return left
	}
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
		if item == nil || item.finished {
			continue
		}
		group.Add(1)
		go func(current *sourceCollection) {
			defer group.Done()
			remaining := finishSource(current, committed && !current.dropped && current.reason == "", collected.remote && releaseLock)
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
