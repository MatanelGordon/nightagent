package main

import (
	"bytes"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"
	_ "time/tzdata"
	"unicode/utf8"

	"go.yaml.in/yaml/v4"
)

const version = "0.2.0"

type config map[string]map[string]any

func defaults() config {
	claude := harnessPresets()[0]
	return config{
		"schedule": {"timezone": "Asia/Jerusalem", "days": []string{"Sunday", "Monday", "Tuesday", "Wednesday", "Thursday"}, "start": "17:00", "stop_after": "07:30", "windows": []string{}},
		"budget":   {"patterns": []string{`(?i)usage limit|hit your .*limit|rate.?limit|quota|budget|overloaded|\b429\b`}, "exit_codes": []int{}, "retry_minutes": 5.0, "cutoff": "", "max_retries": 3, "backoff": "15s", "lost_session_pattern": `(?i)(session.*(not found|does not exist)|no (conversation|rollout|session)\b.*\b(found|matched))`},
		"chains":   {"max_parallel_chains": 2, "pattern": `^(\d+)([a-z]?)(?:[-_ ](.+))?\.md$`, "branch_pattern": "night/{date}/chain-{chain}"},
		"harness":  {"command": claude.Command, "resume_command": claude.ResumeCommand, "resume_args": claude.ResumeArgs, "extra_args": []string{}, "dir_args": []string{}, "workdir": ".", "output_dir": "", "output_per_step": true, "model": "", "timeout": "2h", "night_note": "templates/night-note.txt", "continue_prompt": "templates/continue.txt", "join_note": "templates/join.txt", "files_note": "templates/files.txt", "output_note": "templates/output.txt"},
		"claude":   {"settings_wanted": "templates/claude-settings.json", "settings_prompt": "templates/claude-settings-merge.txt"},
		"report":   {"url": "", "token": "", "model": "", "context_window": 64000, "reserved_output": 4096, "reasoning_effort": "", "temperature": 0.2, "request_timeout": "2m", "parallel": 1, "chars_per_token": 3.0, "retry_interval": "5m", "map_template": "templates/map.txt", "reduce_template": "templates/reduce.txt", "final_template": "templates/final.txt", "html_template": "templates/report.html"},
		"folders":  {"share": "share", "inbox": "inbox", "scheduled": "scheduled", "results": "results", "responses": "responses", "archive": "archive", "logs": "logs", "context": "context", "projects": "projects", "snapshot": "move", "run_id_format": "2006-01-02_1504", "schedule_by_name": true},
		"server":   {"bind": "0.0.0.0", "port": 8080, "base_path": "", "username": "", "password": ""},

		"recurring": {"enabled": false, "scripts_enabled": false, "scan_interval": "5s"},
		"logs":      {"level": "info", "file_mb": 10, "keep_days": 30, "total_mb": 200, "step_max_mb": 200, "step_keep_days": 7, "chat_context": 16000, "chat_rounds": 8, "chat_template": "templates/logs-chat.txt"},
		"history":   {"keep_days": 7},
		"assistant": {"template": "templates/settings_assistant.txt", "prompt": ""},
		"files":     {"max_mb": 64, "max_count": 1000},
		"projects":  {"temporary_days": 7, "warn_days": 2, "trash_days": 3, "min_free_gb": 5, "clone_timeout": "10m"},
		"ui":        {"theme": ""},
		"mcp":       {"enabled": false, "read_token_sha256": "", "write_token_sha256": "", "assistant": true, "hooks": []hookConfig{}, "hook_commands": false},
	}
}

// logLevels go from the most to the least important.
var logLevels = []string{"error", "warn", "info", "debug"}

var weekdays = []string{"Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"}

// shareFolders are the directories every run needs. The log folder is not one of
// them: the logger makes it, and its absence never stops the service.
var shareFolders = []string{"inbox", "archive", "results", "responses"}

