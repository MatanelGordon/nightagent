package main

import (
	"crypto/hmac"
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

// The settings API: saving what the browser sent, and the settings.changed record.

// readSettings answers GET /api/settings. The look at the output folder can take
// folderCheckTime, so it is made outside the lock of the engine.
func (e *engine) readSettings(w http.ResponseWriter, r *http.Request) {
	warnings := outputWarnings(e.outputProblemsNow(r.Context()))
	e.mu.Lock()
	view := e.settingsView()
	e.mu.Unlock()
	view["warnings"] = warnings
	respondSettings(w, view)
}

// saveSettings stores the settings that the browser sent. What needs no
// restart is used at once, by the log too. The caller holds e.mu.
func (e *engine) saveSettings(w http.ResponseWriter, r *http.Request, s *settings) {
	if err := settingsCheckTag(r, e.pending); err != nil {
		respondError(w, r, err)
		return
	}
	input, err := readSettingsInput(w, r)
	if err != nil {
		apiError(w, 400, err)
		return
	}
	draft, err := draftSettings(e.pending, s, input)
	if err != nil {
		refuseSettings(w, r, err)
		return
	}
	if err := e.chainNeedsWeekday(r, s, draft.runtime); err != nil {
		respondError(w, r, err)
		return
	}
	if err := e.storeSettings(draft); err != nil {
		failedRequest(r, 500, err)
		apiError(w, 500, err)
		return
	}
	view := e.settingsView()
	view["restart_required"] = draft.restart
	respondSettings(w, view)
}

// readSettingsInput reads the sections of a save. The extra headers stay as they
// were sent, because a decode would drop a name that is there twice.
func readSettingsInput(w http.ResponseWriter, r *http.Request) (config, error) {
	var sections map[string]map[string]json.RawMessage
	if err := readJSON(w, r, &sections); err != nil {
		return nil, err
	}
	input := config{}
	for section, keys := range sections {
		input[section] = map[string]any{}
		for key, raw := range keys {
			if section == "report" && key == "extra_headers" {
				input[section][key] = raw
				continue
			}
			var value any
			if err := json.Unmarshal(raw, &value); err != nil {
				return nil, err
			}
			input[section][key] = value
		}
	}
	return input, nil
}

// hostSettings refuses what this API may not change: some settings belong to
// whoever runs the computer, and the access tokens are made by api/connect.
func hostSettings(input config, s, pending *settings) error {
	if allowed, ok := input["recurring"]["scripts_enabled"]; ok && allowed != s.flag("recurring", "scripts_enabled") {
		return errors.New("recurring.scripts_enabled can only be changed in the configuration file or environment")
	}
	if allowed, ok := input["mcp"]["hook_commands"]; ok && allowed != s.flag("mcp", "hook_commands") {
		return errors.New("mcp.hook_commands can only be changed in the configuration file or environment")
	}
	for _, scope := range []string{"read", "write"} {
		key := mcpTokenSetting(scope)
		if digest, ok := input["mcp"][key]; ok && digest != pending.str("mcp", key) {
			return fmt.Errorf("mcp.%s cannot be set here. Make a new token on Settings, Connect an AI", key)
		}
	}
	if hooks, ok := input["mcp"]["hooks"].([]hookConfig); ok && !s.flag("mcp", "hook_commands") && hookCommandsChanged(pending.hooks(), hooks) {
		return errors.New("mcp.hooks: a hook may run a command only when mcp.hook_commands is true in the configuration file or environment. A url needs no permission")
	}
	return nil
}

// applySettings stores a change that NightAgent itself makes, such as the
// digest of a new token, and uses it. The caller holds e.mu.
func (e *engine) applySettings(input config) error {
	draft, err := draftOf(e.pending, e.s, input)
	if err != nil {
		return err
	}
	return e.storeSettings(draft)
}

// storeSettings writes a draft to the settings file and uses it. The caller holds e.mu.
func (e *engine) storeSettings(draft savedDraft) error {
	s, stored, next, runtime := e.s, draft.stored, draft.next, draft.runtime
	// Saving an unrelated setting must not opt an upgraded layout into context.
	disk := cloneConfig(stored)
	if !draft.contextSet {
		delete(disk["folders"], "context")
	}
	backup, existed, err := readSettingsBackup(s.file)
	if err == nil {
		err = writeSettingsFile(s.file, disk, e.pending.storedSources)
		if err == nil {
			err = e.reopenSources(runtime)
		}
		if err != nil { // The old settings stay in use, so the file says them too.
			err = errors.Join(err, restoreSettingsBackup(s.file, backup, existed))
		}
	}
	if err != nil {
		return err
	}
	changes := settingChanges(e.pending, next)
	contextChanged := s.str("folders", "context") != runtime.str("folders", "context")
	e.s = runtime
	e.pending = next
	events.configure(runtime)
	e.ensureContext(contextChanged)
	if len(changes) > 0 {
		events.emit(settingsChanged, where{}, settingsMessage(changes, draft.restart), fields{"changes": changes, "restart_required": draft.restart})
	}
	if e.recurring != nil {
		e.recurring.refresh(time.Now())
	}
	e.notify()
	return nil
}

var settingsETagKey = newModelsETagKey()

// settingsETag changes with every change of a setting on the Settings page, also
// of a secret, and with a restart. The connection of the built-in model is left
// out: it belongs to the models, which have a tag of their own as the sources do.
// So are the access tokens, which api/connect makes while the page is open.
func settingsETag(s *settings) string {
	values := cloneConfig(s.stored)
	for _, key := range modelReportKeys() {
		delete(values["report"], key)
	}
	for _, scope := range []string{"read", "write"} {
		delete(values["mcp"], mcpTokenSetting(scope))
	}
	return secretETag(settingsETagKey, values)
}

// secretETag is a tag for a value that may hold secrets. Without the key nobody
// can try secrets against it.
func secretETag(key []byte, value any) string {
	b, _ := json.Marshal(value) // Settings are plain values, so it does not fail.
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write(b) // It never fails.
	return `"` + hex.EncodeToString(mac.Sum(nil)) + `"`
}

// settingsCheckTag refuses a request that was made for other settings than s.
// Without If-Match it asks nothing.
func settingsCheckTag(r *http.Request, s *settings) error {
	tag, err := queueOptionalTag(r)
	if err != nil || tag == "" || tag == strings.Trim(settingsETag(s), `"`) {
		return err
	}
	return newScheduleError(http.StatusPreconditionFailed, "settings_changed", "The settings changed elsewhere. Read them again and merge your changes.")
}

// chainNeedsWeekday refuses to remove the last weekday while prompts wait in the
// chain. Without If-Match it asks nothing. The caller holds e.mu.
func (e *engine) chainNeedsWeekday(r *http.Request, running, next *settings) error {
	if r.Header.Get("If-Match") == "" || len(e.queue.Entries) == 0 || len(running.rows()) == 0 || len(next.rows()) > 0 {
		return nil
	}
	return newScheduleError(http.StatusConflict, "queue_waiting", "Prompts are waiting in the chain. Keep a weekday or empty the chain before saving.")
}

func respondSettings(w http.ResponseWriter, view map[string]any) {
	w.Header().Set("ETag", view["etag"].(string))
	respond(w, view)
}

// refuseSettings answers a save that cannot be made of what the browser sent.
func refuseSettings(w http.ResponseWriter, r *http.Request, err error) {
	var issue *scheduleError
	if errors.As(err, &issue) {
		respondError(w, r, err)
		return
	}
	apiError(w, 400, err)
}

// savedDraft is what a save makes of the saved settings.
type savedDraft struct {
	stored     config
	contextSet bool
	next       *settings // from the restart on
	runtime    *settings // until then
	restart    bool      // whether the two differ
}

// draftSettings applies what the browser sent to the saved settings, or says
// why it is refused. It changes nothing but input.
func draftSettings(saved, running *settings, input config) (savedDraft, error) {
	for key := range input["claude"] {
		if _, both := input["harness"][key]; both {
			return savedDraft{}, fmt.Errorf("claude.%s is the old name of harness.%s; send only harness.%s", key, key, key)
		}
	}
	input = currentNames(input)
	if err := settingsReportCredentialsAllowed(saved, input); err != nil {
		return savedDraft{}, err
	}
	for section, keys := range input {
		for key, v := range keys {
			if running.env[section+"."+key] != "" || isSecretSetting(section, key) && v == maskedSecret {
				delete(keys, key)
			}
		}
	}
	if raw, ok := input["report"]["extra_headers"]; ok {
		headers, err := sentExtraHeaders(rawJSON(raw), saved.stored["report"]["extra_headers"])
		if err != nil {
			return savedDraft{}, fmt.Errorf("report.extra_headers: %w", err)
		}
		input["report"]["extra_headers"] = headers
	}
	if text, ok := input["report"]["extra_body"]; ok && text == nil {
		return savedDraft{}, fmt.Errorf("report.extra_body: %w", errBodyText)
	}
	if raw, ok := input["mcp"]["hooks"]; ok {
		hooks, err := withHookURLs(raw, saved.hooks())
		if err != nil {
			return savedDraft{}, err
		}
		input["mcp"]["hooks"] = hooks
	}
	if err := hostSettings(input, running, saved); err != nil {
		return savedDraft{}, err
	}
	return draftOf(saved, running, input)
}

// rawJSON is a value of a save as JSON, as it was sent when that was kept.
func rawJSON(value any) []byte {
	if raw, ok := value.(json.RawMessage); ok {
		return raw
	}
	return encodeJSON(value, false)
}

// draftOf is what a change makes of the saved settings, whoever asked for it.
func draftOf(saved, running *settings, input config) (savedDraft, error) {
	stored := cloneConfig(saved.stored)
	if err := merge(stored, input); err != nil {
		return savedDraft{}, err
	}
	_, supplied := input["folders"]["context"]
	draft := savedDraft{stored: stored, contextSet: saved.contextSet || supplied}
	var err error
	draft.next, err = effectiveWith(running.file, stored, draft.contextSet, saved.storedSources, saved.storedModels)
	if err == nil {
		err = outputSaveRefusal(saved, draft.next)
	}
	if err != nil {
		return savedDraft{}, err
	}
	// Rows are saved in their exact form, however they were sent.
	if _, sent := input["schedule"]["windows"]; sent {
		stored["schedule"]["windows"] = draft.next.list("schedule", "windows")
	}
	active := cloneConfig(stored)
	for _, section := range []string{"folders", "server"} {
		for key, v := range draft.next.values[section] {
			requiresRestart := section == "folders" && key != "snapshot" && key != "run_id_format" && key != "schedule_by_name" && key != "context" || section == "server" && key != "username" && key != "password"
			if requiresRestart && v != running.values[section][key] {
				draft.restart = true
				active[section][key] = running.stored[section][key]
			}
		}
	}
	draft.runtime, err = effectiveWith(running.file, active, draft.contextSet, saved.storedSources, saved.storedModels)
	if err == nil { // Compared with what runs, so that a save can repair a folder that stays in use until the restart.
		err = outputSaveRefusal(running, draft.runtime)
	}
	if err != nil {
		return savedDraft{}, fmt.Errorf("%w, with the values that are in use until the restart", err)
	}
	return draft, nil
}

// settingChanges lists each setting that differs, as key, from and to, in the
// order of the keys. Secret values are hidden.
func settingChanges(before, after *settings) []map[string]any {
	var keys []string
	for _, values := range []config{before.values, after.values} {
		for section, settings := range values {
			for key := range settings {
				if name := section + "." + key; !slices.Contains(keys, name) {
					keys = append(keys, name)
				}
			}
		}
	}
	sort.Strings(keys)
	var changes []map[string]any
	for _, name := range keys {
		section, key, _ := strings.Cut(name, ".")
		from, to := before.values[section][key], after.values[section][key]
		if sameValue(from, to) {
			continue
		}
		if isSecretSetting(section, key) {
			from, to = hiddenValue(from), hiddenValue(to)
		} else if section == "report" && key == "url" {
			from, to = publicModelURL(fieldText(from)), publicModelURL(fieldText(to))
		} else if section == "report" && key == "extra_body" {
			from, to = extraBodyNames(from), extraBodyNames(to)
		}
		from, to = hookNames(from), hookNames(to)
		changes = append(changes, map[string]any{"key": name, "from": from, "to": to})
	}
	return changes
}

func sameValue(a, b any) bool {
	ab, aErr := json.Marshal(a)
	bb, bErr := json.Marshal(b)
	return aErr == nil && bErr == nil && string(ab) == string(bb)
}

// secretSettings are the settings whose values are secrets: masked in the
// browser, hidden in settings.changed. report.extra_headers is one too, but it
// has a mask for each of its values.
var secretSettings = [][2]string{{"report", "token"}, {"server", "password"}, {"mcp", "read_token_sha256"}, {"mcp", "write_token_sha256"}}

func isSecretSetting(section, key string) bool {
	return slices.Contains(secretSettings, [2]string{section, key}) || section == "report" && key == "extra_headers"
}

// hiddenValue keeps only whether a secret is set.
func hiddenValue(value any) any {
	if headers, ok := value.(map[string]string); ok && len(headers) == 0 {
		return ""
	}
	if fieldText(value) == "" {
		return value
	}
	return "[hidden]"
}

func settingsMessage(changes []map[string]any, restart bool) string {
	var keys []string
	for _, c := range changes {
		keys = append(keys, c["key"].(string))
	}
	message := fmt.Sprintf("Settings were saved: %s changed", strings.Join(keys, ", "))
	if restart {
		message += ". Some take effect after a restart"
	}
	return message
}

func (e *engine) settingsView() map[string]any {
	view := settingsView(e.pending)
	restart := false
	for _, section := range []string{"folders", "server"} {
		for key, v := range e.pending.values[section] {
			if v != e.s.values[section][key] {
				restart = true
			}
		}
	}
	view["restart_required"] = restart
	view["etag"] = settingsETag(e.pending)
	view["warnings"] = outputWarnings(e.pending.outputProblem, e.s.outputProblem)
	return view
}
func settingsView(s *settings) map[string]any {
	values := cloneConfig(s.values)
	values["report"]["url"] = publicModelURL(fieldText(values["report"]["url"]))
	values["report"]["extra_headers"] = publicExtraHeaders(s.values["report"]["extra_headers"].(map[string]string))
	values["mcp"]["hooks"] = publicHooks(s.hooks())
	for _, key := range secretSettings {
		if values[key[0]][key[1]] != "" {
			values[key[0]][key[1]] = maskedSecret
		}
	}
	return map[string]any{"values": values, "environment": s.env, "harness_presets": harnessPresets()}
}

func settingsReportCredentialsAllowed(s *settings, input config) error {
	report := input["report"]
	if report == nil {
		return nil
	}
	oldURL, oldSecret := s.str("report", "url"), s.str("report", "token")
	if sent, ok := report["url"].(string); ok && retainedPublicModelURL(sent, oldURL) {
		delete(report, "url")
	}
	newURL := oldURL
	if sent, ok := report["url"].(string); ok {
		if _, _, hasCredential := modelURLCredential(sent); hasCredential {
			return fieldError("invalid_settings", "report.url", modelURLCredentialMessage)
		}
		if s.env["report.url"] == "" {
			newURL = sent
		}
	}
	rawToken, tokenSent := report["token"]
	retained := !tokenSent || fieldText(rawToken) == maskedSecret
	newSecret := oldSecret
	if tokenSent && s.env["report.token"] == "" && !retained {
		newSecret = fieldText(rawToken)
	}
	if newURL == "" {
		return nil
	}
	headers, headersSent := report["extra_headers"]
	had := len(s.values["report"]["extra_headers"].(map[string]string)) > 0
	if err := extraHeadersMayMove(oldURL, newURL, had, had, retainsExtraHeaders(rawJSON(headers), headersSent), s.env["report.extra_headers"], s.env["report.url"]); err != nil {
		return err
	}
	return connectionCredentialsAllowed(oldURL, oldSecret, newURL, newSecret, retained,
		s.env["report.token"], s.env["report.url"], "NIGHTAGENT_REPORT_URL")
}
