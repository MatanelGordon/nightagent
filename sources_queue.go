package main

import (
	"net/http"
	"path/filepath"
)

var errJustRan = newScheduleError(http.StatusConflict, "already_running", "A run has just taken this waiting prompt, so it was not added to the chain as well.")

// scheduleWaiting begins the scheduling of waiting prompts, before the first of
// them is read. No start takes prompts by name until end is called. ran, which
// is called under e.mu just before the commit, says whether a run got one of
// them all the same: a start that was removing its prompts when the scheduling
// began, or a night that could not wait any longer.
func (e *engine) scheduleWaiting() (ran func(source, file, digest string) bool, end func()) {
	e.mu.Lock()
	known := map[*run]bool{}
	for _, r := range e.runs {
		known[r] = e.startToken == "" || r.Token != e.startToken
	}
	e.mu.Unlock()
	end = e.queueStagingBegin()
	return func(source, file, want string) bool {
		for _, r := range e.runs {
			if known[r] || r.Token == "" {
				continue
			}
			for _, p := range r.Steps {
				if p.Entry != "" || canonicalWaitingSource(p.Source) != canonicalWaitingSource(source) || p.sourceFile() != file {
					continue
				}
				raw, err := readInboxPrompt(filepath.Join(e.s.folder("archive"), r.ID, p.Name))
				if err != nil || digest(raw) == want { // Without its copy, the name has to do.
					return true
				}
			}
		}
		return false
	}, end
}
