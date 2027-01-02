package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"
)

// History is the archive that every run already writes, archive/<run>/<step>,
// together with run.json: an entry is a step whose run still has its copies.
// There is no second store to repair after a crash, and the archives of
// earlier releases are history too. The copies go history.keep_days after
// their run ended (history_sweep.go). The helpers below serve the list, the
// scheduling queue's history entries and Put back (history_enqueue.go), which
// call them and never change them. The caller holds e.mu unless a comment
// says otherwise.

const (
	// historySinceFile, in folders.results, says when this release first looked
	// at history. A run that ended before keeps its copies keep_days from then.
	historySinceFile = ".history-since"
	// historyTitleBytes is the most of a copy that the list reads for its title.
	historyTitleBytes = 4 << 10
	// historyTitleChars is the most characters of a title.
	historyTitleChars = 120
)

// pastPrompt is one entry of the history list: a step whose prompt copy the
// archive keeps. The lock gives everything but Prompt, Bytes and Title, which
// come from the copy afterwards (historyFill).
type pastPrompt struct {
	Run         string         `json:"run"`
	Step        string         `json:"step"`
	Chain       string         `json:"chain"`
	Slug        string         `json:"slug"`
	Trigger     string         `json:"trigger"`
	Schedule    string         `json:"schedule"`
	Source      string         `json:"source"`
	RerunOf     *rerunOf       `json:"rerun_of"`
	Status      string         `json:"status"`
	Attempts    int            `json:"attempts"`
	Started     *time.Time     `json:"started"`
	Finished    *time.Time     `json:"finished"`
	RunFinished *time.Time     `json:"run_finished"`
	Prompt      string         `json:"prompt"` // kept, or missing when the file is not there
	RemovesAt   *time.Time     `json:"removes_at"`
	Title       string         `json:"title"`
	Bytes       int64          `json:"bytes"`
	Report      string         `json:"report"`
	Page        bool           `json:"page"`
	Output      *outputState   `json:"output"`
	Publish     *publishState  `json:"publish,omitempty"`
	Links       pastLinks      `json:"links"`
	Files       *filesManifest `json:"files,omitempty"`
	Project     *stepProject   `json:"project,omitempty"` // as the step recorded it, also after the project is removed
}

// pastLinks are the pages of an entry, with server.base_path in front.
type pastLinks struct {
	Answer string `json:"answer,omitempty"`
	Report string `json:"report,omitempty"`
	Page   string `json:"page,omitempty"`
}

// pastPromptDetail is one entry with the text of its copy.
type pastPromptDetail struct {
	pastPrompt
	Content  *string   `json:"content"` // nil when the copy is not UTF-8 or over maxRequestBytes
	UTF8     bool      `json:"utf8"`
	TooLarge bool      `json:"too_large"`
	Digest   string    `json:"digest"`
	Options  overrides `json:"options"`
	Issue    string    `json:"issue"` // why it would not run with today's settings
}

// historySinceMu lets one look at a time read or write the marker, so that
// only the first look of this release writes it.
var historySinceMu sync.Mutex

// readHistorySince is replaceable so tests can stop a marker read without a
// platform FIFO standing in for the file.
var readHistorySince = os.ReadFile

// historySince reads results/.history-since, and writes now there when it is
// absent. The marker is on the share, so the caller must not hold e.mu.
func historySince(s *settings, now time.Time) (time.Time, error) {
	historySinceMu.Lock()
	defer historySinceMu.Unlock()
	path := filepath.Join(s.folder("results"), historySinceFile)
	b, err := readHistorySince(path)
	if errors.Is(err, fs.ErrNotExist) {
		b = []byte(now.UTC().Format(time.RFC3339))
		if err = atomic(path, b, 0600); err != nil {
			return time.Time{}, savedError(path, err)
		}
	}
	if err != nil {
		return time.Time{}, err
	}
	since, err := time.Parse(time.RFC3339, strings.TrimSpace(string(b)))
	if err != nil {
		return time.Time{}, fmt.Errorf("%s: %w", path, err)
	}
	return since, nil
}

// historyRemovesAt is when the copies of a run go: keep_days calendar days in
// schedule.timezone after the run ended, or after since when it ended before.
// The zero time means never: keep_days is 0 or the run has not ended.
func historyRemovesAt(r *run, since time.Time, s *settings) time.Time {
	days := s.integer("history", "keep_days")
	if days == 0 || r.Finished.IsZero() {
		return time.Time{}
	}
	from := r.Finished
	if since.After(from) {
		from = since
	}
	return from.In(s.zone).AddDate(0, 0, days)
}

// archivedPath is where a run keeps the copy of a step's prompt.
func archivedPath(s *settings, runID, step string) string {
	return filepath.Join(s.folder("archive"), runID, step)
}

