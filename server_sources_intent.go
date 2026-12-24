package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

const removalVersion = 1

// sourceRemoval is the note of a removal that goes on. The removal writes the
// settings, the queue and the runs one after the other, and a crash between two
// of them would lose what the user chose for the queued prompts. So the note is
// written before the first of them and removed after the last, and a start that
// finds one does the rest.
type sourceRemoval struct {
	Version int    `json:"version"`
	Source  string `json:"source"`
	Queued  string `json:"queued"`
	// QueueRevision is the queue that the choice is for. Any other one was
	// written by the removal or after it.
	QueueRevision string `json:"queue_revision"`
}

// removalStep is called after each write of a removal. Tests stop there.
var removalStep = func(string) {}

func removalPath(s *settings) string {
	return filepath.Join(s.folder("results"), ".source-removal.json")
}

func writeRemoval(s *settings, removal sourceRemoval) error {
	removal.Version = removalVersion
	b, err := json.MarshalIndent(removal, "", "  ")
	if err == nil {
		err = atomic(removalPath(s), b, 0600)
	}
	if err != nil {
		return fmt.Errorf("note the removal: %w", err)
	}
	return nil
}

func deleteRemoval(s *settings) error {
	err := os.Remove(removalPath(s))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err == nil {
		err = syncFolder(filepath.Dir(removalPath(s)))
	}
	return err
}

// unfinishedRemoval is the removal that a crash cut off, or nil. When the source
// is in the settings, the crash came before anything was removed, or the source
// was added again since. Either way there is nothing to do for this one.
func (e *engine) unfinishedRemoval() (*sourceRemoval, error) {
	b, err := os.ReadFile(removalPath(e.s))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	var removal sourceRemoval
	if err == nil {
		err = json.Unmarshal(b, &removal)
	}
	if err == nil && (removal.Version != removalVersion || removal.Source == "" || removal.Source == defaultSourceID) {
		err = errors.New("it names no removal")
	}
	if err != nil {
		return nil, fmt.Errorf("read %s, which says what happens to the queued prompts of a removed source: %w", removalPath(e.s), err)
	}
	if _, exists := e.s.sourceNamed(removal.Source); exists {
		return nil, deleteRemoval(e.s)
	}
	return &removal, nil
}

// replayRemovalRuns detaches the unfinished runs from the removed source. A run
// that cannot be saved stops the engine, as any other does.
func (e *engine) replayRemovalRuns(removal *sourceRemoval) error {
	for _, r := range e.runs {
		steps := attachedSteps(r, removal.Source)
		for _, step := range steps {
			step.Detached = true
		}
		if len(steps) > 0 {
			if err := e.persist(r); err != nil {
				return err
			}
		}
	}
	return nil
}

// replayRemovalQueue does with the queued prompts what was chosen, unless that
// is done.
func (e *engine) replayRemovalQueue(removal *sourceRemoval) error {
	if e.queue.Revision != removal.QueueRevision {
		return nil
	}
	next, _, err := e.queueWithoutSource(removal.Source, sourceDeleteInput{Queued: removal.Queued, QueueRevision: removal.QueueRevision})
	if err != nil || next == e.queue {
		return err
	}
	if err = writeQueue(e.s, next); err != nil {
		return err
	}
	e.queue = next // The sweep after this removes the copies of dropped prompts.
	return nil
}

// attachedSteps are the steps of an unfinished run that still belong to source id.
func attachedSteps(r *run, id string) []*step {
	if !r.Finished.IsZero() {
		return nil
	}
	var steps []*step
	for _, step := range r.Steps {
		if step.Source == id && !step.Detached {
			steps = append(steps, step)
		}
	}
	return steps
}
