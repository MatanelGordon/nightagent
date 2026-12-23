package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)
type queueHandler func(http.ResponseWriter, *http.Request, string) (any, int, error)
type queueEntryView struct { queueEntry; Label string `json:"label"`; Last bool `json:"last"`; Links map[string]string `json:"links"` }
type queueChainView struct { ID string `json:"id"`; Entries []string `json:"entries"` }
type queueListView struct { Revision string `json:"revision"`; Chains []queueChainView `json:"chains"`; Entries []queueEntryView `json:"entries"`; ByName map[string]any `json:"by_name"`; Issue any `json:"issue"` }
type queueHistoryInput struct { Run string `json:"run"`; Step string `json:"step"`; Content *string `json:"content"` }
type queueHistoryStepsInput struct { Run string `json:"run"`; Steps []string `json:"steps"` }
type queuePostInput struct { Name string `json:"name"`; Content *string `json:"content"`; Source string `json:"source"`; File string `json:"file"`; History *queueHistoryInput `json:"history"`; HistorySteps *queueHistoryStepsInput `json:"history_steps"`; After []string `json:"after"`; NewChain bool `json:"new_chain"`; DryRun bool `json:"dry_run"` }
type queueCandidate struct { name, from, source, file, chain, field string; parents []string; raw []byte; rerun *rerunOf }
type queueBuild struct { next *queueState; entries []queueEntry; raws [][]byte }
func (e *engine) queueAPI(w http.ResponseWriter, r *http.Request, parts []string) {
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
	case len(parts) == 0: return map[string]queueHandler{"GET": e.queueList, "POST": e.queueAdd}, ""
	case len(parts) == 1 && parts[0] == "waiting": return map[string]queueHandler{"GET": e.queueWaiting}, ""
	case len(parts) == 1 && parts[0] == "import": return map[string]queueHandler{"POST": e.queueImportAPI}, ""
	case len(parts) == 1: return map[string]queueHandler{"GET": e.queueRead, "PUT": e.queuePut, "DELETE": e.queueDelete}, parts[0]
	case len(parts) == 2 && parts[1] == "raw": return map[string]queueHandler{"GET": e.queueRaw}, parts[0]
	}
	return nil, ""
}
func (e *engine) queueUnavailable() error { e.mu.Lock(); defer e.mu.Unlock(); if e.queueFault == nil { return nil }; return queueUnavailableError(e.queueFault) }
func queueUnavailableError(err error) error { issue := newScheduleError(http.StatusServiceUnavailable, "queue_unavailable", "The queue is unavailable: "+err.Error()); issue.Retryable = true; return issue }
func queueOptionalTag(r *http.Request) (string, error) { if len(r.Header.Values("If-Match")) == 0 { return "", nil }; return requiredTag(r) }
func queueCheckTag(q *queueState, tag string) error { if tag == "" || q.Revision == tag { return nil }; return newScheduleError(http.StatusPreconditionFailed, "queue_changed", "The queue changed. Read it again and merge your change.") }
func queueSetTag(w http.ResponseWriter, q *queueState) { w.Header().Set("ETag", `"`+q.Revision+`"`) }
func queueEntryViews(s *settings, q *queueState) []queueEntryView {
	labels, last := queueLabels(q), queueLast(q)
	base, views := s.str("server", "base_path"), make([]queueEntryView, 0, len(q.Entries))
	for _, entry := range q.Entries { views = append(views, queueEntryView{entry, labels[entry.ID], last[entry.ID], map[string]string{"raw": base + "/api/queue/" + entry.ID + "/raw"}}) }
	return views
}
func queueEntryViewOf(s *settings, q *queueState, id string) (queueEntryView, bool) { for _, view := range queueEntryViews(s, q) { if view.ID == id { return view, true } }; return queueEntryView{}, false }
func queueView(s *settings, q *queueState) queueListView {
	chains := make([]queueChainView, 0, len(q.Chains))
	for _, chain := range q.Chains {
		view := queueChainView{ID: chain, Entries: []string{}}
		for _, entry := range q.Entries {
			if entry.Chain == chain { view.Entries = append(view.Entries, entry.ID) }
		}
		chains = append(chains, view)
	}
	return queueListView{
		Revision: q.Revision, Chains: chains, Entries: queueEntryViews(s, q),
		ByName: map[string]any{"source": "", "waiting": waitingPromptCount(s.folder("inbox"))}, Issue: nil,
	}
}
func (e *engine) queueList(w http.ResponseWriter, _ *http.Request, _ string) (any, int, error) { e.mu.Lock(); q, s := cloneQueue(e.queue), e.s; e.mu.Unlock(); queueSetTag(w, q); return queueView(s, q), 0, nil }
func validQueueName(name string) bool { return safeName(name) && strings.HasSuffix(strings.ToLower(name), ".md") && len(name) <= 200 }
func queueNameError(name string) error { if validQueueName(name) { return nil }; issue := invalidRequest("Use a non-hidden Markdown file name of at most 200 bytes, without a folder path."); issue.Fields = map[string]string{"name": issue.Message}; return issue }
func validateQueuePrompt(candidate queueCandidate) error {
	if err := queueNameError(candidate.name); err != nil { return err }
	if len(candidate.raw) > maxRequestBytes { return newScheduleError(http.StatusRequestEntityTooLarge, "too_large", "The prompt is over 8 MiB.") }
	parsed := parsePrompt(snapshotPattern, "0"+candidate.name, candidate.raw)
	if parsed.Issue == "" { return nil }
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
func (e *engine) prepareQueuePost(input queuePostInput) ([]queueCandidate, error) {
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
		raw, _, err := e.readWaitingPrompt(input.Source, input.File)
		if err != nil {
			return nil, err
		}
		name := input.Name
		if name == "" {
			name = input.File
		}
		candidate := queueCandidate{name: name, from: "source", source: input.Source, file: input.File, raw: raw, field: "file"}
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
	return []queueCandidate{candidate}, validateQueuePrompt(candidate)
}
func (e *engine) prepareHistoryCandidates(ref queueHistoryStepsInput) ([]queueCandidate, error) {
	if !safeName(ref.Run) {
		return nil, invalidRequest("Invalid run name.")
	}
	if len(ref.Steps) == 0 {
		return nil, invalidRequest("history_steps.steps must not be empty.")
	}
	seen := map[string]bool{}
	for _, name := range ref.Steps {
		if seen[name] {
			return nil, invalidRequest("history_steps.steps must not contain duplicates.")
		}
		seen[name] = true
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
		for i, current := range r.Steps {
			if current.Name == name {
				for _, parent := range parents[i] {
					candidate.parents = append(candidate.parents, r.Steps[parent].Name)
				}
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
		return queueBuild{next: next, entries: []queueEntry{entry}, raws: [][]byte{candidates[0].raw}}, nil
	}

	ids, chains := map[string]string{}, map[string]string{}
	build := queueBuild{raws: make([][]byte, 0, len(candidates))}
	for _, candidate := range candidates {
		chain := chains[candidate.chain]
		if chain == "" {
			chain = queueNewChain(next)
			chains[candidate.chain] = chain
		}
		var after []string
		for _, parent := range candidate.parents {
			if id := ids[parent]; id != "" {
				after = append(after, id)
			}
		}
		entry := newQueueAPIEntry(next, candidate, chain, after)
		var err error
		next, err = queueWith(next, entry)
		if err != nil {
			return queueBuild{}, err
		}
		ids[candidate.rerun.Step] = entry.ID
		build.entries, build.raws = append(build.entries, entry), append(build.raws, candidate.raw)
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
	candidates, err := e.prepareQueuePost(input)
	if err != nil {
		return nil, 0, err
	}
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
		if input.DryRun {
			queueSetTag(w, build.next)
			return queueAddAnswer(s, build.next, build.entries), http.StatusOK, nil
		}
		staged := map[string]string{}
		for i, entry := range build.entries {
			staged[entry.ID], err = queueStage(s, build.raws[i])
			if err != nil {
				removeQueueAPIStages(s, staged)
				return nil, 0, err
			}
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
func removeQueueAPIStages(s *settings, staged map[string]string) { for _, path := range staged { removeQueueAPIPath(s, path, "") } }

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
	raw, err := io.ReadAll(io.LimitReader(f, maxRequestBytes+1))
	if err != nil {
		return nil, before, err
	}
	if len(raw) > maxRequestBytes {
		return nil, before, newScheduleError(http.StatusRequestEntityTooLarge, "too_large", "The waiting prompt is over 8 MiB.")
	}
	return raw, after, nil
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
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	after, err := f.Stat()
	if err != nil || !after.Mode().IsRegular() || !os.SameFile(before, after) {
		f.Close()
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
	defer f.Close()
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
func queueFind(q *queueState, id string) (queueEntry, bool) { for _, entry := range q.Entries { if entry.ID == id { return entry, true } }; return queueEntry{}, false }
func queueIDError(id string) error { if queueIDPattern.MatchString(id) { return nil }; return invalidRequest("Invalid queue entry ID.") }
func (e *engine) queueRead(w http.ResponseWriter, _ *http.Request, id string) (any, int, error) {
	if err := queueIDError(id); err != nil { return nil, 0, err }
	e.mu.Lock()
	q, s := cloneQueue(e.queue), e.s
	e.mu.Unlock()
	entry, ok := queueFind(q, id)
	if !ok { return nil, 0, newScheduleError(http.StatusNotFound, "not_found", "This queue entry does not exist.") }
	raw, tooLarge, err := readQueueAPIPrompt(s, entry)
	if err != nil { return nil, 0, err }
	view, _ := queueEntryViewOf(s, q, id)
	parsed := prompt{}
	if !tooLarge { parsed = parsePrompt(snapshotPattern, "0"+entry.Name, raw) }
	detail := struct {
		queueEntryView
		Content  any       `json:"content"`
		UTF8     bool      `json:"utf8"`
		Digest   string    `json:"digest"`
		Options  overrides `json:"options"`
		TooLarge bool      `json:"too_large,omitempty"`
	}{queueEntryView: view, UTF8: !tooLarge && utf8.Valid(raw), Digest: entry.Digest, Options: parsed.Options, TooLarge: tooLarge}
	if detail.UTF8 { detail.Content = string(raw) }
	queueSetTag(w, q)
	return detail, 0, nil
}
func (e *engine) queueRaw(w http.ResponseWriter, r *http.Request, id string) (any, int, error) {
	if err := queueIDError(id); err != nil { return nil, 0, err }
	e.mu.Lock()
	q, s := cloneQueue(e.queue), e.s
	e.mu.Unlock()
	entry, ok := queueFind(q, id)
	if !ok { return nil, 0, newScheduleError(http.StatusNotFound, "not_found", "This queue entry does not exist.") }
	raw, tooLarge, err := readQueueAPIPrompt(s, entry)
	if err != nil { return nil, 0, err }
	if tooLarge { return nil, 0, errors.New("queued prompt is over 8 MiB") }
	disposition := mime.FormatMediaType("attachment", map[string]string{"filename": entry.Name})
	if disposition == "" { disposition = "attachment" }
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
		staged, stageErr := queueStage(s, raw)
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
type queueWaitingView struct { Name string `json:"name"`; Bytes int64 `json:"bytes"`; Modified time.Time `json:"modified"`; Title string `json:"title"`; Issue string `json:"issue"`; Queued bool `json:"queued"`; parsed prompt }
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
