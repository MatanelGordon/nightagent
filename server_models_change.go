package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strings"
)

var writeModelSettings = writeSettingsFileWithModels

type modelUpdate struct {
	pending, active *settings
	stored          config
	items           []map[string]any
	next, runtime   *settings
	selected        string
	moved           []modelMove
}

func (e *engine) createModel(w http.ResponseWriter, req *http.Request) {
	previous, err := requiredTag(req)
	if err != nil {
		respondError(w, req, err)
		return
	}
	var input modelAPIInput
	if err = readScheduleBody(w, req, &input); err != nil {
		respondError(w, req, err)
		return
	}
	if input.ID == defaultModelID {
		respondError(w, req, newScheduleError(http.StatusConflict, "id_exists", "The default model already exists."))
		return
	}
	e.changeModel(w, req, previous, input, true, http.StatusCreated)
}

func (e *engine) replaceModel(w http.ResponseWriter, req *http.Request, id string) {
	previous, err := requiredTag(req)
	if err != nil {
		respondError(w, req, err)
		return
	}
	var input modelAPIInput
	if err = readScheduleBody(w, req, &input); err != nil {
		respondError(w, req, err)
		return
	}
	if input.ID != id {
		respondError(w, req, newScheduleError(http.StatusConflict, "id_mismatch", "The ID in the body does not match the address."))
		return
	}
	e.changeModel(w, req, previous, input, false, http.StatusOK)
}

func (e *engine) changeModel(w http.ResponseWriter, req *http.Request, previous string, input modelAPIInput, create bool, status int) {
	pending, active, err := e.modelSettings(previous)
	if err != nil {
		respondError(w, req, err)
		return
	}
	old, exists := pending.modelNamed(input.ID)
	if create && exists {
		respondError(w, req, newScheduleError(http.StatusConflict, "id_exists", "A model with this ID already exists."))
		return
	}
	if !create && !exists {
		respondError(w, req, newScheduleError(http.StatusNotFound, "not_found", "This model does not exist."))
		return
	}
	if exists && input.Kind != old.Kind {
		respondError(w, req, newScheduleError(http.StatusConflict, "kind_changed", "A model's kind cannot be changed."))
		return
	}
	next, stored, items, moved, err := modelDraft(pending, input)
	if err != nil {
		respondError(w, req, err)
		return
	}
	if err = modelCredentialsAllowed(pending, next, input); err != nil {
		respondError(w, req, err)
		return
	}
	selected, _ := next.modelNamed(input.ID)
	passID := ""
	if !exists || modelConnectionDigest(old) != modelConnectionDigest(selected) {
		if !e.sourceTests.matches(input.TestID, modelConnectionDigest(selected)) {
			respondError(w, req, modelTestRequired())
			return
		}
		passID = input.TestID
	}
	update, err := newModelUpdate(pending, active, stored, items, input.ID, moved, next)
	if err != nil {
		respondError(w, req, err)
		return
	}
	if err = prepareSourceClients(update.runtime); err != nil {
		respondError(w, req, err)
		return
	}
	e.mu.Lock()
	if err = e.saveModelUpdate(update); err != nil {
		e.mu.Unlock()
		respondError(w, req, err)
		return
	}
	e.sourceTests.consume(passID)
	tag := modelsETag(update.next)
	item, _ := update.next.modelNamed(input.ID)
	answer := map[string]any{"item": modelItem(update.next, item), "items": modelItems(update.next), "etag": tag, "moved": update.moved}
	e.mu.Unlock()
	w.Header().Set("ETag", tag)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	respond(w, answer)
}

