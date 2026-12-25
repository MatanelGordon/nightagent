package main

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Starting a run takes the queue, and with it the waiting files of every source
// that is taken by name. The plan names both. It only reads the sources: the
// collection of a real start claims files and settles earlier claims.

// startFile is a waiting file that a start would take by its name.
type startFile struct{ source, file, digest string }

func (e *engine) planStart(ctx context.Context) (*plannedChange, error) {
	e.mu.Lock()
	q, s, owner, fault := cloneQueue(e.queue), e.s, e.slotOwner(), e.queueFault
	e.mu.Unlock()
	if fault != nil {
		return nil, queueUnavailableError(fault)
	}
	if owner != nil {
		return nil, toolFail("run_active", toolNext["run_active"], "Run %s is active, and only one runs at a time.", owner.ID)
	}
	named, warnings, err := e.namedFiles(ctx)
	if err != nil {
		return nil, err
	}
	total := len(q.Entries) + len(named)
	if total == 0 {
		return nil, toolFail("nothing_scheduled", toolNext["nothing_scheduled"], "The queue is empty, and no waiting file is named for a start.")
	}
	change := &plannedChange{warnings: warnings, steps: []string{fmt.Sprintf("Start a run now with %s.", plural(total, "prompt", "prompts"))}}
	if len(q.Entries) > 0 {
		var entries []string
		for _, view := range queueEntryViews(s, q) {
			entries = append(entries, view.Label+" "+view.Name)
		}
		change.steps = append(change.steps, "From the queue: "+namesInLine(entries)+".")
	}
	if len(named) > 0 {
		var files []string
		for _, file := range named {
			files = append(files, file.source+"/"+file.file)
		}
		change.steps = append(change.steps, "Waiting files taken by their names: "+namesInLine(files)+".")
	}
	change.do = func(ctx context.Context) (map[string]any, error) {
		now, _, err := e.namedFiles(ctx)
		if err != nil {
			return nil, err
		}
		if !slices.Equal(now, named) {
			return nil, errPlanChanged("the waiting files changed")
		}
		return e.startPlanned(q, named)
	}
	return change, nil
}

func namesInLine(names []string) string {
	const most = 30
	if len(names) > most {
		return strings.Join(names[:most], ", ") + fmt.Sprintf(" and %d more", len(names)-most)
	}
	return strings.Join(names, ", ")
}

// namedFiles are the waiting files that a start takes by their names, in the
// order of the sources, with a warning for each that would keep its source out.
func (e *engine) namedFiles(ctx context.Context) (files []startFile, warnings []string, err error) {
	for _, src := range e.currentSources().list {
		config := src.Config()
		if !config.Enabled || !config.ScheduleByName {
			continue
		}
		items, err := e.waitingFiles(ctx, config.ID)
		if err != nil {
			return nil, nil, queueSourceError(err)
		}
		for _, item := range items {
			switch {
			case item.parsed.Ignored || item.Queued:
			case item.Issue != "" || item.FilesIssue != "":
				warnings = append(warnings, fmt.Sprintf("%s in source %s cannot run (%s), so the start leaves this source out.", item.Name, config.ID, strings.TrimSuffix(item.Issue+item.FilesIssue, ".")))
			default:
				files = append(files, startFile{config.ID, item.Name, digest(item.parsed.Raw)})
			}
		}
	}
	return files, warnings, nil
}

// startPlanned starts the run and says what it took. Between the last look and
// the start a source can still change; the answer names the difference.
func (e *engine) startPlanned(q *queueState, named []startFile) (map[string]any, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := queueCheckTag(e.queue, q.Revision); err != nil {
		return nil, planIssue(err)
	}
	r, err := e.trigger("manual", time.Now())
	if err != nil {
		return nil, startAPIError(err)
	}
	planned := map[string]bool{}
	for _, entry := range q.Entries {
		planned[entry.ID] = true
	}
	for _, file := range named {
		planned[canonicalWaitingSource(file.source)+"/"+file.file] = true
	}
	steps, extra := []string{}, []string{}
	for _, p := range r.Steps {
		steps = append(steps, p.Name)
		key := p.Entry
		if key == "" {
			key = canonicalWaitingSource(p.Source) + "/" + p.sourceFile()
		}
		if !planned[key] {
			extra = append(extra, p.Name)
		}
		delete(planned, key)
	}
	result := map[string]any{"run": r.ID, "steps": steps}
	if len(extra) > 0 {
		result["not_in_the_plan"] = extra
	}
	if len(planned) > 0 {
		result["left_out"] = len(planned)
	}
	return result, nil
}
