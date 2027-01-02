package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	scheduleVersion      = 1
	maxScheduleFileBytes = 64 << 10
	maxScheduleNameRunes = 120
	minInstantYear       = 1970
	maxInstantYear       = 2999

	schedulePromptFile   = "prompt.md"
	scheduleSettingsFile = "settings.json"
	scheduleScriptFile   = "next.js"
)

var (
	scheduleIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)
	// Route names and Windows device names cannot be folder IDs.
	reservedScheduleID = regexp.MustCompile(`^(new|preview|con|prn|aux|nul|com[0-9]|lpt[0-9])$`)
	quotedYAML         = regexp.MustCompile("`[^`]*`")
	instantPattern     = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d{1,3})?(Z|[+-]\d{2}:\d{2})$`)
)

// scheduleError is both the HTTP error body and the issue shown beside a
// schedule. Fields uses the dotted property paths of the API request.
type scheduleError struct {
	Message   string            `json:"error"`
	Code      string            `json:"code"`
	Fields    map[string]string `json:"fields,omitempty"`
	Retryable bool              `json:"retryable"`
	Status    int               `json:"-"`
}

func (e *scheduleError) Error() string { return e.Message }

// newScheduleError cleans the message, because parts of it can come from a file.
func newScheduleError(status int, code, message string) *scheduleError {
	return &scheduleError{Status: status, Code: code, Message: oneLine(message)}
}

// oneLine replaces control characters, which could break a list or a terminal.
func oneLine(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, text)
}

// fieldError reports a problem with one property of a definition.
func fieldError(code, field, message string) *scheduleError {
	err := newScheduleError(http.StatusUnprocessableEntity, code, message)
	err.Fields = map[string]string{field: err.Message}
	return err
}

// under returns a copy whose field paths start with prefix.
func (e *scheduleError) under(prefix string) *scheduleError {
	moved := *e
	moved.Fields = map[string]string{}
	for field, message := range e.Fields {
		moved.Fields[strings.TrimSuffix(prefix+"."+field, ".")] = message
	}
	return &moved
}

type scheduleRule struct {
	Type       string   `json:"type"`
	At         string   `json:"at,omitempty"`
	Days       []string `json:"days,omitempty"`
	Expression string   `json:"expression,omitempty"`
	Every      string   `json:"every,omitempty"`
	Anchor     string   `json:"anchor,omitempty"`
}

type scheduleSettings struct {
	Version  int          `json:"version"`
	Name     string       `json:"name"`
	Enabled  bool         `json:"enabled"`
	Timezone string       `json:"timezone"`
	Schedule scheduleRule `json:"schedule"`
}

// scheduleFiles holds the exact bytes of a definition. A nil slice means the
// file is missing.
type scheduleFiles struct{ Prompt, Settings, Script []byte }

// byName lists the managed files in the order used for revisions.
func (f scheduleFiles) byName() []namedFile {
	return []namedFile{{schedulePromptFile, f.Prompt}, {scheduleSettingsFile, f.Settings}, {scheduleScriptFile, f.Script}}
}

type namedFile struct {
	name    string
	content []byte
}

// definition is one parsed schedule folder. Issue is set when it cannot run.
type definition struct {
	ID       string
	Revision string
	Files    scheduleFiles
	Settings scheduleSettings
	Options  overrides
	Issue    *scheduleError
	// Protected says why a managed save must not replace this folder.
	Protected string
}

func parseDefinition(id string, files scheduleFiles) definition {
	d := definition{ID: id, Files: files, Revision: scheduleRevision(id, files)}
	settings, issue := parseScheduleSettings(files.Settings)
	d.Settings = settings
	if issue != nil {
		d.Issue = issue.under("settings")
		if issue.Code == "unsupported_version" {
			d.Protected = issue.Message
		}
		return d
	}
	if d.Options, issue = parseSchedulePrompt(files.Prompt); issue != nil {
		d.Issue = issue
		return d
	}
	d.Issue = checkScriptPresence(settings.Schedule.Type, files.Script)
	return d
}

func scheduleRevision(id string, files scheduleFiles) string {
	hash := sha256.New()
	fmt.Fprintf(hash, "v1 %s\n", id)
	for _, file := range files.byName() {
		fmt.Fprintf(hash, "%s %t %d\n", file.name, file.content != nil, len(file.content))
		hash.Write(file.content)
	}
	return hex.EncodeToString(hash.Sum(nil)[:16])
}

// timing identifies everything that decides when a schedule runs. Formatting,
// the name and the prompt do not change it.
func (d definition) timing() string {
	zone := d.Settings.Timezone
	if d.Settings.Schedule.Type == "interval" {
		zone = "" // Intervals are absolute, so the zone only affects display.
	}
	b, _ := json.Marshal(d.Settings.Schedule)
	hash := sha256.New()
	fmt.Fprintf(hash, "%s\n%s\n%s", b, zone, d.Files.Script)
	return hex.EncodeToString(hash.Sum(nil)[:16])
}

// checkText applies the limits shared by all three files. Code names the
// error to use for unusable content and field the request property it came from.
func checkText(code, field, file string, b []byte) *scheduleError {
	switch {
	case b == nil:
		return fieldError(code, field, file+" is missing.")
	case len(b) > maxScheduleFileBytes:
		err := fieldError("too_large", field, fmt.Sprintf("%s is larger than %d KiB.", file, maxScheduleFileBytes>>10))
		err.Status = http.StatusRequestEntityTooLarge
		return err
	case !utf8.Valid(b) || bytes.IndexByte(b, 0) >= 0:
		return fieldError(code, field, file+" must be UTF-8 text.")
	}
	return nil
}

func parseSchedulePrompt(raw []byte) (overrides, *scheduleError) {
	if err := checkText("invalid_prompt", "prompt", schedulePromptFile, raw); err != nil {
		return overrides{}, err
	}
	_, options, issue := parseMarkdown(raw)
	if issue != "" {
		// Issues appear in lists, and YAML errors quote the rejected value.
		return options, fieldError("invalid_prompt", "prompt", quotedYAML.ReplaceAllString(issue, "this value"))
	}
	return options, nil
}

func checkScriptPresence(ruleType string, script []byte) *scheduleError {
	if ruleType != "script" {
		if script != nil {
			return fieldError("invalid_schedule", "script", "next.js is only used by a JavaScript schedule.")
		}
		return nil
	}
	if err := checkText("invalid_schedule", "script", scheduleScriptFile, script); err != nil {
		return err
	}
	if len(bytes.TrimSpace(script)) == 0 {
		return fieldError("invalid_schedule", "script", "next.js is empty.")
	}
	return nil
}

func parseScheduleSettings(raw []byte) (scheduleSettings, *scheduleError) {
	if err := checkText("invalid_schedule", "", scheduleSettingsFile, raw); err != nil {
		return scheduleSettings{}, err
	}
	// A newer version may have fields this one does not know, so check it first.
	var header struct{ Version json.Number }
	if json.Unmarshal(raw, &header) == nil && header.Version != "" && header.Version != "1" {
		err := fieldError("unsupported_version", "version", "This NightAgent supports version 1 schedules.")
		err.Status = http.StatusConflict
		return scheduleSettings{}, err
	}
	var input struct {
		scheduleSettings
		Enabled *bool `json:"enabled"`
	}
	if err := strictJSON(raw, &input); err != nil {
		return scheduleSettings{}, fieldError("invalid_schedule", "", "settings.json: "+err.Error())
	}
	settings := input.scheduleSettings
	settings.Name = strings.TrimSpace(settings.Name)
	settings.Enabled = input.Enabled != nil && *input.Enabled
	switch {
	case settings.Version != scheduleVersion:
		return settings, fieldError("invalid_schedule", "version", "version must be 1.")
	case settings.Name == "" || utf8.RuneCountInString(settings.Name) > maxScheduleNameRunes || strings.ContainsFunc(settings.Name, unicode.IsControl):
		return settings, fieldError("invalid_schedule", "name", "Enter a name of 1 to 120 characters.")
	case input.Enabled == nil:
		return settings, fieldError("invalid_schedule", "enabled", "enabled must be true or false.")
	}
	if _, err := newTimeRule(settings.Schedule, settings.Timezone); err != nil {
		return settings, err
	}
	if settings.Schedule.Type == "weekly" {
		settings.Schedule.Days = sortedDays(settings.Schedule.Days)
	}
	return settings, nil
}

// strictJSON decodes one JSON object and rejects what encoding/json tolerates:
// duplicate keys, keys that differ only by case, null values and trailing input.
func strictJSON(raw []byte, value any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(value); err != nil {
		return describeJSONError(raw, err)
	}
	// Decode has checked the syntax and nesting depth, so this walk is safe.
	keys := json.NewDecoder(bytes.NewReader(raw))
	if token, err := keys.Token(); err != nil || token != json.Delim('{') {
		return errors.New("expected a JSON object")
	}
	if err := checkJSONObject(keys, ""); err != nil {
		return err
	}
	if _, err := keys.Token(); err != io.EOF {
		return errors.New("expected a single JSON object")
	}
	return nil
}

func describeJSONError(raw []byte, err error) error {
	var syntax *json.SyntaxError
	if errors.As(err, &syntax) {
		return fmt.Errorf("line %d: %w", 1+bytes.Count(raw[:syntax.Offset], []byte("\n")), err)
	}
	if errors.Is(err, io.EOF) {
		return io.ErrUnexpectedEOF
	}
	return errors.New(strings.TrimPrefix(err.Error(), "json: "))
}

func checkJSONObject(dec *json.Decoder, path string) error {
	seen := map[string]bool{}
	for dec.More() {
		token, err := dec.Token()
		if err != nil {
			return err
		}
		key := token.(string)
		if seen[key] {
			return fmt.Errorf("duplicate field %q", path+key)
		}
		if key != strings.ToLower(key) {
			return fmt.Errorf("unknown field %q", path+key)
		}
		seen[key] = true
		if path+key == "fields.extra_headers" { // Names of HTTP headers, which headersFromJSON checks.
			if err = dec.Decode(new(json.RawMessage)); err != nil {
				return err
			}
			continue
		}
		if err = checkJSONValue(dec, path+key); err != nil {
			return err
		}
	}
	_, err := dec.Token()
	return err
}

func checkJSONValue(dec *json.Decoder, path string) error {
	token, err := dec.Token()
	if err != nil {
		return err
	}
	switch token {
	case nil:
		return fmt.Errorf("%s must not be null", path)
	case json.Delim('{'):
		return checkJSONObject(dec, path+".")
	case json.Delim('['):
		for dec.More() {
			if err = checkJSONValue(dec, path); err != nil {
				return err
			}
		}
		_, err = dec.Token()
	}
	return err
}

// parseInstant accepts RFC 3339 with an explicit offset and at most
// millisecond precision.
func parseInstant(value string) (time.Time, error) {
	if !instantPattern.MatchString(value) {
		return time.Time{}, errors.New("use a date and time with an offset, such as 2026-12-18T08:00:00Z")
	}
	t, err := time.Parse(time.RFC3339, value)
	t = t.UTC()
	if err == nil && (t.Year() < minInstantYear || t.Year() > maxInstantYear) {
		err = fmt.Errorf("use a year from %d to %d", minInstantYear, maxInstantYear)
	}
	return t, err
}

func sortedDays(days []string) []string {
	sorted := slices.Clone(days)
	slices.SortFunc(sorted, func(a, b string) int { return slices.Index(weekdays, a) - slices.Index(weekdays, b) })
	return sorted
}

// summary describes the rule in a few words for lists and run history.
func (r scheduleRule) summary() string {
	switch r.Type {
	case "daily":
		return "Every day at " + r.At
	case "weekly":
		return strings.Join(sortedDays(r.Days), ", ") + " at " + r.At
	case "cron":
		return "Cron " + r.Expression
	case "interval":
		return "Every " + r.Every
	case "script":
		return "JavaScript"
	}
	return ""
}

// origin links a run to the occurrence that started it. Inbox runs have none.
type origin struct {
	Kind           string    `json:"kind"`
	ScheduleID     string    `json:"schedule_id"`
	Name           string    `json:"name"`
	Revision       string    `json:"revision"`
	ScheduledFor   time.Time `json:"scheduled_for"`
	AdmittedAt     time.Time `json:"admitted_at"`
	Timezone       string    `json:"timezone"`
	ScheduledLocal string    `json:"scheduled_local"`
	Summary        string    `json:"summary"`
	OccurrenceID   string    `json:"occurrence_id"`
}

// newOrigin keeps the precision of scheduleRecord, so that a restart can compare
// the two.
func newOrigin(d definition, due, now time.Time) *origin {
	due = due.UTC()
	return &origin{
		Kind: "recurring", ScheduleID: d.ID, Name: d.Settings.Name, Revision: d.Revision,
		ScheduledFor: due, AdmittedAt: now.UTC().Truncate(time.Millisecond), Timezone: d.Settings.Timezone,
		ScheduledLocal: localInstant(due, d.Settings.Timezone), Summary: d.Settings.Schedule.summary(),
		OccurrenceID: d.ID + "@" + due.Format(time.RFC3339Nano),
	}
}

func localInstant(t time.Time, zone string) string {
	return inZone(t, zone).Format(time.RFC3339Nano)
}

// inZone moves t to the named zone. Zones are validated beforehand.
func inZone(t time.Time, zone string) time.Time {
	location, err := time.LoadLocation(zone)
	if err != nil {
		location = time.UTC
	}
	return t.In(location)
}
