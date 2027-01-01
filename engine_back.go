package main

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
)

// A step that made no attempt when the working hours close goes on in the
// chain: it becomes a prompt at the front of the chain, with its links, and
// starts in the next working hours by the rule of the chain. In its run it
// ends as "moved", which nothing can retry, so it never runs twice.
//
// The chain is written first and the run second. A stop between the two
// leaves a prompt that names its step (WentOn) and a step that has not ended:
// the next tick finds the prompt and only ends the step.

// goesOn says whether the steps of r go on in the chain: the chain or Run now
// made it. A recurring run keeps its own rule.
func goesOn(r *run) bool { return r.Origin == nil && !startedDirectly(r.Trigger) }

// backToChain ends the steps back of r, which made no attempt before the stop
// time. When the chain cannot take them, they end as not started and wait for
// a person, as every such step did before.
func (e *engine) backToChain(r *run, back []int, now time.Time) {
	save := func() error { return e.persist(r) }
	ids, err := e.chainTakesBack(r, back, now)
	for _, i := range back {
		p, saved := r.Steps[i], false
		if err != nil {
			saved = endNotStarted(r, p, save, "stop time reached, and the chain could not take the step back: "+err.Error(), now)
		} else {
			saved = transition(r, p, change{event: stepMoved, state: "moved", note: "The working hours closed before it started", message: stepTitle(p) + " made no attempt before the working hours closed, so it went on in the chain", fields: fields{"chain": p.Chain, "stop_at": r.Stop.UTC(), "entry": ids[p.Name]}, save: save}, now)
		}
		if !saved {
			return
		}
	}
}

// endNotStarted ends a step that made no attempt before the stop time of its
// run, and answers whether that was saved.
func endNotStarted(r *run, p *step, save func() error, why string, now time.Time) bool {
	return transition(r, p, change{event: stepNotStarted, state: "not_started", note: "Past configured stop time", message: stepTitle(p) + " did not start, because the stop time of the run came first", fields: fields{"chain": p.Chain, "stop_at": r.Stop.UTC(), "err": why}, save: save}, now)
}

// chainTakesBack puts the steps back of r at the front of the chain, and
// gives the prompt of each by the name of its step. A step whose prompt is in
// the chain already, from before a stop of NightAgent, is not added again.
func (e *engine) chainTakesBack(r *run, back []int, now time.Time) (map[string]string, error) {
	if e.queueFault != nil {
		return nil, queueUnavailableError(e.queueFault)
	}
	next, ids := cloneQueue(e.queue), map[string]string{}
	for _, entry := range next.Entries {
		if entry.WentOn != nil && entry.WentOn.Run == r.ID {
			ids[entry.WentOn.Step] = entry.ID
		}
	}
	names, roots := map[string]bool{}, map[string]bool{}
	for i := range next.Entries {
		entry := &next.Entries[i]
		// What waited for a step of the run waits for its prompt in the chain.
		entry.AfterSteps = slices.DeleteFunc(entry.AfterSteps, func(ref stepRef) bool {
			moves := ref.Run == r.ID && slices.ContainsFunc(back, func(at int) bool { return r.Steps[at].Name == ref.Step })
			if moves {
				entry.After = append(entry.After, "step:"+ref.Step)
			}
			return moves
		})
		names[foldedName(entry.Name)] = true
		roots[entry.Chain] = roots[entry.Chain] || len(entry.After) == 0
	}
	var added []queueEntry
	staged, lines, parents := map[string]string{}, map[string]string{}, runParents(r)
	for _, i := range back {
		p := r.Steps[i]
		if ids[p.Name] != "" {
			continue
		}
		entry, folder, err := e.promptOfStep(r, i, now)
		if err != nil {
			removeQueueAPIStages(e.s, staged)
			return nil, err
		}
		for slices.ContainsFunc(next.Entries, func(other queueEntry) bool { return other.ID == entry.ID }) || staged[entry.ID] != "" {
			entry.ID = newQueueRevision()
		}
		ids[p.Name], staged[entry.ID] = entry.ID, folder
		entry.Name = freePromptName(p.Name, names)
		names[foldedName(entry.Name)] = true
		// A step with several parents keeps them all, since it is told of every
		// answer. The only parent of a step, in its run or in an earlier one, is
		// dropped once it is done, and kept otherwise: the next run tells the step
		// of a parent that failed.
		join := len(parents[i])+len(p.AfterSteps) > 1
		for _, parent := range parents[i] {
			switch other := r.Steps[parent]; {
			case slices.Contains(back, parent):
				entry.After = append(entry.After, "step:"+other.Name)
			case join || other.Status != "done":
				entry.AfterSteps = append(entry.AfterSteps, stepRef{r.ID, other.Name})
			}
		}
		for _, ref := range p.AfterSteps {
			if link := e.stepLink(ref); link.status != "gone" && (join || link.status != "done") {
				entry.AfterSteps = append(entry.AfterSteps, ref)
			}
		}
		// A line keeps its letter unless another line of the chain has it.
		if lines[p.Chain] == "" {
			lines[p.Chain] = p.Chain
			if roots[p.Chain] {
				lines[p.Chain] = queueNewChain(&queueState{Chains: slices.AppendSeq(slices.Clone(next.Chains), maps.Values(lines))})
			}
		}
		entry.Chain = lines[p.Chain]
		added = append(added, entry)
	}
	if len(added) == 0 {
		return ids, nil
	}
	next.Entries = append(added, next.Entries...)
	for i := range next.Entries {
		for at, parent := range next.Entries[i].After {
			if name, moved := strings.CutPrefix(parent, "step:"); moved {
				next.Entries[i].After[at] = ids[name]
			}
		}
	}
	for _, entry := range added {
		if !slices.Contains(next.Chains, entry.Chain) {
			next.Chains = append([]string{entry.Chain}, next.Chains...)
		}
	}
	queueSettleLines(next)
	next.Revision = newQueueRevision()
	if err := e.queueCommit(next, staged); err != nil {
		removeQueueAPIStages(e.s, staged)
		return nil, err
	}
	return ids, nil
}

// promptOfStep is step i of r as a prompt of the chain, with the copy of its
// text and files that the archive of the run keeps, staged in folder.
func (e *engine) promptOfStep(r *run, i int, now time.Time) (entry queueEntry, folder string, err error) {
	p := r.Steps[i]
	raw, _, err := historyCopy(e.s, r.ID, p.Name, 0)
	if err != nil {
		return entry, "", fmt.Errorf("the copy of %s cannot be read: %w", p.Name, err)
	}
	files := ""
	if p.Files != nil {
		if files, err = archivedFilesDir(e.s, r.ID, p.Name); err != nil {
			return entry, "", err
		}
	}
	folder, manifest, err := queueStageFiles(e.s, raw, files, limitsOf(e.s))
	if err != nil {
		return entry, "", err
	}
	entry = queueEntry{ID: newQueueRevision(), Title: promptTitle(raw), Digest: digest(raw), Bytes: int64(len(raw)), Added: now.UTC(), From: "run",
		Source: p.Source, File: p.File, RerunOf: p.RerunOf, Files: manifest, Detached: p.Detached, WentOn: &stepRef{r.ID, p.Name}, RequiresSuccess: p.requiresSuccess()}
	if number := stepNumber(r, i); number > 1 {
		entry.Number = number
	}
	line := lineOf(r, p)
	entry.Line = &line
	return entry, folder, nil
}
