package main

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	uiLogBodyLimit = 64 << 10
	uiLogMaxBatch  = 20
	uiLogPerMinute = 30
)

type uiLogLimiter struct {
	mu    sync.Mutex
	now   func() time.Time
	start time.Time
	count int
}

func newUILogLimiter(now func() time.Time) *uiLogLimiter {
	return &uiLogLimiter{now: now}
}

// uiLogRequests is one limit for the service, rather than one per browser.
var uiLogRequests = newUILogLimiter(time.Now)

func (l *uiLogLimiter) allow() (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if l.start.IsZero() || !now.Before(l.start.Add(time.Minute)) {
		l.start, l.count = now, 0
	}
	if l.count >= uiLogPerMinute {
		return false, l.start.Add(time.Minute).Sub(now)
	}
	l.count++
	return true, 0
}

type uiLogBatch struct {
	Entries []json.RawMessage `json:"entries"`
}

type uiLogEntry struct {
	Event   string `json:"event"`
	Message string `json:"message"`
	Page    string `json:"page"`
	Detail  string `json:"detail"`
	Method  string `json:"method"`
	Path    string `json:"path"`
	Status  *int   `json:"status"`
}

func (e *engine) logsUI(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		apiError(w, http.StatusMethodNotAllowed, errors.New("this address accepts UI log records sent with POST"))
		return
	}
	if allowed, wait := uiLogRequests.allow(); !allowed {
		seconds := max(1, int((wait+time.Second-1)/time.Second))
		w.Header().Set("Retry-After", strconv.Itoa(seconds))
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusTooManyRequests)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "Too many UI log batches arrived. Try again in a minute.", "code": "rate_limited"})
		return
	}
	batch, status, err := readUILogBatch(w, r)
	if err != nil {
		apiError(w, status, err)
		return
	}
	entries := make([]uiLogEntry, 0, len(batch.Entries))
	for _, raw := range batch.Entries {
		entry, err := parseUILogEntry(raw)
		if err != nil {
			apiError(w, http.StatusBadRequest, err)
			return
		}
		entries = append(entries, entry)
	}
	for _, entry := range entries {
		emitUILog(entry)
	}
	w.WriteHeader(http.StatusNoContent)
}

func readUILogBatch(w http.ResponseWriter, r *http.Request) (uiLogBatch, int, error) {
	var batch uiLogBatch
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, uiLogBodyLimit))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&batch); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return batch, http.StatusRequestEntityTooLarge, errors.New("the UI log batch is too large; send a smaller batch")
		}
		return batch, http.StatusBadRequest, errors.New("the UI log batch is not valid JSON; send entries in the documented shape")
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return batch, http.StatusBadRequest, errors.New("the UI log batch must contain one JSON object")
	}
	if len(batch.Entries) < 1 || len(batch.Entries) > uiLogMaxBatch {
		return batch, http.StatusBadRequest, errors.New("a UI log batch must contain from 1 to 20 entries")
	}
	return batch, 0, nil
}

func parseUILogEntry(raw json.RawMessage) (uiLogEntry, error) {
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(raw, &keys); err != nil {
		return uiLogEntry{}, errors.New("a UI log entry must be a JSON object")
	}
	var entry uiLogEntry
	if err := json.Unmarshal(raw, &entry); err != nil {
		return entry, errors.New("a UI log entry has a value of the wrong kind; check its documented fields")
	}
	allowed := map[string]bool{"event": true, "message": true, "page": true}
	switch entry.Event {
	case "ui.error", "ui.notice":
		allowed["detail"] = true
	case "ui.request_failed":
		allowed["method"], allowed["path"], allowed["status"] = true, true, true
	default:
		return entry, errors.New("the UI log event is not known; use ui.error, ui.request_failed, or ui.notice")
	}
	for key := range keys {
		if !allowed[key] {
			return entry, errors.New("a UI log entry has an unknown field; send only fields documented for its event")
		}
	}
	for _, key := range []string{"event", "message", "page", "detail", "method", "path"} {
		raw, present := keys[key]
		if !present {
			continue
		}
		var value any
		if json.Unmarshal(raw, &value) != nil {
			return entry, errors.New("a UI log entry has a value of the wrong kind; check its documented fields")
		}
		if _, ok := value.(string); !ok {
			return entry, errors.New("a UI log entry has a value of the wrong kind; check its documented fields")
		}
	}
	if _, ok := keys["message"]; !ok {
		return entry, errors.New("a UI log entry needs a message")
	}
	if entry.Event == "ui.request_failed" {
		if _, method := keys["method"]; !method {
			return entry, errors.New("a failed request entry needs its method, path, and status")
		}
		if _, path := keys["path"]; !path {
			return entry, errors.New("a failed request entry needs its method, path, and status")
		}
		if entry.Status == nil {
			return entry, errors.New("a failed request entry needs its method, path, and status")
		}
	}
	return cleanUILogEntry(entry), nil
}

func cleanUILogEntry(entry uiLogEntry) uiLogEntry {
	scrub := events.scrubber()
	hide := func(text string, limit int) string {
		return cutText(scrub.fresh().text(text), limit)
	}
	entry.Message = hide(entry.Message, 500)
	entry.Page = hide(uiHashRoute(entry.Page), 200)
	entry.Detail = hide(entry.Detail, 2000)
	entry.Method = hide(entry.Method, 10)
	entry.Path = hide(cutBefore(entry.Path, "?#"), 300)
	return entry
}

func uiHashRoute(page string) string {
	start := strings.IndexByte(page, '#')
	if start < 0 {
		return ""
	}
	return cutBefore(page[start:], "?")
}

func cutBefore(text, marks string) string {
	if at := strings.IndexAny(text, marks); at >= 0 {
		return text[:at]
	}
	return text
}

func emitUILog(entry uiLogEntry) {
	data := fields{"page": entry.Page, "err": entry.Message}
	if entry.Detail != "" {
		data["detail"] = entry.Detail
	}
	switch entry.Event {
	case "ui.error":
		events.emit(uiError, where{}, entry.Message, data)
	case "ui.notice":
		events.emit(uiNotice, where{}, entry.Message, data)
	case "ui.request_failed":
		data["method"], data["path"], data["status"] = entry.Method, entry.Path, *entry.Status
		events.emit(uiRequestFailed, where{}, entry.Message, data)
	}
}
