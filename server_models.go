package main

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"
)

type modelAPIInput struct {
	ID     string                     `json:"id"`
	Kind   string                     `json:"kind"`
	Name   string                     `json:"name"`
	Uses   []string                   `json:"uses"`
	Fields map[string]json.RawMessage `json:"fields"`
	TestID string                     `json:"test_id,omitempty"`
}

type modelAPIItem struct {
	ID          string            `json:"id"`
	Kind        string            `json:"kind"`
	Name        string            `json:"name"`
	Uses        []string          `json:"uses"`
	Fields      map[string]any    `json:"fields"`
	Builtin     bool              `json:"builtin"`
	Environment map[string]string `json:"environment"`
}

type modelMove struct {
	Use  string `json:"use"`
	From string `json:"from"`
}

func (e *engine) modelsAPI(w http.ResponseWriter, req *http.Request, parts []string) {
	switch {
	case len(parts) == 0 && req.Method == http.MethodGet:
		e.listModels(w)
	case len(parts) == 0 && req.Method == http.MethodPost:
		e.createModel(w, req)
	case len(parts) == 1 && parts[0] == "test" && req.Method == http.MethodPost:
		e.testModelDraft(w, req)
	case len(parts) == 1 && req.Method == http.MethodPut:
		e.replaceModel(w, req, parts[0])
	case len(parts) == 1 && req.Method == http.MethodDelete:
		e.deleteModel(w, req, parts[0])
	default:
		respondError(w, req, newScheduleError(http.StatusNotFound, "not_found", "This model route does not exist."))
	}
}

func (e *engine) listModels(w http.ResponseWriter) {
	e.mu.Lock()
	tag := modelsETag(e.pending)
	answer := map[string]any{
		"etag": tag, "saved_in": e.pending.file, "kinds": modelKindsView(),
		"uses": slicesCloneModelUses(), "items": modelItems(e.pending),
	}
	e.mu.Unlock()
	w.Header().Set("ETag", tag)
	respond(w, answer)
}

func slicesCloneModelUses() []modelUse {
	result := make([]modelUse, len(modelUses))
	copy(result, modelUses)
	return result
}

func modelKindsView() []map[string]any {
	kinds := make([]modelKind, len(modelKinds))
	copy(kinds, modelKinds)
	sort.Slice(kinds, func(i, j int) bool { return kinds[i].Name < kinds[j].Name })
	views := make([]map[string]any, 0, len(kinds))
	for _, kind := range kinds {
		fields := make([]modelField, len(kind.Fields))
		copy(fields, kind.Fields)
		views = append(views, map[string]any{"name": kind.Name, "label": kind.Label, "fields": fields})
	}
	return views
}

func modelItems(s *settings) []modelAPIItem {
	items := make([]modelAPIItem, 0, len(s.models))
	for _, model := range s.modelList() {
		items = append(items, modelItem(s, model))
	}
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].Builtin != items[j].Builtin {
			return items[i].Builtin
		}
		return items[i].ID < items[j].ID
	})
	return items
}

func modelItem(s *settings, model modelConfig) modelAPIItem {
	uses := slices.Clone(model.Uses)
	if uses == nil {
		uses = []string{}
	}
	fields := map[string]any{
		"url": publicModelURL(model.URL), "model": model.Model, "token": model.Token,
		"context_window": model.ContextWindow, "reserved_output": model.ReservedOutput,
		"reasoning_effort": model.ReasoningEffort, "temperature": model.Temperature,
		"request_timeout": model.RequestTimeout.String(), "chars_per_token": model.CharsPerToken,
		"extra_headers": publicExtraHeaders(model.ExtraHeaders), "extra_body": model.ExtraBody,
	}
	if model.Token != "" {
		fields["token"] = maskedSecret
	}
	environment := map[string]string{}
	for key, variable := range s.modelEnv {
		id, field, ok := strings.Cut(key, ".")
		if ok && id == model.ID {
			environment[field] = variable
		}
	}
	return modelAPIItem{ID: model.ID, Kind: model.Kind, Name: model.Name, Uses: uses, Fields: fields, Builtin: model.Builtin, Environment: environment}
}

var modelsETagKey = newModelsETagKey()

func newModelsETagKey() []byte {
	key := make([]byte, sha256.Size)
	if _, err := rand.Read(key); err != nil {
		panic(err)
	}
	return key
}

func modelsETag(s *settings) string {
	report := map[string]any{}
	for _, key := range modelReportKeys() {
		report[key] = s.stored["report"][key]
	}
	b, _ := json.Marshal(struct {
		Report map[string]any
		Models []map[string]any
	}{report, s.storedModels})
	mac := hmac.New(sha256.New, modelsETagKey)
	_, _ = mac.Write(b)
	return `"` + hex.EncodeToString(mac.Sum(nil)) + `"`
}