// historyItem finds a step and reads its copy. Errors are *scheduleError: 400
// invalid_request, 404 not_found, 410 prompt_removed or 410 prompt_missing;
// any other error is the share's. It reads the file while the caller holds
// e.mu; a caller that can let go of the lock first calls historyStep, then
// historyCopy without the lock, as historyEnqueue does.
func (e *engine) historyItem(runID, stepName string) (*run, *step, []byte, error) {
	r, st, err := e.historyStep(runID, stepName)
	if err != nil {
		return nil, nil, nil, err
	}
	raw, _, err := historyCopy(e.s, runID, stepName, 0)
	if err != nil {
		return nil, nil, nil, err
	}
	return r, st, raw, nil
}

// historyStep finds a step whose copy the run still keeps, without reading it.
func (e *engine) historyStep(runID, stepName string) (*run, *step, error) {
	if !safeName(runID) || !safeName(stepName) {
		return nil, nil, invalidRequest("Invalid run or step name.")
	}
	r := e.getRun(runID)
	if r == nil {
		return nil, nil, newScheduleError(http.StatusNotFound, "not_found", "Run "+runID+" does not exist.")
	}
	st := r.getStep(stepName)
	if st == nil {
		return nil, nil, newScheduleError(http.StatusNotFound, "not_found", fmt.Sprintf("Run %s has no step %s.", runID, stepName))
	}
	if r.Archive != nil {
		return nil, nil, newScheduleError(http.StatusGone, "prompt_removed", fmt.Sprintf("The prompts of run %s were removed %d days after it ended (history.keep_days).", r.ID, r.Archive.KeepDays))
	}
	return r, st, nil
}

// openArchived opens the copy of a step. Tests count the copies it opens.
var openArchived = historyOpen

// historyOpen opens the copy of a step. It needs no lock.
func historyOpen(s *settings, runID, stepName string) (*os.File, fs.FileInfo, error) {
	return historyStoreOf(s).open(runID, stepName)
}

func (h historyFolder) open(runID, stepName string) (*os.File, fs.FileInfo, error) {
	if !safeName(runID) || !safeName(stepName) {
		return nil, nil, errRefused
	}
	path, err := filesResolve(h.root, runID+"/"+stepName)
	var issue *filesError
	if errors.As(err, &issue) {
		err = errRefused
	}
	var f *os.File
	if err == nil {
		f, err = os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	}
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, errRefused) {
		return nil, nil, newScheduleError(http.StatusGone, "prompt_missing", fmt.Sprintf("The copy of %s is not in the archive of run %s.", stepName, runID))
	}
	if err != nil {
		return nil, nil, err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	if !info.Mode().IsRegular() {
		f.Close()
		return nil, nil, newScheduleError(http.StatusGone, "prompt_missing", "The archived prompt is not a regular file.")
	}
	return f, info, nil
}

func archivedFilesDir(s *settings, run, step string) (string, error) {
	return historyStoreOf(s).filesDir(run, step)
}

// The run and its hidden container must be real directories too, even when
// the step itself looks like a directory through a replaced parent.
func (h historyFolder) filesDir(run, step string) (string, error) {
	if !safeName(run) || !safeName(step) {
		return "", &filesError{Why: "bad_name", Path: step}
	}
	path, err := filesResolve(h.root, run+"/.files/"+step)
	if errors.Is(err, fs.ErrNotExist) {
		return "", &filesError{Why: "unreadable", Path: step}
	}
	return path, err
}

// historyCopy reads the copy of a step, all of it, or its first limit bytes
// when limit is above 0, and gives its size. It needs no lock.
func historyCopy(s *settings, runID, stepName string, limit int64) ([]byte, int64, error) {
	f, info, err := openArchived(s, runID, stepName)
	if err != nil {
		return nil, 0, err
	}
	defer f.Close()
	var from io.Reader = f
	if limit > 0 {
		from = io.LimitReader(f, limit)
	}
	b, err := io.ReadAll(from)
	return b, info.Size(), err
}

// historyPrompt parses raw as a prompt called name: by chains.pattern when name
// matches it, otherwise its front matter and body only, with st.Chain, order 1
// and st.Slug, as the prompt.md of a recurring run is. Issue says why it
// cannot run with today's settings.
func historyPrompt(s *settings, name string, st *step, raw []byte) prompt {
	pattern := regexp.MustCompile(s.str("chains", "pattern"))
	if pattern.MatchString(name) {
		return parsePrompt(pattern, name, raw)
	}
	body, options, issue := parseMarkdown(raw)
	return prompt{Name: name, Chain: st.Chain, Order: 1, Slug: st.Slug, Body: body, Raw: raw, Options: options, Issue: issue}
}

