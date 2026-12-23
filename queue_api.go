package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"mime"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

type queueHandler func(http.ResponseWriter, *http.Request, string) (any, int, error)
type queueHistoryInput struct {
	Run     string  `json:"run"`
	Step    string  `json:"step"`
	Content *string `json:"content"`
}
type queueHistoryStepsInput struct {
	Run   string   `json:"run"`
	Steps []string `json:"steps"`
}
type queuePostInput struct {
	Name         string                  `json:"name"`
	Content      *string                 `json:"content"`
	Source       string                  `json:"source"`
	File         string                  `json:"file"`
	History      *queueHistoryInput      `json:"history"`
	HistorySteps *queueHistoryStepsInput `json:"history_steps"`
	After        []string                `json:"after"`
	NewChain     bool                    `json:"new_chain"`
	DryRun       bool                    `json:"dry_run"`
}
type queueCandidate struct {
	name, from, source, file, chain, field string
	historyFiles                           bool
	parents                                []string
	raw                                    []byte
	rerun                                  *rerunOf
	files                                  source
	waiting                                fs.FileInfo // the waiting file as it was read
}
type queueBuild struct {
	next    *queueState
	entries []queueEntry
}

func (e *engine) queueAPI(w http.ResponseWriter, r *http.Request, parts []string) {
	if len(parts) >= 2 && parts[1] == "files" {
		e.filesAPI(w, r, "queue", parts)
		return
	}
	methods, id := e.queueRoutes(parts)
	if methods == nil {
		respondError(w, r, newScheduleError(http.StatusNotFound, "not_found", "This endpoint does not exist."))
		return
	}
	handler := methods[r.Method]
	if handler == nil {
		for method := range methods {
			w.Header().Add("Allow", method)
		}
		respondError(w, r, newScheduleError(http.StatusMethodNotAllowed, "method_not_allowed", "This method is not allowed here."))
		return
	}
	if err := e.queueUnavailable(); err != nil {
		respondError(w, r, err)
		return
	}
	value, status, err := handler(w, r, id)
	if err != nil {
		respondError(w, r, err)
		return
	}
	if value == nil {
		return
	}
	if status != 0 {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
	}
	respond(w, value)
}
func (e *engine) queueRoutes(parts []string) (map[string]queueHandler, string) {
	switch {
	case len(parts) == 0:
		return map[string]queueHandler{"GET": e.queueList, "POST": e.queueAdd}, ""
	case len(parts) == 1 && parts[0] == "waiting":
		return map[string]queueHandler{"GET": e.queueWaitingFiles}, ""
	case len(parts) == 1 && parts[0] == "import":
		return map[string]queueHandler{"POST": e.queueImportAPI}, ""
	case len(parts) == 1:
		return map[string]queueHandler{"GET": e.queueRead, "PUT": e.queuePut, "DELETE": e.queueDelete}, parts[0]
	case len(parts) == 2 && parts[1] == "raw":
		return map[string]queueHandler{"GET": e.queueRaw}, parts[0]
	}
	return nil, ""
}
func (e *engine) queueUnavailable() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.queueFault == nil {
		return nil
	}
	return queueUnavailableError(e.queueFault)
}
func queueUnavailableError(err error) error {
	issue := newScheduleError(http.StatusServiceUnavailable, "queue_unavailable", "The queue is unavailable: "+err.Error())
	issue.Retryable = true
	return issue
}
func queueOptionalTag(r *http.Request) (string, error) {
	if len(r.Header.Values("If-Match")) == 0 {
		return "", nil
	}
	return requiredTag(r)
}
func queueCheckTag(q *queueState, tag string) error {
	if tag == "" || q.Revision == tag {
		return nil
	}
	return newScheduleError(http.StatusPreconditionFailed, "queue_changed", "The queue changed. Read it again and merge your change.")
}
func queueSetTag(w http.ResponseWriter, q *queueState) { w.Header().Set("ETag", `"`+q.Revision+`"`) }

