package main

import "net/http"

// projectAction is what POST or another method of /api/projects/{id}/{action}
// runs. A later release adds a line to projectActions and a file with the
// handler.
type projectAction struct {
	method  string
	handler func(e *engine, w http.ResponseWriter, r *http.Request, id string)
}

var projectActions = map[string]projectAction{
	"brief":   {http.MethodGet, (*engine).projectBrief},
	"keep":    {http.MethodPost, (*engine).keepProject},
	"restore": {http.MethodPost, (*engine).restoreProject},
	"retry":   {http.MethodPost, (*engine).retryProject},
	"runs":    {http.MethodGet, (*engine).projectRuns},
}

// projectActionAPI runs an action of a project. A bad ID is 400. An action
// that is not known, or that is asked with another method, is 404.
func (e *engine) projectActionAPI(w http.ResponseWriter, r *http.Request, id, name string) {
	if err := projectAddressID(id); err != nil {
		respondError(w, r, err)
		return
	}
	action, ok := projectActions[name]
	if !ok || action.method != r.Method {
		respondError(w, r, newScheduleError(http.StatusNotFound, "not_found", "This project route does not exist."))
		return
	}
	action.handler(e, w, r, id)
}
