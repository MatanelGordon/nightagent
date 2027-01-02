package main

import (
	"path/filepath"
	"strings"
)

// A step that runs after a failed step is told so at the start of its
// session, and its report is told too. The text is fixed: no setting changes
// it. The error of the failed step is what a tool wrote, so it is cut and kept
// on one line.

const parentWhyBytes = 500

// parentEnd is a step that a step waits for and that failed.
type parentEnd struct {
	ref    stepRef
	status string
	why    string
}

// stepParents are the steps that p waits for, in its run and in earlier ones.
func stepParents(r *run, p *step) []stepRef {
	var parents []stepRef
	for i, step := range r.Steps {
		if step != p {
			continue
		}
		for _, parent := range runParents(r)[i] {
			parents = append(parents, stepRef{r.ID, r.Steps[parent].Name})
		}
		break
	}
	return append(parents, p.AfterSteps...)
}

// failedParents are those of parents that failed, each with why. The caller
// holds e.mu.
func (e *engine) failedParents(parents []stepRef) []parentEnd {
	var failed []parentEnd
	for _, ref := range parents {
		r := e.getRun(ref.Run)
		if r == nil {
			continue
		}
		if p := r.getStep(ref.Step); p != nil && p.Status == "failed" {
			failed = append(failed, parentEnd{ref, p.Status, cutLine(stepWhy(p), parentWhyBytes)})
		}
	}
	return failed
}

// cutMark ends a text that was cut.
const cutMark = " [cut]"

// cutLine is text on one line without control characters, cut at a character
// so that it is at most limit bytes with its mark.
func cutLine(text string, limit int) string {
	text = strings.Join(strings.Fields(oneLine(text)), " ")
	if len(text) > limit {
		text = string(validJoinPrefix([]byte(text), max(limit-len(cutMark), 0))) + cutMark
	}
	return text
}

// parentLine says how one step ended: "first failed: exit status 1".
func parentLine(end parentEnd) string {
	line := outputName(end.ref.Step, "") + " " + end.status
	if end.why != "" {
		line += ": " + end.why
	}
	return line
}

// parentNote tells a new session which steps before it failed, and where
// their answers are. It is "" when none failed.
func parentNote(s *settings, failed []parentEnd) (string, error) {
	if len(failed) == 0 {
		return "", nil
	}
	var note strings.Builder
	note.WriteString("Note from NightAgent: a step before this one failed, and this step runs anyway.\n")
	for _, end := range failed {
		answer, err := filepath.Abs(filepath.Join(s.folder("results"), end.ref.Run, outputName(end.ref.Step, ".md")))
		if err != nil {
			return "", err
		}
		note.WriteString("- " + parentLine(end) + "\n  Its answer, if it wrote one, is in " + answer + "\n")
	}
	note.WriteString("Decide what this means for your task before you go on.")
	return note.String(), nil
}

// withParentNote puts the parent note before what follows it in the preamble.
func withParentNote(s *settings, failed []parentEnd, after string) (string, error) {
	note, err := parentNote(s, failed)
	if err != nil || note == "" {
		return after, err
	}
	if after != "" {
		note += "\n\n" + after
	}
	return note, nil
}

// parentReportLines tell the report of a step which steps before it failed.
func parentReportLines(failed []parentEnd) string {
	var lines strings.Builder
	for _, end := range failed {
		lines.WriteString("Previous step: " + parentLine(end) + "\n")
	}
	return lines.String()
}
