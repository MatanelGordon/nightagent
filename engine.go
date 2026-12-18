package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
)

type event struct {
	At     time.Time `json:"at"`
	Status string    `json:"status"`
	Note   string    `json:"note,omitempty"`
}
type step struct {
	Name        string    `json:"name"`
	Chain       string    `json:"chain"`
	Slug        string    `json:"slug"`
	Status      string    `json:"status"`
	Session     string    `json:"session,omitempty"`
	Harness     string    `json:"harness,omitempty"`
	Attempts    int       `json:"attempts"`
	Failures    int       `json:"failures"`
	Waits       int       `json:"waits"`
	Started     time.Time `json:"started"`
	Finished    time.Time `json:"finished"`
	Next        time.Time `json:"next"`
	Events      []event   `json:"events"`
	Branch      string    `json:"branch,omitempty"`
	Commits     string    `json:"commits,omitempty"`
	StartCommit string    `json:"start_commit,omitempty"`
	Diff        string    `json:"diff,omitempty"`
	Report      string    `json:"report,omitempty"`
	ReportNext  time.Time `json:"report_next"`
	ReportAt    time.Time `json:"report_at"`      // when the report was last written
	Page        bool      `json:"page,omitempty"` // the answer holds an HTML page
	Options     overrides `json:"options"`
}
type run struct {
	ID       string    `json:"id"`
	Started  time.Time `json:"started"`
	Finished time.Time `json:"finished"`
	Stop     time.Time `json:"stop"`
	Cutoff   time.Time `json:"cutoff"`
	Paused   bool      `json:"paused"`
	Steps    []*step   `json:"steps"`
}
type job struct{ run, step string }
type engine struct {
	mu      sync.Mutex
	s       *settings
	pending *settings
	model   func(*settings) *reportModel
	runs    []*run
	workers map[job]context.CancelFunc
	reports map[job]bool
	lock    *os.File
	wake    chan struct{}
	done    chan struct{}
	stop    chan struct{}
	tasks   sync.WaitGroup
	fault   error
}

func openEngine(s *settings) (*engine, error) {
	if err := s.dirs(); err != nil {
		return nil, err
	}
	lock, err := os.OpenFile(filepath.Join(s.folder("results"), ".nightagent.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		lock.Close()
		return nil, fmt.Errorf("results directory is already owned by another NightAgent process: %w", err)
	}
	e := &engine{s: s, pending: s, model: newReportModel, lock: lock, workers: map[job]context.CancelFunc{}, reports: map[job]bool{}, wake: make(chan struct{}, 1), done: make(chan struct{}), stop: make(chan struct{})}
	if err = e.recover(); err != nil {
		lock.Close()
		return nil, err
	}
	go e.loop()
	return e, nil
}

func (e *engine) recover() error {
	entries, err := os.ReadDir(e.s.folder("results"))
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !entry.IsDir() || !safeName(entry.Name()) {
			continue
		}
		b, err := os.ReadFile(e.statePath(entry.Name()))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		var r run
		if err = json.Unmarshal(b, &r); err != nil {
			return fmt.Errorf("load %s: %w", entry.Name(), err)
		}
		if r.ID != entry.Name() {
			return fmt.Errorf("invalid run ID in %s", entry.Name())
		}
		for _, p := range r.Steps {
			if p.Status == "running" {
				transition(p, "queued", "Recovered after service restart", time.Now())
			}
			if p.Report == "generating" {
				p.Report = "queued"
			}
			if terminal(p.Status) {
				p.Page = resultHasPage(e.s, r.ID, p.Name)
			}
		}
		e.runs = append(e.runs, &r)
		if err = e.persist(&r); err != nil {
			return err
		}
		// An overview from an earlier release lacks the links to Claude's pages and raw output.
		if _, err = os.Stat(e.indexPath(&r)); err == nil {
			e.updateIndex(&r)
		}
	}
	slices.SortFunc(e.runs, func(a, b *run) int { return b.Started.Compare(a.Started) })
	return nil
}

func (e *engine) close() {
	close(e.stop)
	<-e.done
	e.mu.Lock()
	for _, cancel := range e.workers {
		cancel()
	}
	e.mu.Unlock()
	e.tasks.Wait()
	e.lock.Close()
}
func (e *engine) statePath(id string) string {
	return filepath.Join(e.s.folder("results"), id, ".state", "run.json")
}
func (e *engine) persist(r *run) error {
	b, err := json.MarshalIndent(r, "", "  ")
	if err == nil {
		err = atomic(e.statePath(r.ID), b, 0600)
	}
	if err != nil {
		e.fault = err
		log.Printf("persist %s: %v", r.ID, err)
	}
	return err
}
func (e *engine) notify() {
	select {
	case e.wake <- struct{}{}:
	default:
	}
}
func (e *engine) loop() {
	defer close(e.done)
	ticks := time.NewTicker(250 * time.Millisecond)
	defer ticks.Stop()
	for {
		select {
		case <-e.stop:
			return
		case <-ticks.C:
		case <-e.wake:
		}
		e.mu.Lock()
		e.dispatch(time.Now())
		e.mu.Unlock()
	}
}

