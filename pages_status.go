package main

type statusStartView struct {
	OK   bool   `json:"ok"`
	Code string `json:"code,omitempty"`
}

// startView is a cheap answer for the Run immediately control. The caller
// holds e.mu. Local sources are listed by file name only; remote sources are
// never contacted here.
func (e *engine) startView() statusStartView {
	if e.slotOwner() != nil {
		return statusStartView{Code: "run_active"}
	}
	if len(e.queue.Entries) > 0 {
		return statusStartView{OK: true}
	}
	for _, src := range e.currentSources().list {
		config := src.Config()
		if !config.Enabled || !config.ScheduleByName {
			continue
		}
		kind, _ := sourceKindNamed(config.Kind)
		if kind.Remote {
			return statusStartView{OK: true}
		}
		if inbox, ok := folderInbox(config, e.s); ok && waitingPromptCount(inbox) > 0 {
			return statusStartView{OK: true}
		}
	}
	return statusStartView{Code: "nothing_scheduled"}
}