// Waiting prompts need only a size and count. Leave the digest for scheduling.
func (e *engine) queueWaitingFiles(w http.ResponseWriter, r *http.Request, id string) (any, int, error) {
	sourceID := r.URL.Query().Get("source")
	items, err := e.waitingFiles(r.Context(), sourceID)
	if err != nil {
		return nil, 0, queueSourceError(err)
	}
	_, src, err := e.waitingSource(sourceID)
	if err != nil {
		return nil, 0, queueSourceError(err)
	}
	return map[string]any{"source": canonicalWaitingSource(sourceID), "by_name": src.Config().ScheduleByName, "items": items}, 0, nil
}

func (e *engine) queueList(w http.ResponseWriter, _ *http.Request, _ string) (any, int, error) {
	e.mu.Lock()
	q, s := cloneQueue(e.queue), e.s
	e.mu.Unlock()
	queueSetTag(w, q)
	return queueView(s, q), 0, nil
}
func validQueueName(name string) bool {
	return safeName(name) && strings.HasSuffix(strings.ToLower(name), ".md") && len(name) <= 200
}
func queueNameError(name string) error {
	if validQueueName(name) {
		return nil
	}
	issue := invalidRequest("Use a non-hidden Markdown file name of at most 200 bytes, without a folder path.")
	issue.Fields = map[string]string{"name": issue.Message}
	return issue
}
func validateQueuePrompt(candidate queueCandidate) error {
	if err := queueNameError(candidate.name); err != nil {
		return err
	}
	if len(candidate.raw) > maxRequestBytes {
		return newScheduleError(http.StatusRequestEntityTooLarge, "too_large", "The prompt is over 8 MiB.")
	}
	parsed := parsePrompt(snapshotPattern, "0"+candidate.name, candidate.raw)
	if parsed.Issue == "" {
		return nil
	}
	issue := newScheduleError(http.StatusUnprocessableEntity, "invalid_prompt", "The prompt cannot run: "+parsed.Issue)
	issue.Fields = map[string]string{candidate.field: parsed.Issue}
	return issue
}
func validateQueueLinks(input queuePostInput) error {
	if input.NewChain == (len(input.After) > 0) {
		return invalidRequest("Choose either after or new_chain, but not both.")
	}
	if len(input.After) > 26 {
		return invalidRequest("after may name at most 26 steps.")
	}
	seen := map[string]bool{}
	for _, ref := range input.After {
		if ref == "" || seen[ref] {
			return invalidRequest("after must name each step once.")
		}
		seen[ref] = true
	}
	if input.HistorySteps != nil && !input.NewChain {
		return invalidRequest("history_steps must start new chains.")
	}
	return nil
}
func (e *engine) prepareQueuePost(ctx context.Context, input queuePostInput) ([]queueCandidate, error) {
	if err := validateQueueLinks(input); err != nil {
		return nil, err
	}
	origins := 0
	for _, present := range []bool{input.Content != nil, input.File != "", input.History != nil, input.HistorySteps != nil} {
		if present {
			origins++
		}
	}
	if origins != 1 || input.Source != "" && input.File == "" {
		return nil, invalidRequest("Choose exactly one of content, file, history, or history_steps.")
	}
	switch {
	case input.Content != nil:
		candidate := queueCandidate{name: input.Name, from: "upload", raw: []byte(*input.Content), field: "content"}
		if candidate.name == "" {
			return nil, invalidRequest("name is required with content.")
		}
		return []queueCandidate{candidate}, validateQueuePrompt(candidate)
	case input.File != "":
		if err := queueNameError(input.File); err != nil {
			return nil, err
		}
		canonical := canonicalWaitingSource(input.Source)
		var raw []byte
		var waiting fs.FileInfo
		var src source
		var err error
		if canonical == "" {
			raw, waiting, err = e.readWaitingPrompt("", input.File)
		} else {
			_, src, err = e.waitingSource(canonical)
			if err == nil {
				raw, _, err = readSourceWaiting(ctx, src, input.File)
			}
		}
		if err != nil {
			return nil, queueSourceError(err)
		}
		name := input.Name
		if name == "" {
			name = input.File
		}
		candidate := queueCandidate{name: name, from: "source", source: canonical, file: input.File, raw: raw, field: "file", files: src, waiting: waiting}
		return []queueCandidate{candidate}, validateQueuePrompt(candidate)
	case input.History != nil:
		return e.prepareHistoryCandidate(input.Name, *input.History)
	default:
		if input.Name != "" {
			return nil, invalidRequest("name is not used with history_steps.")
		}
		return e.prepareHistoryCandidates(*input.HistorySteps)
	}
}
func (e *engine) prepareHistoryCandidate(name string, ref queueHistoryInput) ([]queueCandidate, error) {
	e.mu.Lock()
	_, st, err := e.historyStep(ref.Run, ref.Step)
	if err != nil {
		e.mu.Unlock()
		return nil, err
	}
	stepCopy, s := *st, e.s
	e.mu.Unlock()
	kept, size, err := historyCopy(s, ref.Run, ref.Step, maxRequestBytes+1)
	if err != nil {
		return nil, err
	}
	if size > maxRequestBytes {
		return nil, newScheduleError(http.StatusRequestEntityTooLarge, "too_large", "The kept prompt is over 8 MiB.")
	}
	raw, edited := kept, false
	if ref.Content != nil {
		raw, edited = []byte(*ref.Content), true
	}
	if name == "" {
		name = stepCopy.sourceFile()
	}
	candidate := queueCandidate{
		name: name, from: "history", source: stepCopy.Source, file: stepCopy.sourceFile(), raw: raw, field: "history.content",
		rerun: &rerunOf{Run: ref.Run, Step: ref.Step, Edited: edited},
	}
	candidate.historyFiles = stepCopy.Files != nil
	return []queueCandidate{candidate}, validateQueuePrompt(candidate)
}
func (e *engine) prepareHistoryCandidates(ref queueHistoryStepsInput) ([]queueCandidate, error) {
	if !safeName(ref.Run) {
		return nil, invalidRequest("Invalid run name.")
	}
	if len(ref.Steps) == 0 {
		return nil, invalidRequest("history_steps.steps must not be empty.")
	}
	selected := map[string]bool{}
	for _, name := range ref.Steps {
		if selected[name] {
			return nil, invalidRequest("history_steps.steps must not contain duplicates.")
		}
		selected[name] = true
	}
	e.mu.Lock()
	r := e.getRun(ref.Run)
	if r == nil {
		e.mu.Unlock()
		return nil, newScheduleError(http.StatusNotFound, "not_found", "This run does not exist.")
	}
	parents := runParents(r)
	s, candidates := e.s, make([]queueCandidate, 0, len(ref.Steps))
	for _, name := range ref.Steps {
		_, st, err := e.historyStep(ref.Run, name)
		if err != nil {
			e.mu.Unlock()
			return nil, err
		}
		copy := *st
		candidate := queueCandidate{name: copy.sourceFile(), from: "history", source: copy.Source, file: copy.sourceFile(), chain: copy.Chain, field: "history_steps.steps", rerun: &rerunOf{Run: ref.Run, Step: name}}
		candidate.historyFiles = copy.Files != nil
		for i, current := range r.Steps {
			if current.Name == name {
				candidate.parents = selectedParents(r, parents, i, selected)
				break
			}
		}
		candidates = append(candidates, candidate)
	}
	e.mu.Unlock()
	for i := range candidates {
		raw, size, err := historyCopy(s, ref.Run, candidates[i].rerun.Step, maxRequestBytes+1)
		if err != nil {
			return nil, err
		}
		if size > maxRequestBytes {
			return nil, newScheduleError(http.StatusRequestEntityTooLarge, "too_large", "A kept prompt is over 8 MiB.")
		}
		candidates[i].raw = raw
		candidates[i].field = fmt.Sprintf("history_steps.steps[%d]", i)
		if err := validateQueuePrompt(candidates[i]); err != nil {
			return nil, err
		}
	}
	return orderQueueCandidates(candidates)
}
func orderQueueCandidates(candidates []queueCandidate) ([]queueCandidate, error) {
	selected, done := map[string]bool{}, map[string]bool{}
	for _, candidate := range candidates {
		selected[candidate.rerun.Step] = true
	}
	result := make([]queueCandidate, 0, len(candidates))
	for len(result) < len(candidates) {
		before := len(result)
		for _, candidate := range candidates {
			name := candidate.rerun.Step
			if done[name] {
				continue
			}
			ready := true
			for _, parent := range candidate.parents {
				ready = ready && (!selected[parent] || done[parent])
			}
			if ready {
				result, done[name] = append(result, candidate), true
			}
		}
		if len(result) == before {
			return nil, errors.New("selected history steps contain a cycle")
		}
	}
	return result, nil
}
func (e *engine) buildQueueAdditions(q *queueState, input queuePostInput, candidates []queueCandidate) (queueBuild, error) {
	next := cloneQueue(q)
	if len(candidates) == 1 && input.HistorySteps == nil {
		after, err := queueResolve(next, input.After)
		if err != nil {
			return queueBuild{}, err
		}
		chain := queueNewChain(next)
		if !input.NewChain {
			parents := map[string]bool{}
			for _, id := range after {
				parents[id] = true
			}
			for _, entry := range next.Entries {
				if parents[entry.ID] {
					chain = entry.Chain
					break
				}
			}
		}
		entry := newQueueAPIEntry(next, candidates[0], chain, after)
		next, err = queueWith(next, entry)
		if err != nil {
			return queueBuild{}, err
		}
		return queueBuild{next: next, entries: []queueEntry{entry}}, nil
	}

	ids, chains := map[string]string{}, map[string]string{}
	var build queueBuild
	for _, candidate := range candidates {
		var after []string
		for _, parent := range candidate.parents {
			if id := ids[parent]; id != "" {
				after = append(after, id)
			}
		}
		chain := queueHistoryChain(next, after, chains[candidate.chain])
		if chains[candidate.chain] == "" {
			chains[candidate.chain] = chain
		}
		entry := newQueueAPIEntry(next, candidate, chain, after)
		var err error
		next, err = queueWith(next, entry)
		if err != nil {
			return queueBuild{}, err
		}
		ids[candidate.rerun.Step] = entry.ID
		build.entries = append(build.entries, entry)
	}
	build.next = next
	return build, nil
}
func newQueueAPIEntry(q *queueState, candidate queueCandidate, chain string, after []string) queueEntry {
	return queueEntry{ID: newQueueEntryID(q), Name: candidate.name, Chain: chain, Title: promptTitle(candidate.raw), After: slices.Clone(after),
		Digest: digest(candidate.raw), Bytes: int64(len(candidate.raw)), Added: time.Now().UTC(), From: candidate.from, Source: candidate.source, File: candidate.file, RerunOf: candidate.rerun}
}
func (e *engine) queueAdd(w http.ResponseWriter, r *http.Request, _ string) (any, int, error) {
	var input queuePostInput
	if err := readScheduleBody(w, r, &input); err != nil {
		return nil, 0, err
	}
	tag, err := queueOptionalTag(r)
	if err != nil {
		return nil, 0, err
	}
	candidates, err := e.prepareQueuePost(r.Context(), input)
	if err != nil {
		return nil, 0, err
	}
	queueSourceRead()
	defer e.queueStagingBegin()()
	for {
		e.mu.Lock()
		if e.queueFault != nil {
			fault := e.queueFault
			e.mu.Unlock()
			return nil, 0, queueUnavailableError(fault)
		}
		if err = queueCheckTag(e.queue, tag); err != nil {
			e.mu.Unlock()
			return nil, 0, err
		}
		revision, s := e.queue.Revision, e.s
		build, buildErr := e.buildQueueAdditions(e.queue, input, candidates)
		e.mu.Unlock()
		if buildErr != nil {
			return nil, 0, buildErr
		}
		staged, folders := map[string]string{}, make([]fs.FileInfo, len(build.entries))
		for i, entry := range build.entries {
			candidate := candidates[i]
			if candidate.files != nil {
				var manifest *filesManifest
				staged[entry.ID], manifest, err = queueStageSource(r.Context(), s, candidate, input.DryRun)
				if err != nil {
					removeQueueAPIStages(s, staged)
					var issue *filesError
					if errors.As(err, &issue) {
						return nil, 0, invalidFiles(entry.File, entry.Source, err)
					}
					return nil, 0, queueSourceError(waitingSourceError(r.Context(), err))
				}
				if input.DryRun {
					delete(staged, entry.ID)
				}
				build.entries[i].Files = manifest
				for j := range build.next.Entries {
					if build.next.Entries[j].ID == entry.ID {
						build.next.Entries[j].Files = manifest
					}
				}
				continue
			}
			var path string
			switch {
			case entry.From == "source":
				path = filepath.Join(s.folder("inbox"), filesFolder(entry.File))
				folders[i] = waitingFolder(path)
			case candidate.historyFiles:
				path, err = archivedFilesDir(s, entry.RerunOf.Run, entry.RerunOf.Step)
			}
			var manifest *filesManifest
			if err == nil && input.DryRun {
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
				return nil, 0, invalidFiles(entry.File, entry.Source, err)
			}
			build.entries[i].Files = manifest
			for j := range build.next.Entries {
				if build.next.Entries[j].ID == entry.ID {
					build.next.Entries[j].Files = manifest
				}
			}
		}
		if input.DryRun {
			removeQueueAPIStages(s, staged)
			queueSetTag(w, build.next)
			return queueAddAnswer(s, build.next, build.entries), http.StatusOK, nil
		}
		e.mu.Lock()
		if e.queueFault != nil {
			fault := e.queueFault
			e.mu.Unlock()
			removeQueueAPIStages(s, staged)
			return nil, 0, queueUnavailableError(fault)
		}
		if e.queue.Revision != revision {
			current := e.queue.Revision
			e.mu.Unlock()
			removeQueueAPIStages(s, staged)
			if tag != "" {
				return nil, 0, queueCheckTag(&queueState{Revision: current}, tag)
			}
			continue
		}
		if err = waitingSourcesKept(s.folder("inbox"), candidates, folders); err != nil {
			e.mu.Unlock()
			removeQueueAPIStages(s, staged)
			return nil, 0, err
		}
		err = e.queueCommit(build.next, staged)
		q := cloneQueue(e.queue)
		e.mu.Unlock()
		removeQueueAPIStages(s, staged)
		if err != nil {
			return nil, 0, err
		}
		queueSetTag(w, q)
		return queueAddAnswer(s, q, build.entries), http.StatusCreated, nil
	}
}