func (e *engine) deleteModel(w http.ResponseWriter, req *http.Request, id string) {
	previous, err := requiredTag(req)
	if err != nil {
		respondError(w, req, err)
		return
	}
	var input struct{}
	if err = readScheduleBody(w, req, &input); err != nil {
		respondError(w, req, err)
		return
	}
	pending, active, err := e.modelSettings(previous)
	if err != nil {
		respondError(w, req, err)
		return
	}
	if _, exists := pending.modelNamed(id); !exists {
		respondError(w, req, newScheduleError(http.StatusNotFound, "not_found", "This model does not exist."))
		return
	}
	if variable := modelDeleteLock(pending, id); variable != "" {
		respondError(w, req, newScheduleError(http.StatusConflict, "locked_by_environment", "This model is set by "+variable+". Change that environment variable first."))
		return
	}
	stored := cloneConfig(pending.stored)
	items := cloneSourceMaps(pending.storedModels)
	index, _ := storedModel(items, id)
	if index >= 0 {
		items = slices.Delete(items, index, index+1)
	}
	if id == defaultModelID {
		stored["report"]["url"] = ""
		stored["report"]["model"] = ""
		stored["report"]["token"] = ""
		stored["report"]["extra_headers"] = map[string]string{}
		stored["report"]["extra_body"] = ""
	}
	next, err := effectiveWith(pending.file, stored, pending.contextSet, pending.storedSources, items)
	if err != nil {
		respondError(w, req, invalidRequest(err.Error()))
		return
	}
	update, err := newModelUpdate(pending, active, stored, items, id, []modelMove{}, next)
	if err != nil {
		respondError(w, req, err)
		return
	}
	if err = prepareSourceClients(update.runtime); err != nil {
		respondError(w, req, err)
		return
	}
	e.mu.Lock()
	if err = e.saveModelUpdate(update); err != nil {
		e.mu.Unlock()
		respondError(w, req, err)
		return
	}
	tag := modelsETag(update.next)
	answer := map[string]any{"items": modelItems(update.next), "etag": tag, "moved": update.moved}
	e.mu.Unlock()
	w.Header().Set("ETag", tag)
	respond(w, answer)
}

func modelDeleteLock(s *settings, id string) string {
	if id == defaultModelID {
		for _, key := range []string{"url", "model", "token", "extra_headers", "extra_body"} {
			if variable := s.modelEnv[id+"."+key]; variable != "" {
				return variable
			}
		}
		return ""
	}
	for key, variable := range s.modelEnv {
		model, _, _ := strings.Cut(key, ".")
		if model == id {
			return variable
		}
	}
	return ""
}

func (e *engine) modelSettings(previous string) (pending, active *settings, err error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if strings.Trim(modelsETag(e.pending), `"`) != previous {
		return nil, nil, newScheduleError(http.StatusPreconditionFailed, "revision_changed", "The models changed elsewhere. Read them again and merge your changes.")
	}
	return e.pending, e.s, nil
}

func newModelUpdate(pending, active *settings, stored config, items []map[string]any, selected string, moved []modelMove, next *settings) (*modelUpdate, error) {
	runtimeStored := cloneConfig(active.stored)
	for _, key := range modelReportKeys() {
		runtimeStored["report"][key] = stored["report"][key]
	}
	runtime, err := effectiveWith(active.file, runtimeStored, active.contextSet, active.storedSources, items)
	if err != nil {
		return nil, invalidRequest(err.Error())
	}
	return &modelUpdate{pending: pending, active: active, stored: stored, items: items, next: next, runtime: runtime, selected: selected, moved: moved}, nil
}

func (e *engine) saveModelUpdate(update *modelUpdate) error {
	if e.pending != update.pending || e.s != update.active {
		return newScheduleError(http.StatusPreconditionFailed, "revision_changed", "The settings changed elsewhere. Read them again and merge your changes.")
	}
	backup, existed, err := readSettingsBackup(update.pending.file)
	if err != nil {
		return err
	}
	err = writeModelSettings(update.pending.file, sourceDiskConfig(update.next), update.pending.storedSources, update.items)
	if err == nil {
		err = e.reopenSources(update.runtime)
	}
	if err != nil {
		if restore := restoreSettingsBackup(update.pending.file, backup, existed); restore != nil {
			return errors.Join(err, restore)
		}
		return err
	}
	changes := modelSettingChanges(update.pending, update.next)
	e.s, e.pending = update.runtime, update.next
	events.configure(update.runtime)
	if len(changes) > 0 {
		events.emit(settingsChanged, where{}, settingsMessage(changes, false), fields{"changes": changes, "restart_required": false})
	}
	e.notify()
	return nil
}

