package main

import (
	"errors"
	"net/http"
)

// Downloads of the Logs page (specification F9): the whole range as JSON lines
// or plain text without the limits of a load, and a run as ZIP. logsapi.go has
// checked the parameters and holds a place of the four. The signature of the
// plan with the simplest body; page-reader fills it.

// logDownload writes the range of q as a file, or with q.Run that run as ZIP.
func (e *engine) logDownload(w http.ResponseWriter, r *http.Request, q logQuery) {
	apiError(w, http.StatusNotImplemented, errors.New("downloads of the log are not built yet"))
}