func (e *engine) start(now time.Time) (*run, error) {
	if e.fault != nil {
		return nil, e.fault
	}
	for _, r := range e.runs {
		if r.Finished.IsZero() {
			return nil, errors.New("a run is already active")
		}
	}
	items, err := scanPrompts(e.s, e.s.folder("inbox"))
	if err != nil {
		return nil, err
	}
	id := now.In(e.s.zone).Format(e.s.str("folders", "run_id_format"))
	base := id
	for n := 2; ; n++ {
		_, resultsErr := os.Stat(filepath.Join(e.s.folder("results"), id))
		_, archiveErr := os.Stat(filepath.Join(e.s.folder("archive"), id))
		if errors.Is(resultsErr, os.ErrNotExist) && errors.Is(archiveErr, os.ErrNotExist) {
			break
		}
		if resultsErr != nil && !errors.Is(resultsErr, os.ErrNotExist) {
			return nil, resultsErr
		}
		if archiveErr != nil && !errors.Is(archiveErr, os.ErrNotExist) {
			return nil, archiveErr
		}
		id = fmt.Sprintf("%s-%d", base, n)
	}
	r := &run{ID: id, Started: now, Stop: e.s.deadline(now, e.s.str("schedule", "stop_after")), Cutoff: e.s.deadline(now, e.s.str("budget", "cutoff"))}
	for _, p := range items {
		if p.Ignored {
			continue
		}
		if p.Issue != "" {
			return nil, fmt.Errorf("%s: %s", p.Name, p.Issue)
		}
		r.Steps = append(r.Steps, &step{Name: p.Name, Chain: p.Chain, Slug: p.Slug, Options: p.Options, Status: "queued", Events: []event{{At: now, Status: "queued"}}})
	}
	if len(r.Steps) == 0 {
		return nil, errors.New("no runnable prompts in inbox")
	}
	archive := filepath.Join(e.s.folder("archive"), id)
	tmp, err := os.MkdirTemp(e.s.folder("archive"), ".snapshot-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	for _, p := range items {
		if !p.Ignored {
			if err = atomic(filepath.Join(tmp, p.Name), p.Raw, 0600); err != nil {
				return nil, err
			}
		}
	}
	if err = os.Rename(tmp, archive); err != nil {
		return nil, err
	}
	if err = os.MkdirAll(filepath.Dir(e.statePath(id)), 0750); err != nil {
		return nil, err
	}
	if err = os.MkdirAll(filepath.Join(e.s.folder("responses"), id), 0750); err != nil {
		return nil, err
	}
	if err = e.persist(r); err != nil {
		return nil, err
	}
	if e.s.str("folders", "snapshot") == "move" {
		for _, p := range items {
			if p.Ignored {
				continue
			}
			path := filepath.Join(e.s.folder("inbox"), p.Name)
			if current, err := os.ReadFile(path); err == nil && bytes.Equal(current, p.Raw) {
				if err = os.Remove(path); err != nil {
					log.Printf("retain inbox prompt %s: %v", p.Name, err)
				}
			}
		}
	}
	e.runs = append([]*run{r}, e.runs...)
	e.updateIndex(r)
	e.notify()
	return r, nil
}

func terminal(state string) bool {
	return slices.Contains([]string{"done", "failed", "skipped", "not_started", "canceled"}, state)
}
func transition(p *step, state, note string, at time.Time) {
	p.Status = state
	p.Events = append(p.Events, event{At: at, Status: state, Note: note})
	if terminal(state) {
		p.Finished = at
		p.Next = time.Time{}
	} else {
		p.Finished = time.Time{}
	}
}
func (e *engine) dispatch(now time.Time) {
	if e.fault != nil {
		return
	}
	for _, r := range e.runs {
		changed := false
		if r.Finished.IsZero() {
			chainState := map[string]string{}
			active := map[string]bool{}
			for _, p := range r.Steps {
				if p.Status == "running" || p.Status == "waiting_for_budget" || p.Status == "retrying" {
					active[p.Chain] = true
				}
			}
			allDone := true
			for _, p := range r.Steps {
				j := job{r.ID, p.Name}
				previous := chainState[p.Chain]
				if previous == "blocked" && p.Status == "not_started" {
					transition(p, "skipped", "Earlier step in this chain failed or was canceled", now)
					changed = true
				}
				if !terminal(p.Status) && e.workers[j] == nil {
					switch {
					case previous == "blocked":
						transition(p, "skipped", "Earlier step in this chain failed or was canceled", now)
						changed = true
					case p.Attempts == 0 && !r.Stop.IsZero() && !now.Before(r.Stop):
						transition(p, "not_started", "Past configured stop time", now)
						changed = true
					case !r.Stop.IsZero() && !now.Before(r.Stop):
						transition(p, "failed", "Execution window closed before the next attempt", now)
						e.queueReport(p)
						changed = true
					case p.Status == "waiting_for_budget" && !r.Cutoff.IsZero() && !now.Before(r.Cutoff):
						transition(p, "failed", "Budget retry cutoff reached", now)
						e.queueReport(p)
						changed = true
					case previous == "" && !r.Paused && !p.Next.After(now) && (active[p.Chain] || len(active) < e.s.integer("chains", "max_parallel_chains")):
						active[p.Chain] = true
						e.launch(r, p, now)
						changed = true
					}
				}
				switch p.Status {
				case "failed", "canceled", "skipped":
					chainState[p.Chain] = "blocked"
				case "not_started":
					if chainState[p.Chain] == "" {
						chainState[p.Chain] = "pending"
					}
				case "done":
				default:
					allDone = false
					if chainState[p.Chain] == "" {
						chainState[p.Chain] = "pending"
					}
				}
			}
			if allDone {
				r.Finished = now
				changed = true
			}
		}
		if changed {
			e.persist(r)
			e.updateIndex(r)
		}
		for _, p := range r.Steps {
			if e.s.str("report", "url") != "" && p.Report == "queued" && !p.ReportNext.After(now) && len(e.reports) < e.s.integer("report", "parallel") {
				e.launchReport(r, p)
			}
		}
	}
	scheduled := wall(now.In(e.s.zone), e.s.str("schedule", "start"))
	if slices.Contains(e.s.list("schedule", "days"), scheduled.Weekday().String()) && !now.Before(scheduled) && now.Sub(scheduled) < time.Minute {
		key := scheduled.Format(time.RFC3339)
		path := filepath.Join(e.s.folder("results"), ".last-schedule")
		b, _ := os.ReadFile(path)
		if string(b) != key {
			if err := atomic(path, []byte(key), 0600); err != nil {
				log.Print(err)
				return
			}
			if _, err := e.start(now); err != nil {
				log.Printf("scheduled start: %v", err)
			}
			e.cleanup(now)
		}
	}
}

