package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type sourceAPIInput struct {
	ID             string                     `json:"id"`
	Kind           string                     `json:"kind"`
	Name           *string                    `json:"name,omitempty"`
	Enabled        *bool                      `json:"enabled,omitempty"`
	Priority       *int                       `json:"priority,omitempty"`
	ScheduleByName *bool                      `json:"schedule_by_name,omitempty"`
	Snapshot       *string                    `json:"snapshot,omitempty"`
	ReadOnly       *bool                      `json:"read_only,omitempty"`
	Timeout        *string                    `json:"timeout,omitempty"`
	Fields         map[string]json.RawMessage `json:"fields,omitempty"`
	TestID         string                     `json:"test_id,omitempty"`
}

type sourceAPIItem struct {
	ID             string            `json:"id"`
	Kind           string            `json:"kind"`
	Name           string            `json:"name"`
	Enabled        bool              `json:"enabled"`
	Priority       int               `json:"priority"`
	ScheduleByName bool              `json:"schedule_by_name"`
	Snapshot       string            `json:"snapshot"`
	ReadOnly       bool              `json:"read_only"`
	Timeout        string            `json:"timeout"`
	Fields         map[string]any    `json:"fields"`
	Builtin        bool              `json:"builtin"`
	Environment    map[string]string `json:"environment"`
	Status         map[string]any    `json:"status"`
}

// sourcesAPI serves the source settings. Source checks and prompt operations
// have their own handlers because they may wait for remote I/O.
func (e *engine) sourcesAPI(w http.ResponseWriter, req *http.Request, parts []string) {
	switch {
	case len(parts) == 0 && req.Method == http.MethodGet:
		e.listSources(w)
	case len(parts) == 0 && req.Method == http.MethodPost:
		e.createSource(w, req)
	case len(parts) >= 2 && parts[1] == "prompts":
		e.sourcePromptsAPI(w, req, parts[0], parts[2:])
	case len(parts) == 1 && parts[0] == "test" && req.Method == http.MethodPost:
		e.testSource(w, req)
	case len(parts) == 1 && parts[0] == "reorder" && req.Method == http.MethodPost:
		e.reorderSources(w, req)
	case len(parts) == 1 && req.Method == http.MethodPut:
		e.replaceSource(w, req, parts[0])
	case len(parts) == 1 && req.Method == http.MethodDelete:
		e.deleteSource(w, req, parts[0])
	default:
		respondError(w, req, newScheduleError(http.StatusNotFound, "not_found", "This source route does not exist."))
	}
}

func (e *engine) listSources(w http.ResponseWriter) {
	e.mu.Lock()
	defer e.mu.Unlock()
	tag := sourcesETag(e.pending)
	w.Header().Set("ETag", tag)
	respond(w, map[string]any{"etag": tag, "saved_in": e.pending.file, "kinds": sourceKindsView(), "items": e.sourceItemsLocked(e.pending)})
}

func sourceKindsView() []map[string]any {
	sourceKinds.RLock()
	items := make([]sourceKind, 0, len(sourceKinds.items))
	for _, kind := range sourceKinds.items {
		items = append(items, kind)
	}
	sourceKinds.RUnlock()
	sort.Slice(items, func(i, j int) bool { return items[i].Name < items[j].Name })
	views := make([]map[string]any, 0, len(items))
	for _, kind := range items {
		fields := make([]sourceField, len(kind.Fields))
		copy(fields, kind.Fields)
		for i := range fields {
			fields[i].Default = sourceAPIValue(fields[i].Default)
		}
		views = append(views, map[string]any{"name": kind.Name, "label": kind.Label, "fields": fields})
	}
	return views
}

func (e *engine) sourceItemsLocked(s *settings) []sourceAPIItem {
	items := make([]sourceAPIItem, 0, len(s.sources))
	for _, config := range s.sourceList() {
		items = append(items, e.sourceItemLocked(s, config))
	}
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].Builtin != items[j].Builtin {
			return items[i].Builtin
		}
		if items[i].Priority != items[j].Priority {
			return items[i].Priority > items[j].Priority
		}
		return items[i].ID < items[j].ID
	})
	return items
}