func modelDraft(s *settings, input modelAPIInput) (*settings, config, []map[string]any, []modelMove, error) {
	items := cloneSourceMaps(s.storedModels)
	_, existing := storedModel(items, input.ID)
	raw, report, desiredUses, err := modelInputMap(input, existing, s)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	items, moved, err := moveModelUses(s, items, input.ID, desiredUses)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	if index, _ := storedModel(items, input.ID); index < 0 {
		items = append(items, raw)
	} else {
		items[index] = raw
	}
	stored := cloneConfig(s.stored)
	for key, value := range report {
		stored["report"][key] = value
	}
	draft, err := effectiveWith(s.file, stored, s.contextSet, s.storedSources, items)
	if err != nil {
		return nil, nil, nil, nil, invalidRequest(err.Error())
	}
	return draft, stored, items, moved, nil
}

func modelInputMap(input modelAPIInput, existing map[string]any, s *settings) (map[string]any, map[string]any, []string, error) {
	if !sourceIDPattern.MatchString(input.ID) {
		return nil, nil, nil, invalidRequest("The model ID is invalid.")
	}
	if input.Kind == "" {
		return nil, nil, nil, invalidRequest("The model kind is required.")
	}
	kind, exists := modelKindNamed(input.Kind)
	if !exists {
		return nil, nil, nil, invalidRequest("The model kind is unknown.")
	}
	uses, err := modelUseList(input.Uses)
	if err != nil {
		return nil, nil, nil, invalidRequest("The model uses are invalid.")
	}
	for _, use := range uses {
		if !slices.ContainsFunc(modelUses, func(item modelUse) bool { return item.Name == use }) {
			return nil, nil, nil, invalidRequest("The model use is unknown: " + use + ".")
		}
	}
	if s.modelEnv[input.ID+".uses"] != "" {
		if current, ok := s.modelNamed(input.ID); ok {
			uses = current.Uses
		}
	}
	raw := map[string]any{"id": input.ID, "name": input.Name, "uses": slices.Clone(input.Uses)}
	if input.ID != defaultModelID {
		raw["kind"] = input.Kind
	}
	if s.modelEnv[input.ID+".name"] != "" {
		preserveSourceValue(raw, existing, "name")
	}
	if s.modelEnv[input.ID+".uses"] != "" {
		preserveSourceValue(raw, existing, "uses")
	}
	known := map[string]modelField{}
	for _, field := range kind.Fields {
		known[field.Key] = field
	}
	for key := range input.Fields {
		if _, ok := known[key]; !ok {
			return nil, nil, nil, invalidRequest(fmt.Sprintf("models.%s.%s is unknown", input.ID, key))
		}
	}
	report := map[string]any{}
	effectiveModel, hasEffectiveModel := s.modelNamed(input.ID)
	for _, field := range kind.Fields {
		value := field.Default
		if input.ID == defaultModelID {
			value = s.stored["report"][field.Key]
		} else if saved, ok := existing[field.Key]; ok {
			value = saved
		}
		savedValue := value
		savedURL := fieldText(savedValue)
		if field.Key == "url" && hasEffectiveModel {
			savedURL = effectiveModel.URL
		}
		retainedURL := false
		fieldSent := false
		if encoded, ok := input.Fields[field.Key]; ok && (field.Type != "headers" || s.modelEnv[input.ID+"."+field.Key] == "") {
			fieldSent = true
			if field.Type == "headers" {
				value, err = sentExtraHeaders(encoded, savedValue)
			} else {
				value, err = decodeModelField(field, encoded)
			}
			if err != nil {
				return nil, nil, nil, invalidRequest(fmt.Sprintf("models.%s.%s: %v", input.ID, field.Key, err))
			}
		}
		if field.Key == "url" && retainedPublicModelURL(fieldText(value), savedURL) {
			value = savedURL
			retainedURL = true
		}
		if field.Key == "url" {
			if _, _, hasCredential := modelURLCredential(fieldText(value)); hasCredential && fieldSent && !retainedURL {
				return nil, nil, nil, fieldError("invalid_request", "fields.url", modelURLCredentialMessage)
			}
		}
		locked := s.modelEnv[input.ID+"."+field.Key] != "" || field.Secret && fieldText(value) == maskedSecret
		if locked {
			if input.ID == defaultModelID {
				value = s.stored["report"][field.Key]
			} else if saved, ok := existing[field.Key]; ok {
				value = saved
			} else {
				continue
			}
		}
		if input.ID == defaultModelID {
			report[field.Key] = value
		} else {
			raw[field.Key] = value
		}
	}
	return raw, report, uses, nil
}

