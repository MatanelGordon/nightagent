package main

import (
	"errors"
	"net/http"
)

// sourceHostKeyInput is the body of POST /api/sources/host-key.
type sourceHostKeyInput struct {
	Host string `json:"host"`
	Port *int   `json:"port,omitempty"`
}

// sourceHostKey fetches the host key that an SSH server shows, so that the
// form can show its fingerprint. It saves nothing, changes no setting and
// writes no log record of the key: the key is used only after the user
// confirmed it and saved the source. It signs in nowhere, and its errors are
// fixed sentences, so it tells no more about a host and a port than the test
// of a source does.
func (e *engine) sourceHostKey(w http.ResponseWriter, req *http.Request) {
	var input sourceHostKeyInput
	if err := readScheduleBody(w, req, &input); err != nil {
		respondError(w, req, err)
		return
	}
	port := 22
	if input.Port != nil {
		port = *input.Port
	}
	switch {
	case !sftpHostValid(input.Host) || len(input.Host) > sftpHostLimit:
		respondError(w, req, invalidRequest("host must be the name or address of a server"))
		return
	case !sftpPortValid(port):
		respondError(w, req, invalidRequest("port must be from 1 to 65535"))
		return
	}
	fetched, err := sftpFetchHostKey(req.Context(), input.Host, port)
	switch {
	case err == nil:
		respond(w, fetched)
	case errors.Is(err, errSFTPHostKeyInput):
		respondError(w, req, invalidRequest("host and port must be the name or address of a server and a port from 1 to 65535"))
	case errors.Is(err, errSFTPHostKeyBusy):
		respondError(w, req, newScheduleError(http.StatusTooManyRequests, "host_key_busy", "Another host key is being fetched. Try again in a moment."))
	case errors.Is(err, errSFTPLate):
		respondError(w, req, newScheduleError(http.StatusGatewayTimeout, "host_key_timeout", sftpDetail(err)))
	default:
		respondError(w, req, newScheduleError(http.StatusBadGateway, "host_key_unavailable", sftpDetail(err)))
	}
}