func (e *engine) sourceItemLocked(s *settings, config sourceConfig) sourceAPIItem {
	fields := cloneSourceMap(config.Fields)
	if kind, ok := sourceKindNamed(config.Kind); ok && config.ID != defaultSourceID {
		for _, field := range kind.Fields {
			value := sourceAPIValue(fields[field.Key])
			if field.Secret && fieldText(value) != "" {
				value = maskedSecret
			}
			fields[field.Key] = value
		}
	}
	environment := map[string]string{}
	for key, variable := range s.sourceEnv {
		id, name, ok := strings.Cut(key, ".")
		if ok && id == config.ID {
			environment[name] = variable
		}
	}
	state := e.sourceStates[config.ID]
	status := map[string]any{"publishing": state.Publishing}
	if state.LastStart != nil {
		status["last_start"] = state.LastStart
	}
	if state.PublishError != "" {
		status["publish_error"] = state.PublishError
		status["publish_error_at"] = state.PublishAt
	}
	if waiting, listedAt, ok := sourceWaitingCacheStatus(e, config.ID); ok {
		status["waiting"] = waiting
		status["listed_at"] = listedAt
	}
	return sourceAPIItem{
		ID: config.ID, Kind: config.Kind, Name: config.Name, Enabled: config.Enabled,
		Priority: config.Priority, ScheduleByName: config.ScheduleByName, Snapshot: config.Snapshot,
		ReadOnly: config.ReadOnly, Timeout: config.Timeout.String(), Fields: fields,
		Builtin: config.ID == defaultSourceID, Environment: environment, Status: status,
	}
}

func sourceAPIValue(value any) any {
	if duration, ok := value.(time.Duration); ok {
		return duration.String()
	}
	return value
}

func sourcesETag(s *settings) string {
	b, _ := json.Marshal(s.storedSources)
	digest := sha256.Sum256(b)
	return `"` + hex.EncodeToString(digest[:]) + `"`
}

func (e *engine) testSource(w http.ResponseWriter, req *http.Request) {
	var input sourceAPIInput
	if err := readScheduleBody(w, req, &input); err != nil {
		respondError(w, req, err)
		return
	}
	e.mu.Lock()
	s := e.pending
	items := cloneSourceMaps(s.storedSources)
	index, existing := storedSource(items, input.ID)
	if config, ok := s.sourceNamed(input.ID); !ok || config.Kind != input.Kind {
		existing = nil
	}
	e.mu.Unlock()
	raw, err := sourceInputMap(input, existing, s)
	if err != nil {
		respondError(w, req, err)
		return
	}
	if index < 0 {
		items = append(items, raw)
	} else {
		items[index] = raw
	}
	draft, err := effectiveWith(s.file, s.stored, s.contextSet, items)
	if err != nil {
		respondError(w, req, invalidRequest(err.Error()))
		return
	}
	config, ok := draft.sourceNamed(input.ID)
	if !ok {
		respondError(w, req, invalidRequest("The source draft is unavailable."))
		return
	}
	if err = sourceCredentialsAllowed(s, config, input); err != nil {
		respondError(w, req, err)
		return
	}
	kind, _ := sourceKindNamed(config.Kind)
	src, err := kind.Open(config, sourceEnv{Settings: draft, StateDir: filepath.Join(draft.folder("results"), ".sources", config.ID)})
	if err != nil {
		respondError(w, req, invalidRequest(oneLine(err.Error())))
		return
	}
	ctx, cancel := sourceTimeout(req.Context(), config.Timeout)
	defer cancel()
	health := src.Check(ctx)
	answer := sourceTestAnswer{sourceHealth: health}
	if health.OK {
		answer.TestID = rememberSourceTest(e, sourceConnectionDigest(config))
	}
	respond(w, answer)
}

