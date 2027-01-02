package main

import (
	"fmt"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"time"
)

// /api/history: the prompts that runs took, read from run.json and the
// archive. Like /api/schedules it is dispatched before the engine lock is
// taken. Each handler holds the lock only to look at the runs, and reads the
// marker before it and the copies after it, so a slow share never holds up
// the runs.

// historyRef names one entry in a route; it is empty for the list and the actions.
type historyRef struct{ Run, Step string }

// historyHandler answers one route. (nil, nil) means the response is already written.
type historyHandler func(w http.ResponseWriter, req *http.Request, ref historyRef) (any, error)

// historyStatuses are the states of a step that the list filters by.
var historyStatuses = []string{"queued", "running", "retrying", "waiting_for_budget", "done", "failed", "skipped", "not_started", "moved", "canceled"}

// historyAPI serves /api/history.
func (e *engine) historyAPI(w http.ResponseWriter, req *http.Request, parts []string) {
	if len(parts) >= 3 && parts[2] == "files" {
		e.filesAPI(w, req, "history", parts)
		return
	}
	methods, ref, err := e.historyRoutes(parts)
	if err != nil {
		respondError(w, req, err)
		return
	}
	handler := methods[req.Method]
	if handler == nil {
		for method := range methods {
			w.Header().Add("Allow", method)
		}
		respondError(w, req, newScheduleError(http.StatusMethodNotAllowed, "method_not_allowed", "This method is not allowed here."))
		return
	}
	value, err := handler(w, req, ref)
	if err != nil {
		respondError(w, req, err)
		return
	}
	if value != nil {
		respond(w, value)
	}
}

func (e *engine) historyRoutes(parts []string) (map[string]historyHandler, historyRef, error) {
	switch {
	case len(parts) == 0:
		return map[string]historyHandler{"GET": e.historyList}, historyRef{}, nil
	case len(parts) == 1 && parts[0] == "storage":
		return map[string]historyHandler{"GET": e.historyStorage}, historyRef{}, nil
	case len(parts) == 1 && parts[0] == "enqueue":
		return map[string]historyHandler{"POST": e.historyEnqueue}, historyRef{}, nil
	case len(parts) == 2 || len(parts) == 3 && parts[2] == "raw":
		ref := historyRef{Run: parts[0], Step: parts[1]}
		if !safeName(ref.Run) || !safeName(ref.Step) {
			return nil, ref, invalidRequest("Invalid run or step name.")
		}
		if len(parts) == 3 {
			return map[string]historyHandler{"GET": e.historyRaw}, ref, nil
		}
		return map[string]historyHandler{"GET": e.historyRead}, ref, nil
	}
	return nil, historyRef{}, newScheduleError(http.StatusNotFound, "not_found", "This endpoint does not exist.")
}

// historyFilter is what the list keeps.
type historyFilter struct {
	search, status, run, project string
	recurring                    *bool
}

func historyFilterOf(query url.Values) (historyFilter, error) {
	f := historyFilter{search: query.Get("q"), status: query.Get("status"), run: query.Get("run"), project: query.Get("project")}
	if f.status != "" && !slices.Contains(historyStatuses, f.status) {
		return f, invalidRequest("Unknown status.")
	}
	if f.run != "" && !safeName(f.run) {
		return f, invalidRequest("Invalid run ID.")
	}
	if f.project != "" && projectAddressID(f.project) != nil {
		return f, invalidRequest("Invalid project ID.")
	}
	switch query.Get("recurring") {
	case "":
	case "true", "false":
		recurring := query.Get("recurring") == "true"
		f.recurring = &recurring
	default:
		return f, invalidRequest("recurring must be true or false.")
	}
	return f, nil
}

func (f historyFilter) keeps(r *run, st *step) bool {
	schedule := ""
	if r.Origin != nil {
		schedule = r.Origin.ScheduleID
	}
	return (f.run == "" || r.ID == f.run) && (f.status == "" || st.Status == f.status) &&
		(f.project == "" || st.Project != nil && st.Project.ID == f.project) &&
		(f.recurring == nil || *f.recurring == (r.Origin != nil)) &&
		(f.search == "" || matchesText(f.search, r.ID, st.Name, st.Slug, schedule, st.Source))
}