type settings struct {
	file   string
	values config
	stored config
	env    map[string]string
	zone   *time.Location
	// windows are the rows of schedule.windows as readWindows read them. The
	// rows in force are rows(): these, or else the one row that Simple says.
	windows []window
	// An implicit context folder may overlap an upgraded layout.
	contextSet       bool
	sources          []sourceConfig
	storedSources    []map[string]any
	sourceEnv        map[string]string
	unknownSourceEnv []string
	models           []modelConfig
	storedModels     []map[string]any
	modelEnv         map[string]string
	unknownModelEnv  []string
	// removed are the settings of earlier releases that this one ignores.
	removed []removedKey
	// missing says why there was no settings file to read, or is nil.
	missing error
	// outputProblem says why harness.output_dir could not be checked when these
	// settings were loaded, or is nil (output_check.go).
	outputProblem error
}

func loadSettings(path string) (*settings, error) {
	values := defaults()
	var found []removedKey
	var storedSources []map[string]any
	var storedModels []map[string]any
	contextSet := false
	var missing error
	content, err := os.ReadFile(path)
	if err == nil {
		var input config
		if input, storedSources, storedModels, err = splitSettingsDocument(content); err != nil {
			return nil, err
		}
		if err = merge(values, input); err != nil {
			return nil, err
		}
		_, contextSet = input["folders"]["context"]
		found = removedInFile(input)
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	} else {
		missing = err
	}
	s, err := effectiveWith(path, values, contextSet, storedSources, storedModels)
	if err != nil {
		return nil, err
	}
	s.removed = append(found, removedInEnvironment(os.LookupEnv)...)
	s.missing = missing
	return s, nil
}

// currentNames moves settings that earlier releases kept under claude to the
// harness section. A value already under harness wins.
func currentNames(input config) config {
	result := cloneConfig(input)
	known := defaults()
	for key, value := range input["claude"] {
		_, stays := known["claude"][key]
		if _, moved := known["harness"][key]; stays || !moved {
			continue
		}
		delete(result["claude"], key)
		if result["harness"] == nil {
			result["harness"] = map[string]any{}
		}
		if _, exists := result["harness"][key]; !exists {
			result["harness"][key] = value
		}
	}
	return result
}

func merge(values, input config) error {
	for section, keys := range currentNames(input) {
		for key, v := range keys {
			old, ok := values[section][key]
			if !ok && isRemovedSetting(section, key) {
				continue
			}
			if !ok {
				return fmt.Errorf("unknown setting %s.%s", section, key)
			}
			b, err := yaml.Marshal(v)
			if err != nil {
				return err
			}
			converted, err := settingAs(section, key, old, b)
			if err != nil {
				return fmt.Errorf("%s.%s: %w", section, key, err)
			}
			values[section][key] = converted
		}
	}
	return nil
}

// settingAs reads the YAML of a setting as the type of old. A row of
// schedule.windows that is not text is refused first: valueAs would drop an
// empty one, and without rows Simple would count without a word.
func settingAs(section, key string, old any, b []byte) (any, error) {
	var rows []any
	if section == "schedule" && key == "windows" && yaml.Unmarshal(b, &rows) == nil {
		for i, row := range rows {
			if _, text := row.(string); !text {
				return nil, fmt.Errorf("row %d: %w", i+1, errWindowShape)
			}
		}
	}
	return valueAs(old, b)
}

func valueAs(old any, b []byte) (any, error) {
	switch old.(type) {
	case string:
		var x string
		err := yaml.Unmarshal(b, &x)
		return x, err
	case int:
		var x int
		err := yaml.Unmarshal(b, &x)
		return x, err
	case float64:
		var x float64
		err := yaml.Unmarshal(b, &x)
		return x, err
	case bool:
		var x bool
		err := yaml.Unmarshal(b, &x)
		return x, err
	case []string:
		var x []string
		err := yaml.Unmarshal(b, &x)
		return x, err
	case []int:
		var x []int
		err := yaml.Unmarshal(b, &x)
		return x, err
	case []hookConfig:
		return hookList(b)
	}
	return nil, fmt.Errorf("unsupported type")
}