func (e *engine) createSource(w http.ResponseWriter, req *http.Request) {
	previous, err := requiredTag(req)
	if err != nil {
		respondError(w, req, err)
		return
	}
	var input sourceAPIInput
	if err = readScheduleBody(w, req, &input); err != nil {
		respondError(w, req, err)
		return
	}
	if input.ID == defaultSourceID {
		respondError(w, req, newScheduleError(http.StatusConflict, "id_exists", "The default source already exists."))
		return
	}
	e.changeSources(w, req, previous, &input, func(s *settings, items []map[string]any) ([]map[string]any, string, error) {
		if _, exists := s.sourceNamed(input.ID); exists {
			return nil, "", newScheduleError(http.StatusConflict, "id_exists", "A source with this ID already exists.")
		}
		raw, err := sourceInputMap(input, nil, s)
		if err != nil {
			return nil, "", err
		}
		items = append(items, raw)
		if input.Priority == nil {
			ids := orderedSourceIDs(s)
			ids = append(ids, input.ID)
			items, err = orderStoredSources(s, items, ids)
			if err != nil {
				return nil, "", err
			}
		}
		return items, input.ID, nil
	}, http.StatusCreated)
}

func (e *engine) replaceSource(w http.ResponseWriter, req *http.Request, id string) {
	previous, err := requiredTag(req)
	if err != nil {
		respondError(w, req, err)
		return
	}
	var input sourceAPIInput
	if err = readScheduleBody(w, req, &input); err != nil {
		respondError(w, req, err)
		return
	}
	e.changeSources(w, req, previous, &input, func(s *settings, items []map[string]any) ([]map[string]any, string, error) {
		config, exists := s.sourceNamed(id)
		if !exists {
			return nil, "", newScheduleError(http.StatusNotFound, "not_found", "This source does not exist.")
		}
		if input.ID != id {
			return nil, "", newScheduleError(http.StatusConflict, "id_mismatch", "The ID in the body does not match the address.")
		}
		if input.Kind != config.Kind {
			return nil, "", newScheduleError(http.StatusConflict, "kind_changed", "A source's kind cannot be changed.")
		}
		index, existing := storedSource(items, id)
		raw, err := sourceInputMap(input, existing, s)
		if err != nil {
			return nil, "", err
		}
		if index < 0 {
			items = append([]map[string]any{raw}, items...)
		} else {
			items[index] = raw
		}
		return items, id, nil
	}, http.StatusOK)
}

func (e *engine) deleteSource(w http.ResponseWriter, req *http.Request, id string) {
	previous, err := requiredTag(req)
	if err != nil {
		respondError(w, req, err)
		return
	}
	var input sourceDeleteInput
	if err = readScheduleBody(w, req, &input); err != nil {
		respondError(w, req, err)
		return
	}
	if id == defaultSourceID {
		respondError(w, req, newScheduleError(http.StatusConflict, "builtin_source", "The default source cannot be removed."))
		return
	}
	e.removeSource(w, req, previous, id, input)
}

type sourceChange func(*settings, []map[string]any) ([]map[string]any, string, error)