// historyPick is a step of the list before it is projected.
type historyPick struct {
	r  *run
	st *step
}

// pickSteps are the steps that keep accepts, newest run first and the steps of
// a run in their order. The caller holds e.mu.
func (e *engine) pickSteps(keep func(*run, *step) bool) []historyPick {
	var picks []historyPick
	for _, r := range e.runs {
		for _, st := range r.Steps {
			if keep(r, st) {
				picks = append(picks, historyPick{r, st})
			}
		}
	}
	return picks
}

// historyList lists the steps whose copies are kept, newest run first and the
// steps of a run in their order. Under the lock it looks at run.json only;
// after it, it reads at most the head of the copy of each entry of the page.
func (e *engine) historyList(_ http.ResponseWriter, req *http.Request, _ historyRef) (any, error) {
	query := req.URL.Query()
	filter, err := historyFilterOf(query)
	if err != nil {
		return nil, err
	}
	s, since, sinceErr := e.historyMarker()
	e.mu.Lock()
	picks := e.pickSteps(func(r *run, st *step) bool { return r.Archive == nil && filter.keeps(r, st) })
	chosen, next, err := page(picks, func(p historyPick) string { return p.r.ID + "/" + p.st.Name }, query)
	entries := make([]pastPrompt, 0, len(chosen))
	for _, p := range chosen {
		entries = append(entries, historyView(s, p.r, p.st, since, sinceErr == nil))
	}
	e.mu.Unlock()
	if err != nil {
		return nil, err
	}
	items := make([]pastPrompt, 0, len(entries))
	for _, entry := range entries {
		item, err := historyFill(s, entry)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	list := map[string]any{"items": items, "next_cursor": next, "keep_days": s.integer("history", "keep_days"), "kept_since": optionalTime(since)}
	if sinceErr != nil {
		list["retention_issue"] = fmt.Sprintf("NightAgent cannot read or write %s, so it removes no copies until it can: %v", historySinceFile, sinceErr)
	}
	return list, nil
}

// historyMarker copies the settings under the lock and reads the marker after
// it, so that a slow share holds up only this request.
func (e *engine) historyMarker() (*settings, time.Time, error) {
	e.mu.Lock()
	s := e.s
	e.mu.Unlock()
	since, err := historySince(s, time.Now())
	return s, since, err
}

// historyEntryOf finds a step under the lock and gives its entry, a copy of the
// step and the settings, so that its copy can be read after the lock.
func (e *engine) historyEntryOf(ref historyRef) (pastPrompt, step, *settings, error) {
	s, since, sinceErr := e.historyMarker()
	e.mu.Lock()
	defer e.mu.Unlock()
	r, st, err := e.historyStep(ref.Run, ref.Step)
	if err != nil {
		return pastPrompt{}, step{}, nil, err
	}
	return historyView(s, r, st, since, sinceErr == nil), *st, s, nil
}

// historyRead answers one entry with the text of its copy.
func (e *engine) historyRead(_ http.ResponseWriter, _ *http.Request, ref historyRef) (any, error) {
	entry, st, s, err := e.historyEntryOf(ref)
	if err != nil {
		return nil, err
	}
	raw, size, err := historyCopy(s, ref.Run, ref.Step, 0)
	if err != nil {
		return nil, err
	}
	return historyDetail(s, entry, &st, raw, size), nil
}

// historyRaw sends the original bytes of a copy as a download. It needs no
// entry, so it does not read the marker.
func (e *engine) historyRaw(w http.ResponseWriter, req *http.Request, ref historyRef) (any, error) {
	e.mu.Lock()
	_, _, err := e.historyStep(ref.Run, ref.Step)
	s := e.s
	e.mu.Unlock()
	if err != nil {
		return nil, err
	}
	f, info, err := openArchived(s, ref.Run, ref.Step)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	disposition := mime.FormatMediaType("attachment", map[string]string{"filename": ref.Step})
	if disposition == "" {
		disposition = "attachment"
	}
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	w.Header().Set("Content-Disposition", disposition)
	http.ServeContent(w, req, "", info.ModTime(), f)
	return nil, nil
}