// envNames are the variables that set a setting; the first one wins.
func envNames(section, key string) []string {
	names := []string{"NIGHTAGENT_" + strings.ToUpper(section+"_"+key)}
	if section == "report" && slices.Contains([]string{"url", "token", "model"}, key) {
		names = append([]string{"VLLM_" + strings.ToUpper(key)}, names...)
	}
	if section == "harness" {
		names = append(names, "NIGHTAGENT_CLAUDE_"+strings.ToUpper(key))
	}
	return names
}

func effective(path string, stored config) (*settings, error) {
	return effectiveWith(path, stored, stored["folders"]["context"] != "context", nil)
}

func effectiveWith(path string, stored config, contextSet bool, lists ...[]map[string]any) (*settings, error) {
	var sources, models []map[string]any
	if len(lists) > 0 {
		sources = lists[0]
	}
	if len(lists) > 1 {
		models = lists[1]
	} else if content, err := os.ReadFile(path); err == nil {
		_, _, models, err = splitSettingsDocument(content)
		if err != nil {
			return nil, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	s := &settings{file: path, stored: stored, values: defaults(), env: map[string]string{}, contextSet: contextSet, storedSources: cloneSourceMaps(sources), storedModels: cloneSourceMaps(models)}
	for section, keys := range stored {
		for key, value := range keys {
			for _, name := range envNames(section, key) {
				raw, ok := os.LookupEnv(name)
				if !ok {
					continue
				}
				if _, ok := value.(string); ok {
					value = raw
				} else {
					var err error
					value, err = settingAs(section, key, value, []byte(raw))
					if err != nil {
						return nil, fmt.Errorf("%s: %w", name, err)
					}
				}
				s.env[section+"."+key] = name
				break
			}
			s.values[section][key] = value
		}
	}
	s.simpleByEnvironment()
	if err := s.prepareModels(); err != nil {
		return nil, err
	}
	return s, s.validate()
}
func (s *settings) str(section, key string) string      { return s.values[section][key].(string) }
func (s *settings) integer(section, key string) int     { return s.values[section][key].(int) }
func (s *settings) decimal(section, key string) float64 { return s.values[section][key].(float64) }
func (s *settings) flag(section, key string) bool       { return s.values[section][key].(bool) }
func (s *settings) list(section, key string) []string   { return s.values[section][key].([]string) }
func (s *settings) duration(section, key string) time.Duration {
	d, _ := time.ParseDuration(s.str(section, key))
	return d
}
func (s *settings) path(p string) string {
	if filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(filepath.Dir(s.file), p)
}
func (s *settings) folder(key string) string {
	p := s.str("folders", key)
	if filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(s.path(s.str("folders", "share")), p)
}
func (s *settings) dirs() error {
	for _, k := range shareFolders {
		if err := os.MkdirAll(s.folder(k), 0750); err != nil {
			return err
		}
	}
	return nil
}

// prepareScheduled creates the scheduled folder. Only recurring prompts need it,
// so a problem here must not stop the inbox.
func (s *settings) prepareScheduled() error {
	if err := os.MkdirAll(s.folder("scheduled"), 0750); err != nil {
		return err
	}
	return s.checkScheduledFolder(filepath.EvalSymlinks)
}

// checkScheduledFolder keeps scheduled definitions apart from the folders that
// runs write to.
func (s *settings) checkScheduledFolder(resolve func(string) (string, error)) error {
	scheduled, err := resolve(s.folder("scheduled"))
	if err != nil {
		return err
	}
	for _, key := range shareFolders {
		other, err := resolve(s.folder(key))
		if err != nil {
			return err
		}
		if contains(scheduled, other) || contains(other, scheduled) {
			return fmt.Errorf("folders.scheduled must be separate from folders.%s", key)
		}
	}
	return nil
}

// contains reports whether path is parent itself or something below it.
func contains(parent, path string) bool {
	rel, err := filepath.Rel(parent, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, "../")
}

// validate checks the values. Every error starts with the setting it is about,
// because the Settings page opens the tab of the setting that an error names.
func (s *settings) validate() error {
	var err error
	s.zone, err = time.LoadLocation(s.str("schedule", "timezone"))
	if err != nil {
		return fmt.Errorf("schedule.timezone: %w", err)
	}
	for _, d := range s.list("schedule", "days") {
		if !slices.Contains(weekdays, d) {
			return fmt.Errorf("schedule.days: %q is not a weekday such as Sunday", d)
		}
	}
	for _, key := range [][2]string{{"schedule", "start"}, {"schedule", "stop_after"}, {"budget", "cutoff"}} {
		if v := s.str(key[0], key[1]); v != "" {
			if _, err = time.Parse("15:04", v); err != nil {
				return fmt.Errorf("%s.%s must be a time such as 17:00, not %q", key[0], key[1], v)
			}
		}
	}
	if s.str("schedule", "start") == "" {
		return errors.New("schedule.start is required")
	}
	if err = s.readWindows(); err != nil {
		return err
	}
	for _, key := range [][2]string{{"harness", "timeout"}, {"budget", "backoff"}, {"report", "request_timeout"}, {"report", "retry_interval"}} {
		if s.duration(key[0], key[1]) <= 0 {
			return fmt.Errorf("%s.%s must be a positive duration", key[0], key[1])
		}
	}
	if d := s.duration("recurring", "scan_interval"); d < time.Second || d > 5*time.Minute {
		return errors.New("recurring.scan_interval must be between 1s and 5m")
	}
	if s.flag("recurring", "enabled") {
		if err = s.checkScheduledFolder(filepath.Abs); err != nil {
			return err
		}
	}
	if s.contextSet || s.env["folders.context"] != "" {
		if _, err := checkedContextFolder(s); err != nil {
			return err
		}
	}
	if projectsFolderChosen(s) {
		if _, err := checkedProjectsFolder(s); err != nil {
			return err
		}
	}
	if d := s.duration("projects", "clone_timeout"); d < time.Minute || d > 2*time.Hour {
		return errors.New("projects.clone_timeout must be between 1m and 2h")
	}
	pattern, err := regexp.Compile(s.str("chains", "pattern"))
	if err != nil {
		return fmt.Errorf("chains.pattern: %w", err)
	}
	if pattern.NumSubexp() != 3 {
		return errors.New("chains.pattern needs three capture groups")
	}
	for _, p := range s.list("budget", "patterns") {
		if _, err = regexp.Compile(p); err != nil {
			return fmt.Errorf("budget.patterns: %w", err)
		}
	}
	if _, err = regexp.Compile(s.str("budget", "lost_session_pattern")); err != nil {
		return fmt.Errorf("budget.lost_session_pattern: %w", err)
	}
	if !slices.Contains([]string{"keep", "move", "copy"}, s.str("folders", "snapshot")) {
		return errors.New("folders.snapshot must be keep, move or copy")
	}
	if err = validateHarness(s); err != nil {
		return err
	}
	if s.outputProblem, err = loadedOutputDir(s); err != nil {
		return err
	}
	for _, limit := range []struct {
		wrong bool
		text  string
	}{
		{s.integer("chains", "max_parallel_chains") < 1, "chains.max_parallel_chains must be at least 1"},
		{s.integer("budget", "max_retries") < 0, "budget.max_retries must be 0 or more"},
		{s.decimal("budget", "retry_minutes") <= 0, "budget.retry_minutes must be more than 0"},
		{s.integer("report", "parallel") < 1, "report.parallel must be at least 1"},
		{s.decimal("report", "chars_per_token") <= 0, "report.chars_per_token must be more than 0"},
		{s.integer("report", "reserved_output") < 1, "report.reserved_output must be at least 1"},
		{s.integer("report", "context_window") <= s.integer("report", "reserved_output"), "report.context_window must be larger than report.reserved_output"},
		{s.decimal("report", "temperature") < 0 || s.decimal("report", "temperature") > 2, "report.temperature must be from 0 to 2"},
		{!slices.Contains(logLevels, s.str("logs", "level")), "logs.level must be error, warn, info or debug"},
		{outside(s.integer("logs", "file_mb"), 1, 100), "logs.file_mb must be from 1 to 100"},
		{outside(s.integer("logs", "keep_days"), 0, 3650), "logs.keep_days must be from 0 to 3650"},
		{outside(s.integer("logs", "total_mb"), 2*s.integer("logs", "file_mb"), maxTotalMB), fmt.Sprintf("logs.total_mb must be at least twice logs.file_mb, so at least %d, and at most %d", 2*s.integer("logs", "file_mb"), maxTotalMB)},
		{outside(s.integer("logs", "step_max_mb"), 0, 10000), "logs.step_max_mb must be from 0 to 10000"},
		{outside(s.integer("logs", "step_keep_days"), 0, 3650), "logs.step_keep_days must be from 0 to 3650"},
		{outside(s.integer("history", "keep_days"), 0, 3650), "history.keep_days must be from 0 to 3650"},
		{outside(s.integer("files", "max_mb"), 1, 1024), "files.max_mb must be from 1 to 1024"},
		{outside(s.integer("files", "max_count"), 1, 10000), "files.max_count must be from 1 to 10000"},
		{outside(s.integer("projects", "temporary_days"), 1, 365), "projects.temporary_days must be from 1 to 365"},
		{outside(s.integer("projects", "warn_days"), 1, 30), "projects.warn_days must be from 1 to 30"},
		{outside(s.integer("projects", "trash_days"), 1, 90), "projects.trash_days must be from 1 to 90"},
		{outside(s.integer("projects", "min_free_gb"), 0, 10000), "projects.min_free_gb must be from 0 to 10000"},
		// The context window is compared when the chat is used, so that no window that was valid before becomes invalid.
		{outside(s.integer("logs", "chat_context"), 8000, 32000), "logs.chat_context must be from 8000 to 32000"},
		{outside(s.integer("logs", "chat_rounds"), 1, 12), "logs.chat_rounds must be from 1 to 12"},
		{s.str("logs", "chat_template") == "", "logs.chat_template must name a file"},
		{s.str("assistant", "template") == "", "assistant.template must name a file"},
		{s.str("ui", "theme") != "" && !themeName.MatchString(s.str("ui", "theme")), "ui.theme must be the name of a file in the themes folder without .css: small letters, digits and hyphens, at most 40"},
		{utf8.RuneCountInString(s.str("assistant", "prompt")) > assistPromptChars, fmt.Sprintf("assistant.prompt must have at most %d characters", assistPromptChars)},
	} {
		if limit.wrong {
			return errors.New(limit.text)
		}
	}
	if err = validateMCP(s); err != nil {
		return err
	}
	if effort := s.str("report", "reasoning_effort"); !slices.Contains([]string{"", "none", "minimal", "low", "medium", "high", "xhigh"}, effort) {
		return errors.New("report.reasoning_effort must be empty, none, minimal, low, medium, high or xhigh")
	}

	if p := s.str("server", "base_path"); p != "" && (!regexp.MustCompile(`^(/[A-Za-z0-9_-]+)+$`).MatchString(p)) {
		return errors.New("server.base_path must be a path such as /nightagent")
	}
	if s.integer("server", "port") < 1 || s.integer("server", "port") > 65535 {
		return errors.New("server.port must be from 1 to 65535")
	}
	for _, key := range [][2]string{{"username", "password"}, {"password", "username"}} {
		if s.str("server", key[0]) == "" && s.str("server", key[1]) != "" {
			return fmt.Errorf("server.%s is required together with server.%s", key[0], key[1])
		}
	}
	if p := s.str("report", "url"); p != "" {
		u, err := url.Parse(p)
		if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.RawQuery != "" || u.Fragment != "" {
			return errors.New("report.url must be an HTTP(S) URL without query or fragment")
		}
	}
	if !safeName(time.Now().Format(s.str("folders", "run_id_format"))) {
		return errors.New("folders.run_id_format must produce a single filename")
	}
	if err = s.validateModels(); err != nil {
		return err
	}
	return s.validateSources()
}

func outside(n, low, high int) bool { return n < low || n > high }

// maxTotalMB is the most logs.total_mb may be, 1 TB, far from where its bytes
// would overflow.
const maxTotalMB = 1 << 20

func atomic(path string, b []byte, mode os.FileMode) error { return atomicAs(path, b, mode, nil) }

// atomicAs is atomic for a file that must belong to owner, also when root writes it.
func atomicAs(path string, b []byte, mode os.FileMode, owner *syscall.Stat_t) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".nightagent-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	// Only root can give a file away. Anyone else keeps the new file, which is their own settings back.
	if owner != nil && os.Geteuid() == 0 {
		err = f.Chown(int(owner.Uid), int(owner.Gid))
	}
	if err == nil {
		err = f.Chmod(mode)
	}
	if err == nil {
		_, err = f.Write(b)
	}
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err = os.Rename(f.Name(), path); err != nil {
		return err
	}
	dir, err := os.Open(filepath.Dir(path))
	if err == nil {
		defer dir.Close()
		err = dir.Sync()
	}
	if err != nil {
		return fmt.Errorf("%w: %w", errUnsynced, err)
	}
	return nil
}

// errUnsynced is in an error of atomic that came after the rename: readers see
// the new file, but a power loss may still bring back the old one.
var errUnsynced = errors.New("the file was replaced, but its folder could not be synced")

func safeName(name string) bool {
	return name != "" && !strings.HasPrefix(name, ".") && filepath.Base(name) == name && !strings.ContainsAny(name, "/\\\x00")
}
func decodeYAML(b []byte, value any) error {
	d := yaml.NewDecoder(bytes.NewReader(b))
	d.KnownFields(true)
	return d.Decode(value)
}

// clockMinutes is a time of day such as "07:30" in minutes.
func clockMinutes(clock string) int {
	t, _ := time.Parse("15:04", clock)
	return t.Hour()*60 + t.Minute()
}

// noon is the middle of the date of t. Days are counted from it, because a
// clock change can skip midnight, and a day added to a skipped time is not
// the next date.
func noon(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 12, 0, 0, 0, t.Location())
}

// wall is a time of day on the date of day: the first one when the clock
// repeats it, and the first valid minute after it when the clock skips it,
// also at midnight (firstOnDate).
func wall(day time.Time, clock string) time.Time {
	y, m, d := day.Date()
	minute := clockMinutes(clock)
	rule := calendarRule{minutes: 1 << (minute % 60), hours: 1 << (minute / 60), zone: day.Location()}
	if at, ok := rule.firstOnDate(time.Date(y, m, d, 0, 0, 0, 0, time.UTC), time.Time{}); ok {
		return at
	}
	return time.Date(y, m, d, 0, minute, 0, 0, day.Location()) // The zone has no such date.
}

// next is when a row of working hours opens next, or zero when there are none.
func (s *settings) next(now time.Time) time.Time { return s.hoursAfter(now).open }
func (s *settings) deadline(start time.Time, clock string) time.Time {
	if clock == "" {
		return time.Time{}
	}
	local := start.In(s.zone)
	candidate := wall(local, clock)
	if candidate.Before(local.Truncate(time.Minute)) {
		return wall(noon(local).AddDate(0, 0, 1), clock)
	}
	return candidate
}
