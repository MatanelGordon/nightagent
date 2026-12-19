package main

import (
	"errors"
	"net/http"
)

// logsAPI answers api/logs and every path below it, for the Logs page. It is
// routed before api(), which holds the engine lock for a whole request, because
// reading logs takes time. parts are the path below api/logs. Until the Logs
// page exists, there is nothing to find.
func (e *engine) logsAPI(w http.ResponseWriter, r *http.Request, parts []string) {
	w.Header().Set("Cache-Control", "no-store")
	apiError(w, http.StatusNotFound, errors.New("log endpoint not found"))
}