func (e *engine) changeSources(w http.ResponseWriter, req *http.Request, previous string, input *sourceAPIInput, change sourceChange, status int) {
	sourceChangeMu.Lock()
	defer sourceChangeMu.Unlock()
	e.mu.Lock()
	if strings.Trim(sourcesETag(e.pending), `"`) != previous {
		e.mu.Unlock()
		respondError(w, req, newScheduleError(http.StatusPreconditionFailed, "revision_changed", "The sources changed elsewhere. Read them again and merge your changes."))
		return
	}
	pending, active := e.pending, e.s
	e.mu.Unlock()
	items, selected, err := change(pending, cloneSourceMaps(pending.storedSources))
	if err != nil {
		respondError(w, req, err)
		return
	}
	next, err := effectiveWith(pending.file, pending.stored, pending.contextSet, items)
	if err != nil {
		respondError(w, req, invalidRequest(err.Error()))
		return
	}
	runtime, err := effectiveWith(active.file, active.stored, active.contextSet, items)
	if err != nil {
		respondError(w, req, invalidRequest(err.Error()))
		return
	}
	passID := ""
	if selected != "" && selected != allSourcesSelection && input != nil {
		config, _ := next.sourceNamed(selected)
		if err = sourceCredentialsAllowed(pending, config, *input); err != nil {
			respondError(w, req, err)
			return
		}
		old, existed := pending.sourceNamed(selected)
		if selected != defaultSourceID && (!existed || sourceConnectionDigest(old) != sourceConnectionDigest(config)) {
			if !sourceTestMatches(e, input.TestID, sourceConnectionDigest(config)) {
				respondError(w, req, sourceTestRequired())
				return
			}
			passID = input.TestID
		}
	}
	if err = prepareSourceClients(runtime); err != nil {
		respondError(w, req, err)
		return
	}
	e.mu.Lock()
	unchanged := e.pending == pending && e.s == active
	e.mu.Unlock()
	if !unchanged {
		respondError(w, req, newScheduleError(http.StatusPreconditionFailed, "revision_changed", "The settings changed elsewhere. Read them again and merge your changes."))
		return
	}
	backup, existed, err := readSettingsBackup(pending.file)
	if err != nil {
		respondError(w, req, err)
		return
	}
	disk := sourceDiskConfig(pending)
	if err = writeSettingsFile(pending.file, disk, items); err != nil {
		err = restoreSettingsBackup(pending.file, backup, existed, err)
		respondError(w, req, err)
		return
	}
	changes := sourceSettingChanges(pending, next)
	e.mu.Lock()
	if err = e.reopenSources(runtime); err != nil {
		e.mu.Unlock()
		err = restoreSettingsBackup(pending.file, backup, existed, err)
		respondError(w, req, err)
		return
	}
	e.s, e.pending = runtime, next
	consumeSourceTest(e, passID)
	events.configure(runtime)
	if len(changes) > 0 {
		events.emit(settingsChanged, where{}, settingsMessage(changes, false), fields{"changes": changes, "restart_required": false})
	}
	e.notify()
	tag := sourcesETag(next)
	w.Header().Set("ETag", tag)
	answer := map[string]any{"etag": tag}
	if selected == allSourcesSelection {
		answer["items"] = e.sourceItemsLocked(next)
	} else if selected != "" {
		config, _ := next.sourceNamed(selected)
		answer["item"] = e.sourceItemLocked(next, config)
	} else {
		answer["ok"] = true
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	respond(w, answer)
	e.mu.Unlock()
}

func sourceInputMap(input sourceAPIInput, existing map[string]any, s *settings) (map[string]any, error) {
	if !sourceIDPattern.MatchString(input.ID) {
		return nil, invalidRequest("The source ID is invalid.")
	}
	if input.Kind == "" {
		return nil, invalidRequest("The source kind is required.")
	}
	kind, exists := sourceKindNamed(input.Kind)
	if !exists {
		return nil, invalidRequest("The source kind is unknown.")
	}
	raw := map[string]any{"id": input.ID}
	if input.ID != defaultSourceID {
		raw["kind"] = input.Kind
	}
	setSourceCommon(raw, input)
	if input.ID == defaultSourceID {
		delete(raw, "schedule_by_name")
		delete(raw, "snapshot")
		delete(raw, "read_only")
	}
	known := map[string]sourceField{}
	for _, field := range kind.Fields {
		known[field.Key] = field
	}
	for key, encoded := range input.Fields {
		field, ok := known[key]
		if !ok || input.ID == defaultSourceID {
			return nil, invalidRequest(fmt.Sprintf("sources.%s.%s is unknown", input.ID, key))
		}
		value, err := decodeSourceField(field, encoded)
		if err != nil {
			return nil, invalidRequest(fmt.Sprintf("sources.%s.%s: %v", input.ID, key, err))
		}
		raw[key] = value
	}
	for _, field := range kind.Fields {
		key := input.ID + "." + field.Key
		if s.sourceEnv[key] != "" || field.Secret && raw[field.Key] == maskedSecret {
			preserveSourceValue(raw, existing, field.Key)
		}
	}
	for _, key := range sourceCommonKeys {
		if s.sourceEnv[input.ID+"."+key] != "" {
			preserveSourceValue(raw, existing, key)
		}
	}
	return raw, nil
}

func setSourceCommon(raw map[string]any, input sourceAPIInput) {
	if input.Name != nil {
		raw["name"] = *input.Name
	}
	if input.Enabled != nil {
		raw["enabled"] = *input.Enabled
	}
	if input.Priority != nil {
		raw["priority"] = *input.Priority
	}
	if input.ScheduleByName != nil {
		raw["schedule_by_name"] = *input.ScheduleByName
	}
	if input.Snapshot != nil {
		raw["snapshot"] = *input.Snapshot
	}
	if input.ReadOnly != nil {
		raw["read_only"] = *input.ReadOnly
	}
	if input.Timeout != nil {
		raw["timeout"] = *input.Timeout
	}
}

func decodeSourceField(field sourceField, encoded json.RawMessage) (any, error) {
	var value any
	switch field.Type {
	case "number":
		value = new(int)
	case "bool":
		value = new(bool)
	default:
		value = new(string)
	}
	if err := json.Unmarshal(encoded, value); err != nil {
		return nil, err
	}
	switch pointer := value.(type) {
	case *int:
		return *pointer, nil
	case *bool:
		return *pointer, nil
	case *string:
		return *pointer, nil
	}
	return nil, errors.New("unsupported source field")
}

func preserveSourceValue(raw, existing map[string]any, key string) {
	if value, ok := existing[key]; ok {
		raw[key] = value
	} else {
		delete(raw, key)
	}
}

func storedSource(items []map[string]any, id string) (int, map[string]any) {
	for i, item := range items {
		if item["id"] == id {
			return i, item
		}
	}
	return -1, nil
}

func sourceSettingChanges(before, after *settings) []map[string]any {
	oldValues, secrets := sourceSettingValues(before)
	newValues, newSecrets := sourceSettingValues(after)
	for key := range newSecrets {
		secrets[key] = true
	}
	keys := make([]string, 0, len(oldValues)+len(newValues))
	seen := map[string]bool{}
	for key := range oldValues {
		seen[key], keys = true, append(keys, key)
	}
	for key := range newValues {
		if !seen[key] {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	var changes []map[string]any
	for _, key := range keys {
		from, to := oldValues[key], newValues[key]
		if sameValue(from, to) {
			continue
		}
		if secrets[key] {
			from, to = hiddenValue(from), hiddenValue(to)
		}
		changes = append(changes, map[string]any{"key": key, "from": from, "to": to})
	}
	return changes
}

func sourceSettingValues(s *settings) (map[string]any, map[string]bool) {
	values, secrets := map[string]any{}, map[string]bool{}
	for _, config := range s.sourceList() {
		prefix := "sources." + config.ID + "."
		values[prefix+"kind"] = config.Kind
		values[prefix+"name"] = config.Name
		values[prefix+"enabled"] = config.Enabled
		values[prefix+"priority"] = config.Priority
		values[prefix+"schedule_by_name"] = config.ScheduleByName
		values[prefix+"snapshot"] = config.Snapshot
		values[prefix+"read_only"] = config.ReadOnly
		values[prefix+"timeout"] = config.Timeout.String()
		kind, _ := sourceKindNamed(config.Kind)
		for _, field := range kind.Fields {
			key := prefix + field.Key
			values[key] = sourceAPIValue(config.Fields[field.Key])
			secrets[key] = field.Secret
		}
	}
	return values, secrets
}