func queueAddAnswer(s *settings, q *queueState, entries []queueEntry) map[string]any {
	answer := map[string]any{"queue": queueView(s, q)}
	views := make([]queueEntryView, 0, len(entries))
	for _, entry := range entries {
		view, _ := queueEntryViewOf(s, q, entry.ID)
		views = append(views, view)
	}
	if len(views) == 1 {
		answer["entry"] = views[0]
	} else {
		answer["entries"] = views
	}
	return answer
}
func queueFind(q *queueState, id string) (queueEntry, bool) {
	for _, entry := range q.Entries {
		if entry.ID == id {
			return entry, true
		}
	}
	return queueEntry{}, false
}
func queueIDError(id string) error {
	if queueIDPattern.MatchString(id) {
		return nil
	}
	return invalidRequest("Invalid queue entry ID.")
}
func (e *engine) queueRead(w http.ResponseWriter, _ *http.Request, id string) (any, int, error) {
	if err := queueIDError(id); err != nil {
		return nil, 0, err
	}
	e.mu.Lock()
	q, s := cloneQueue(e.queue), e.s
	e.mu.Unlock()
	entry, ok := queueFind(q, id)
	if !ok {
		return nil, 0, newScheduleError(http.StatusNotFound, "not_found", "This queue entry does not exist.")
	}
	raw, tooLarge, err := readQueueAPIPrompt(s, entry)
	if err != nil {
		return nil, 0, err
	}
	view, _ := queueEntryViewOf(s, q, id)
	parsed := prompt{}
	if !tooLarge {
		parsed = parsePrompt(snapshotPattern, "0"+entry.Name, raw)
	}
	detail := struct {
		queueEntryView
		Content  any       `json:"content"`
		UTF8     bool      `json:"utf8"`
		Digest   string    `json:"digest"`
		Options  overrides `json:"options"`
		TooLarge bool      `json:"too_large,omitempty"`
	}{queueEntryView: view, UTF8: !tooLarge && utf8.Valid(raw), Digest: entry.Digest, Options: parsed.Options, TooLarge: tooLarge}
	if detail.UTF8 {
		detail.Content = string(raw)
	}
	queueSetTag(w, q)
	return detail, 0, nil
}
func (e *engine) queueRaw(w http.ResponseWriter, r *http.Request, id string) (any, int, error) {
	if err := queueIDError(id); err != nil {
		return nil, 0, err
	}
	e.mu.Lock()
	q, s := cloneQueue(e.queue), e.s
	e.mu.Unlock()
	entry, ok := queueFind(q, id)
	if !ok {
		return nil, 0, newScheduleError(http.StatusNotFound, "not_found", "This queue entry does not exist.")
	}
	raw, tooLarge, err := readQueueAPIPrompt(s, entry)
	if err != nil {
		return nil, 0, err
	}
	if tooLarge {
		return nil, 0, errors.New("queued prompt is over 8 MiB")
	}
	disposition := mime.FormatMediaType("attachment", map[string]string{"filename": entry.Name})
	if disposition == "" {
		disposition = "attachment"
	}
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	w.Header().Set("Content-Disposition", disposition)
	http.ServeContent(w, r, "", entry.Added, bytes.NewReader(raw))
	return nil, 0, nil
}
func (e *engine) queuePut(w http.ResponseWriter, r *http.Request, id string) (any, int, error) {
	if err := queueIDError(id); err != nil {
		return nil, 0, err
	}
	var input struct {
		Content *string `json:"content"`
		Name    *string `json:"name"`
	}
	if err := readScheduleBody(w, r, &input); err != nil {
		return nil, 0, err
	}
	if input.Content == nil && input.Name == nil {
		return nil, 0, invalidRequest("Send content, name, or both.")
	}
	tag, err := queueOptionalTag(r)
	if err != nil {
		return nil, 0, err
	}
	defer e.queueStagingBegin()()
	for {
		e.mu.Lock()
		if e.queueFault != nil {
			fault := e.queueFault
			e.mu.Unlock()
			return nil, 0, queueUnavailableError(fault)
		}
		if err = queueCheckTag(e.queue, tag); err != nil {
			e.mu.Unlock()
			return nil, 0, err
		}
		entry, ok := queueFind(e.queue, id)
		revision, s := e.queue.Revision, e.s
		e.mu.Unlock()
		if !ok {
			return nil, 0, newScheduleError(http.StatusNotFound, "not_found", "This queue entry does not exist.")
		}
		raw := []byte(nil)
		if input.Content != nil {
			raw = []byte(*input.Content)
		} else {
			var tooLarge bool
			raw, tooLarge, err = readQueueAPIPrompt(s, entry)
			if err != nil {
				return nil, 0, err
			}
			if tooLarge {
				return nil, 0, newScheduleError(http.StatusRequestEntityTooLarge, "too_large", "The queued prompt is over 8 MiB.")
			}
		}
		name := entry.Name
		if input.Name != nil {
			name = *input.Name
		}
		candidate := queueCandidate{name: name, raw: raw, field: "content"}
		if err = validateQueuePrompt(candidate); err != nil {
			return nil, 0, err
		}
		staged, stageErr := queueStageExisting(s, raw, entry)
		if stageErr != nil {
			return nil, 0, stageErr
		}
		e.mu.Lock()
		if e.queueFault != nil {
			fault := e.queueFault
			e.mu.Unlock()
			removeQueueAPIPath(s, staged, "")
			return nil, 0, queueUnavailableError(fault)
		}
		if e.queue.Revision != revision {
			e.mu.Unlock()
			removeQueueAPIPath(s, staged, "")
			if tag != "" {
				return nil, 0, newScheduleError(http.StatusPreconditionFailed, "queue_changed", "The queue changed. Read it again and merge your change.")
			}
			continue
		}
		next := cloneQueue(e.queue)
		for i := range next.Entries {
			if next.Entries[i].ID != id {
				if foldedName(next.Entries[i].Name) == foldedName(name) {
					e.mu.Unlock()
					removeQueueAPIPath(s, staged, "")
					issue := newScheduleError(http.StatusConflict, "name_taken", "Another queued prompt has this name.")
					issue.Fields = map[string]string{"name": issue.Message}
					return nil, 0, issue
				}
				continue
			}
			next.Entries[i].Name, next.Entries[i].Title = name, promptTitle(raw)
			next.Entries[i].Digest, next.Entries[i].Bytes = digest(raw), int64(len(raw))
		}
		next.Revision = newQueueRevision()
		if err = queueCheck(next); err == nil {
			err = e.queueReplace(next, id, staged)
		}
		q := cloneQueue(e.queue)
		e.mu.Unlock()
		removeQueueAPIPath(s, staged, "")
		if err != nil {
			return nil, 0, err
		}
		view, _ := queueEntryViewOf(s, q, id)
		queueSetTag(w, q)
		return view, 0, nil
	}
}
func (e *engine) queueDelete(w http.ResponseWriter, r *http.Request, id string) (any, int, error) {
	if err := queueIDError(id); err != nil {
		return nil, 0, err
	}
	var input struct{}
	if err := readScheduleBody(w, r, &input); err != nil {
		return nil, 0, err
	}
	tag, err := queueOptionalTag(r)
	if err != nil {
		return nil, 0, err
	}
	e.mu.Lock()
	if e.queueFault != nil {
		fault := e.queueFault
		e.mu.Unlock()
		return nil, 0, queueUnavailableError(fault)
	}
	if err = queueCheckTag(e.queue, tag); err != nil {
		e.mu.Unlock()
		return nil, 0, err
	}
	if _, ok := queueFind(e.queue, id); !ok {
		e.mu.Unlock()
		return nil, 0, newScheduleError(http.StatusNotFound, "not_found", "This queue entry does not exist.")
	}
	folders, err := e.queueDrop([]string{id})
	q, s := cloneQueue(e.queue), e.s
	e.mu.Unlock()
	if err != nil {
		return nil, 0, err
	}
	for _, folder := range folders {
		removeQueueAPIPath(s, folder, id)
	}
	queueSetTag(w, q)
	return queueView(s, q), 0, nil
}
func (e *engine) queueImportAPI(w http.ResponseWriter, r *http.Request, _ string) (any, int, error) {
	var input struct {
		Source string `json:"source"`
	}
	if err := readScheduleBody(w, r, &input); err != nil {
		return nil, 0, err
	}
	added, _, err := e.queueImport(input.Source, "import", "api", time.Now())
	if err != nil {
		return nil, 0, err
	}
	e.mu.Lock()
	q, s := cloneQueue(e.queue), e.s
	e.mu.Unlock()
	views := make([]queueEntryView, 0, len(added))
	for _, entry := range added {
		view, _ := queueEntryViewOf(s, q, entry.ID)
		views = append(views, view)
	}
	queueSetTag(w, q)
	return map[string]any{"entries": views, "queue": queueView(s, q)}, 0, nil
}