func decodeModelField(field modelField, encoded json.RawMessage) (any, error) {
	switch field.Type {
	case "number":
		var value int
		return value, json.Unmarshal(encoded, &value)
	case "decimal":
		var value float64
		return value, json.Unmarshal(encoded, &value)
	case "json":
		var value any
		if err := json.Unmarshal(encoded, &value); err != nil {
			return nil, err
		}
		if _, ok := value.(string); !ok {
			return nil, errBodyText
		}
		return readExtraBody(value)
	default:
		var value string
		return value, json.Unmarshal(encoded, &value)
	}
}

// sentExtraHeaders are the headers of a request, with the values of saved for
// its masks.
func sentExtraHeaders(raw []byte, saved any) (map[string]string, error) {
	known, err := readExtraHeaders(saved)
	if err != nil {
		return nil, err
	}
	return restoreExtraHeaders(raw, known)
}

func moveModelUses(s *settings, items []map[string]any, id string, uses []string) ([]map[string]any, []modelMove, error) {
	moved := make([]modelMove, 0)
	removed := map[string][]string{}
	owners := make([]modelConfig, 0)
	for _, use := range uses {
		owner, ok := s.modelFor(use)
		if !ok || owner.ID == id {
			continue
		}
		if variable := s.modelEnv[owner.ID+".uses"]; variable != "" {
			return nil, nil, newScheduleError(http.StatusConflict, "locked_by_environment", "The "+use+" use is set by "+variable+". Change that environment variable first.")
		}
		moved = append(moved, modelMove{Use: use, From: owner.ID})
		if _, seen := removed[owner.ID]; !seen {
			owners = append(owners, owner)
		}
		removed[owner.ID] = append(removed[owner.ID], use)
	}
	for _, owner := range owners {
		remaining := slices.DeleteFunc(slices.Clone(owner.Uses), func(use string) bool {
			return slices.Contains(removed[owner.ID], use)
		})
		index, raw := storedModel(items, owner.ID)
		if index < 0 {
			items = append(items, map[string]any{"id": owner.ID, "uses": remaining})
			continue
		}
		raw["uses"] = remaining
	}
	return items, moved, nil
}

func storedModel(items []map[string]any, id string) (int, map[string]any) {
	for i, item := range items {
		if item["id"] == id {
			return i, item
		}
	}
	return -1, nil
}

func modelSettingChanges(before, after *settings) []map[string]any {
	oldValues, secrets := modelSettingValues(before)
	newValues, newSecrets := modelSettingValues(after)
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
	changes := make([]map[string]any, 0)
	for _, key := range keys {
		from, to := oldValues[key], newValues[key]
		if sameValue(from, to) {
			continue
		}
		if secrets[key] {
			from, to = hiddenValue(from), hiddenValue(to)
		} else if strings.HasSuffix(key, ".extra_body") {
			from, to = extraBodyNames(from), extraBodyNames(to)
		}
		changes = append(changes, map[string]any{"key": key, "from": from, "to": to})
	}
	return changes
}

func modelSettingValues(s *settings) (map[string]any, map[string]bool) {
	values, secrets := map[string]any{}, map[string]bool{}
	for _, model := range s.modelList() {
		prefix := "models." + model.ID + "."
		values[prefix+"kind"] = model.Kind
		values[prefix+"name"] = model.Name
		values[prefix+"uses"] = model.Uses
		values[prefix+"url"] = publicModelURL(model.URL)
		values[prefix+"model"] = model.Model
		values[prefix+"token"] = model.Token
		values[prefix+"context_window"] = model.ContextWindow
		values[prefix+"reserved_output"] = model.ReservedOutput
		values[prefix+"reasoning_effort"] = model.ReasoningEffort
		values[prefix+"temperature"] = model.Temperature
		values[prefix+"request_timeout"] = model.RequestTimeout.String()
		values[prefix+"chars_per_token"] = model.CharsPerToken
		values[prefix+"extra_headers"] = model.ExtraHeaders
		values[prefix+"extra_body"] = model.ExtraBody
		secrets[prefix+"token"], secrets[prefix+"extra_headers"] = true, true
	}
	return values, secrets
}