func modelReportKeys() []string {
	return []string{"url", "model", "token", "context_window", "reserved_output", "reasoning_effort", "temperature", "request_timeout", "chars_per_token", "extra_headers", "extra_body"}
}

func (e *engine) testModelDraft(w http.ResponseWriter, req *http.Request) {
	var input modelAPIInput
	if err := readScheduleBody(w, req, &input); err != nil {
		respondError(w, req, err)
		return
	}
	e.mu.Lock()
	s := e.pending
	e.mu.Unlock()
	draft, _, _, _, err := modelDraft(s, input)
	if err != nil {
		respondError(w, req, err)
		return
	}
	if err = modelCredentialsAllowed(s, draft, input); err != nil {
		respondError(w, req, err)
		return
	}
	config, ok := draft.modelNamed(input.ID)
	if !ok {
		respondError(w, req, invalidRequest("The model draft is unavailable."))
		return
	}
	start := time.Now()
	model := newModelClient(config)
	_, err = model.ask(req.Context(), "test", "Reply with exactly NIGHTAGENT_OK.")
	model.client.CloseIdleConnections()
	latency := time.Since(start).Milliseconds()
	answer := map[string]any{"ok": err == nil, "latency_ms": latency}
	if err == nil {
		answer["message"] = "The model answered successfully."
		answer["test_id"] = e.sourceTests.remember(modelConnectionDigest(config))
		events.emit(modelTestPassed, where{}, "The test of the model "+config.Model+" worked", fields{"model": config.Model, "duration_ms": latency})
	} else {
		message := modelDraftFailure()
		answer["message"] = message
		if req.Context().Err() == nil {
			failed := fields{"model": config.Model, "duration_ms": latency, "err": errors.New(message)}
			var response *modelError
			if errors.As(err, &response) {
				failed["status"] = response.Status
			}
			events.emit(modelTestFailed, where{}, "The test of the model "+config.Model+" failed: "+message, failed)
		}
	}
	respond(w, answer)
}

func modelDraftFailure() string {
	return "The model could not answer. Check its URL, token, model ID, and server."
}

func modelConnectionDigest(config modelConfig) [sha256.Size]byte {
	b, _ := json.Marshal(struct {
		ID, Kind, URL, Model, Token string
		ExtraHeaders                map[string]string // json.Marshal sorts the names
		ExtraBody                   string
	}{config.ID, config.Kind, config.URL, config.Model, config.Token, config.ExtraHeaders, config.ExtraBody})
	return sha256.Sum256(b)
}

func modelTestRequired() *scheduleError {
	return newScheduleError(http.StatusConflict, "model_test_required", "Test this model successfully before saving its connection.")
}

func modelCredentialsAllowed(saved, draft *settings, input modelAPIInput) error {
	model, ok := draft.modelNamed(input.ID)
	if !ok {
		return nil
	}
	old, existed := saved.modelNamed(input.ID)
	if !existed && input.ID == defaultModelID {
		// Without a URL it is in no list, but its secrets are still saved.
		old, existed = modelFromReport(saved), true
	}
	raw, sent := input.Fields["extra_headers"]
	if err := extraHeadersMayMove(old.URL, model.URL, len(old.ExtraHeaders) > 0, len(model.ExtraHeaders) > 0, retainsExtraHeaders(raw, sent),
		draft.modelEnv[input.ID+".extra_headers"], draft.modelEnv[input.ID+".url"]); err != nil {
		return err
	}
	return connectionCredentialsAllowed(old.URL, old.Token, model.URL, model.Token, !existed || modelInputRetainsSecret(input, "token"),
		draft.modelEnv[input.ID+".token"], draft.modelEnv[input.ID+".url"], modelEnvironmentName(input.ID, "url"))
}

func modelInputRetainsSecret(input modelAPIInput, key string) bool {
	raw, ok := input.Fields[key]
	if !ok {
		return true
	}
	var value string
	return json.Unmarshal(raw, &value) == nil && value == maskedSecret
}

func connectionCredentialsAllowed(oldURL, oldSecret, newURL, newSecret string, retained bool, secretVariable, urlVariable, fallbackURLVariable string) error {
	if oldURL == newURL {
		return nil
	}
	if retained && oldSecret != "" {
		return credentialsRequired("Enter the token again before changing where it is sent.")
	}
	if secretVariable != "" && newSecret != "" && urlVariable == "" {
		urlName := fallbackURLVariable
		if strings.HasSuffix(secretVariable, "_TOKEN") {
			urlName = strings.TrimSuffix(secretVariable, "_TOKEN") + "_URL"
		}
		return credentialsRequired(fmt.Sprintf("The secret in %s goes only to a URL from the environment. Set %s too.", secretVariable, urlName))
	}
	return nil
}