// historyView is the entry of a step as run.json has it. It reads no file, so
// a list of any length costs no I/O under the lock. known says whether since
// could be read; without it no removal is due.
func historyView(s *settings, r *run, st *step, since time.Time, known bool) pastPrompt {
	entry := pastPrompt{
		Run: r.ID, Step: st.Name, Chain: st.Chain, Slug: st.Slug, Trigger: r.Trigger, Source: st.Source, RerunOf: st.RerunOf,
		Status: st.Status, Attempts: st.Attempts, Started: optionalTime(st.Started), Finished: optionalTime(st.Finished),
		RunFinished: optionalTime(r.Finished), Report: st.Report, Page: st.Page, Output: st.Output, Links: historyLinks(s, r, st), Files: st.Files, Project: st.Project,
	}
	if st.Publish != nil { // The entry is encoded without the lock, while a copy can change its state.
		publish := *st.Publish
		entry.Publish = &publish
	}
	if r.Origin != nil {
		entry.Schedule = r.Origin.ScheduleID
		if entry.Trigger == "" { // A recurring run from before this release.
			entry.Trigger = "recurring"
		}
	}
	if known {
		entry.RemovesAt = optionalTime(historyRemovesAt(r, since, s))
	}
	return entry
}

// historyLinks gives the answer once the step ended after an attempt, the
// report when it is ready and the page when the answer holds one.
func historyLinks(s *settings, r *run, st *step) pastLinks {
	file := func(folder, extension string) string {
		return s.str("server", "base_path") + "/" + folder + "/" + url.PathEscape(r.ID) + "/" + url.PathEscape(outputName(st.Name, extension))
	}
	var links pastLinks
	if terminal(st.Status) && st.Attempts > 0 {
		links.Answer = file("results", ".md")
	}
	if st.Report == "ready" {
		links.Report = file("responses", ".html")
	}
	if st.Page {
		links.Page = file("pages", ".html")
	}
	return links
}

// historyFill adds what the copy says to an entry: kept or missing, its size
// and its title. It reads at most historyTitleBytes, without the lock. Any
// other error is the share's, and the caller answers it as one.
func historyFill(s *settings, entry pastPrompt) (pastPrompt, error) {
	head, size, err := historyCopy(s, entry.Run, entry.Step, historyTitleBytes)
	var issue *scheduleError
	if errors.As(err, &issue) && issue.Code == "prompt_missing" {
		entry.Prompt = "missing"
		return entry, nil
	}
	if err != nil {
		return entry, err
	}
	entry.Prompt, entry.Bytes, entry.Title = "kept", size, historyTitle(head, size > int64(len(head)))
	return entry, nil
}

// historyTitle is the first line of the body that is not empty, after any
// front matter, without its leading #, as one line of at most
// historyTitleChars characters. cut says that head is only the start of the copy.
func historyTitle(head []byte, cut bool) string {
	if cut {
		head = historyWholeRunes(head)
	}
	lines := strings.Split(strings.ReplaceAll(strings.ToValidUTF8(string(head), "\uFFFD"), "\r\n", "\n"), "\n")
	if len(lines) > 1 && lines[0] == "---" { // Front matter, as parseMarkdown finds it.
		end := slices.Index(lines[1:], "---")
		if end < 0 {
			return ""
		}
		lines = lines[end+2:]
	} else {
		lines = append([]string{strings.TrimPrefix(lines[0], "\uFEFF")}, lines[1:]...)
	}
	for _, line := range lines {
		if title := strings.TrimSpace(oneLine(strings.TrimLeft(strings.TrimSpace(line), "#"))); title != "" {
			return cutText(title, historyTitleChars)
		}
	}
	return ""
}

// historyWholeRunes drops the last rune when a read cut it in two.
func historyWholeRunes(b []byte) []byte {
	for i := len(b) - 1; i >= 0 && i >= len(b)-utf8.UTFMax; i-- {
		if utf8.RuneStart(b[i]) {
			if utf8.FullRune(b[i:]) {
				return b
			}
			return b[:i]
		}
	}
	return b
}

// historyDetail is an entry with the text of its whole copy. It needs no
// lock: st is a copy of the step.
func historyDetail(s *settings, entry pastPrompt, st *step, raw []byte, size int64) pastPromptDetail {
	parsed := historyPrompt(s, st.sourceFile(), st, raw)
	head := raw[:min(len(raw), historyTitleBytes)]
	entry.Prompt, entry.Bytes, entry.Title = "kept", size, historyTitle(head, len(head) < len(raw))
	detail := pastPromptDetail{pastPrompt: entry, UTF8: utf8.Valid(raw), TooLarge: len(raw) > maxRequestBytes, Digest: digest(raw), Options: parsed.Options, Issue: parsed.Issue}
	if detail.UTF8 && !detail.TooLarge {
		text := string(raw)
		detail.Content = &text
	}
	return detail
}
