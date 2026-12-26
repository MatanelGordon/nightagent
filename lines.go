package main

// A line of a run names the {branch} of its steps: chains.branch_pattern with
// the ID of the run and the letter of the line. A chain that grows keeps that
// name over any number of runs. A prompt carries on a line of a run when it
// waits only for steps of runs, the first of which names the line, as it also
// gives the letter and the number (carryOn); when it stayed in the chain
// behind a prompt of its line that a run took; and when it is a step that
// went on in the chain. A prompt behind such a prompt on its line carries on
// the same line. Every other prompt starts a line of its own in its run, and
// a join goes on in the line of the parent whose letter it has, as it does
// inside one run.
//
// Nothing else passes from one step of a line to the next, inside a run or
// over several: the working folder, the files, the session and the
// NIGHTAGENT_* variables belong to each step alone, and a join reads the
// answers of its parents from the results of their own runs.

// runLine names a line of a run.
type runLine struct {
	Run   string `json:"run"`
	Chain string `json:"chain"`
}

// lineOf is the line that names the {branch} of step p of r: the one it
// carries on, or its own.
func lineOf(r *run, p *step) runLine {
	if p.Line != nil {
		return *p.Line
	}
	return runLine{r.ID, p.Chain}
}

// stepBranch is what {branch} becomes for step p of r.
func stepBranch(s *settings, r *run, p *step) string {
	line := lineOf(r, p)
	return branchName(s, line.Run, line.Chain)
}

// stepLine is lineOf for a step that a prompt waits for, or nil when the run
// or the step is no longer in the history. The caller holds e.mu.
func (e *engine) stepLine(ref stepRef) *runLine {
	r := e.getRun(ref.Run)
	if r == nil || r.getStep(ref.Step) == nil {
		return nil
	}
	line := lineOf(r, r.getStep(ref.Step))
	return &line
}

// queueLines are the lines of runs that the prompts of q carry on, by entry:
// the own one, or that of the prompt it waits for on its line of the chain.
func queueLines(q *queueState) map[string]*runLine {
	byID := map[string]queueEntry{}
	for _, entry := range q.Entries {
		byID[entry.ID] = entry
	}
	lines := map[string]*runLine{}
	var lineOfEntry func(string) *runLine
	lineOfEntry = func(id string) *runLine {
		line, known := lines[id]
		if known {
			return line
		}
		entry := byID[id]
		line, lines[id] = entry.Line, entry.Line // also ends a walk in a circle
		for _, parent := range entry.After {
			if line == nil && byID[parent].Chain == entry.Chain {
				line = lineOfEntry(parent)
			}
		}
		lines[id] = line
		return line
	}
	for _, entry := range q.Entries {
		lineOfEntry(entry.ID)
	}
	return lines
}