func (e *engine) getRun(id string) *run {
	for _, r := range e.runs {
		if r.ID == id {
			return r
		}
	}
	return nil
}
func (r *run) getStep(name string) *step {
	for _, p := range r.Steps {
		if p.Name == name {
			return p
		}
	}
	return nil
}
func (e *engine) queueReport(p *step) {
	if !p.Options.SkipReport {
		p.Report = "queued"
		p.ReportNext = time.Time{}
	}
}
func resetStep(p *step, now time.Time) {
	p.Session = ""
	p.Harness = ""
	p.Attempts = 0
	p.Waits = 0
	p.Failures = 0
	p.Next = time.Time{}
	p.Started = time.Time{}
	p.Branch = ""
	p.Commits = ""
	p.StartCommit = ""
	p.Diff = ""
	p.Report = ""
	p.ReportNext = time.Time{}
	p.Page = false
	transition(p, "queued", "Requeued by operator", now)
}
func (e *engine) control(r *run, p *step, action string) error {
	now := time.Now()
	switch action {
	case "pause", "resume":
		if !r.Finished.IsZero() {
			return errors.New("run has finished")
		}
		r.Paused = action == "pause"
	case "cancel":
		if p == nil || terminal(p.Status) {
			return errors.New("step is already finished")
		}
		if cancel := e.workers[job{r.ID, p.Name}]; cancel != nil {
			cancel()
		}
		transition(p, "canceled", "Canceled by operator", now)
	case "retry", "rerun":
		if p == nil || !terminal(p.Status) {
			return errors.New("select a finished step")
		}
		for _, other := range e.runs {
			if other != r && other.Finished.IsZero() {
				return errors.New("another run is active")
			}
		}
		affected := []*step{p}
		after := false
		for _, q := range r.Steps {
			if q == p {
				after = true
				continue
			}
			if q.Chain != p.Chain {
				continue
			}
			if !terminal(q.Status) {
				return errors.New("wait for the chain to finish")
			}
			if !after && q.Status != "done" {
				return errors.New("requeue the first unfinished step in this chain")
			}
			if after && (action == "rerun" || q.Status == "skipped" || q.Status == "not_started") {
				affected = append(affected, q)
			}
		}
		for _, q := range affected {
			j := job{r.ID, q.Name}
			if e.workers[j] != nil || e.reports[j] {
				return errors.New("wait for the step worker or report to finish")
			}
		}
		for _, q := range affected {
			os.Remove(filepath.Join(e.s.folder("results"), r.ID, outputName(q.Name, ".md")))
			os.Remove(filepath.Join(e.s.folder("results"), r.ID, outputName(q.Name, ".diff")))
			os.Remove(filepath.Join(e.s.folder("responses"), r.ID, outputName(q.Name, ".html")))
			resetStep(q, now)
		}
		r.Finished = time.Time{}
		r.Stop = time.Time{}
		r.Cutoff = time.Time{}
		r.Paused = false
	case "report":
		if p == nil || !terminal(p.Status) || p.Attempts == 0 || e.reports[job{r.ID, p.Name}] {
			return errors.New("report is unavailable or already generating")
		}
		p.Report = "queued"
		p.ReportNext = time.Time{}
	default:
		return errors.New("unknown action")
	}
	if err := e.persist(r); err != nil {
		return err
	}
	e.updateIndex(r)
	e.notify()
	return nil
}
func outputName(name, extension string) string {
	return strings.TrimSuffix(name, filepath.Ext(name)) + extension
}
