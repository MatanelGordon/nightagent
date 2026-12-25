package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Starting a run takes the queue, and with it the waiting files of every source
// that is taken by name. The plan names both. It only reads the sources: the
// collection of a real start claims files and settles earlier claims.

// startFile is a waiting file that a start would take by its name.
type startFile struct {
	source, file, digest string
	files                string // how many files travel with it, and their size
}

func filesInWords(count int, bytes int64) string {
	return fmt.Sprintf("%d files, %d bytes", count, bytes)
}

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
			files = append(files, orDefault(file.source)+"/"+file.file)
		}
		change.steps = append(change.steps, "Waiting files taken by their names: "+namesInLine(files)+".")
	}
	change.do = func(context.Context) (map[string]any, error) { return e.startPlanned(q, named) }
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
		var usable []startFile
		whole := true
		for _, item := range items {
			switch {
			case item.parsed.Ignored || item.Queued:
			case item.Issue != "" || item.FilesIssue != "":
				whole = false
				warnings = append(warnings, fmt.Sprintf("%s in source %s cannot run (%s), so the start leaves this source out.", item.Name, config.ID, strings.TrimSuffix(item.Issue+item.FilesIssue, ".")))
			default:
				file := startFile{source: canonicalWaitingSource(config.ID), file: item.Name, digest: digest(item.parsed.Raw)}
				if item.Files != nil {
					file.files = filesInWords(item.Files["count"].(int), item.Files["bytes"].(int64))
				}
				usable = append(usable, file)
			}
		}
		if whole {
			files = append(files, usable...)
		}
	}
	return files, warnings, nil
}

// startPlanned starts the run with what the plan named and nothing else. The
// queue and the sources can change until the prompts are collected, so they are
// compared after that.
func (e *engine) startPlanned(q *queueState, named []startFile) (map[string]any, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := queueCheckTag(e.queue, q.Revision); err != nil {
		return nil, planIssue(err)
	}
	r, err := e.triggerAgreed("manual", time.Now(), func(items []prompt) error {
		if err := queueCheckTag(e.queue, q.Revision); err != nil {
			return planIssue(err)
		}
		if !slices.Equal(collectedFiles(items), sortedFiles(named)) {
			return errPlanChanged("the waiting files changed")
		}
		return nil
	})
	var refused *toolError
	if errors.As(err, &refused) {
		return nil, refused
	}
	if err != nil {
		return nil, startAPIError(err)
	}
	steps := make([]string, 0, len(r.Steps))
	for _, p := range r.Steps {
		steps = append(steps, p.Name)
	}
	return map[string]any{"run": r.ID, "steps": steps}, nil
}

// collectedFiles are the prompts of a start that came from a source by name.
func collectedFiles(items []prompt) []startFile {
	var files []startFile
	for _, item := range items {
		if item.Entry != "" {
			continue
		}
		file := startFile{source: canonicalWaitingSource(item.Source), file: cmp.Or(item.File, item.Name), digest: digest(item.Raw)}
		if item.Files != nil {
			file.files = filesInWords(item.Files.Count, item.Files.Bytes)
		}
		files = append(files, file)
	}
	return sortedFiles(files)
}

func sortedFiles(files []startFile) []startFile {
	return slices.SortedFunc(slices.Values(files), func(a, b startFile) int {
		return cmp.Or(cmp.Compare(a.source, b.source), cmp.Compare(a.file, b.file))
	})
}
