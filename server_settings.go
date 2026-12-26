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

// saveSettings stores the settings that the browser sent. What needs no
// restart is used at once, by the log too. The caller holds e.mu.
func (e *engine) saveSettings(w http.ResponseWriter, r *http.Request, s *settings) {
	if err := settingsCheckTag(r, e.pending); err != nil {
		respondError(w, r, err)
		return
	}
	var input config
	if err := readJSON(w, r, &input); err != nil {
		apiError(w, 400, err)
		return
	}
	for key := range input["claude"] {
		if _, both := input["harness"][key]; both {
			apiError(w, 400, fmt.Errorf("claude.%s is the old name of harness.%s; send only harness.%s", key, key, key))
			return
		}
	}
	input = currentNames(input)
	if err := settingsReportCredentialsAllowed(e.pending, input); err != nil {
		respondError(w, r, err)
		return
	}
	stored := cloneConfig(e.pending.stored)
	for section, keys := range input {
		for key, v := range keys {
			if s.env[section+"."+key] != "" || isSecretSetting(section, key) && v == maskedSecret {
				delete(keys, key)
			}
		}
	}
	if allowed, ok := input["recurring"]["scripts_enabled"]; ok && allowed != s.flag("recurring", "scripts_enabled") {
		apiError(w, 400, errors.New("recurring.scripts_enabled can only be changed in the configuration file or environment"))
		return
	}
	if err := merge(stored, input); err != nil {
		apiError(w, 400, err)
		return
	}
	_, supplied := input["folders"]["context"]
	contextSet := e.pending.contextSet || supplied
	next, err := effectiveWith(s.file, stored, contextSet, e.pending.storedSources, e.pending.storedModels)
	if err != nil {
		apiError(w, 400, err)
		return
	}
	// Rows are saved in their exact form, however they were sent.
	if _, sent := input["schedule"]["windows"]; sent {
		stored["schedule"]["windows"] = next.list("schedule", "windows")
	}
	restart := false
	active := cloneConfig(stored)
	for _, section := range []string{"folders", "server"} {
		for key, v := range next.values[section] {
			requiresRestart := section == "folders" && key != "snapshot" && key != "run_id_format" && key != "schedule_by_name" && key != "context" || section == "server" && key != "username" && key != "password"
			if requiresRestart && v != s.values[section][key] {
				restart = true
				active[section][key] = s.stored[section][key]
			}
		}
	}
	runtime, err := effectiveWith(s.file, active, contextSet, e.pending.storedSources, e.pending.storedModels)
	if err != nil {
		apiError(w, 400, err)
		return
	}
	if r.Header.Get("If-Match") != "" && len(e.queue.Entries) > 0 && len(s.rows()) > 0 && len(runtime.rows()) == 0 {
		respondError(w, r, newScheduleError(http.StatusConflict, "queue_waiting", "Prompts are waiting in the chain. Keep a weekday or empty the chain before saving."))
		return
	}
	// Saving an unrelated setting must not opt an upgraded layout into context.
	disk := cloneConfig(stored)
	if !contextSet {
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
		failedRequest(r, 500, err)
		apiError(w, 500, err)
		return
	}
	changes := settingChanges(e.pending, next)
	contextChanged := s.str("folders", "context") != runtime.str("folders", "context")
	e.s = runtime
	e.pending = next
	events.configure(runtime)
	e.ensureContext(contextChanged)
	if len(changes) > 0 {
		events.emit(settingsChanged, where{}, settingsMessage(changes, restart), fields{"changes": changes, "restart_required": restart})
	}
	if e.recurring != nil {
		e.recurring.refresh(time.Now())
	}
	e.notify()
	view := e.settingsView()
	view["restart_required"] = restart
	respondSettings(w, view)
}

var settingsETagKey = newModelsETagKey()

// settingsETag changes with every change of a setting on the Settings page, also
// of a secret, and with a restart. The connection of the built-in model is left
// out: it belongs to the models, which have a tag of their own as the sources do.
func settingsETag(s *settings) string {
	values := cloneConfig(s.stored)
	for _, key := range modelReportKeys() {
		delete(values["report"], key)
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

func respondSettings(w http.ResponseWriter, view map[string]any) {
	w.Header().Set("ETag", view["etag"].(string))
	respond(w, view)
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
		}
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
// browser, hidden in settings.changed.
var secretSettings = [][2]string{{"report", "token"}, {"server", "password"}}

func isSecretSetting(section, key string) bool {
	return slices.Contains(secretSettings, [2]string{section, key})
}

// hiddenValue keeps only whether a secret is set.
func hiddenValue(value any) any {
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
	return view
}
func settingsView(s *settings) map[string]any {
	values := cloneConfig(s.values)
	values["report"]["url"] = publicModelURL(fieldText(values["report"]["url"]))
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
	return connectionCredentialsAllowed(oldURL, oldSecret, newURL, newSecret, retained,
		s.env["report.token"], s.env["report.url"], "NIGHTAGENT_REPORT_URL")
}
