package main

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"go.yaml.in/yaml/v4"
)

const maskedSecret = "••••••••"

var sourceIDPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)

var sourceCommonKeys = []string{"name", "enabled", "priority", "schedule_by_name", "snapshot", "read_only", "timeout"}

func splitSettingsDocument(content []byte) (config, []map[string]any, []map[string]any, error) {
	document, err := decodeSettings(content)
	if err != nil {
		return nil, nil, nil, err
	}
	rawSources, hasSources := document["sources"]
	rawModels, hasModels := document["models"]
	delete(document, "sources")
	delete(document, "models")
	b, err := yaml.Marshal(document)
	if err != nil {
		return nil, nil, nil, err
	}
	var input config
	if err = yaml.Unmarshal(b, &input); err != nil {
		return nil, nil, nil, err
	}
	sources, err := settingsList("sources", rawSources, hasSources)
	if err != nil {
		return nil, nil, nil, err
	}
	models, err := settingsList("models", rawModels, hasModels)
	if err != nil {
		return nil, nil, nil, err
	}
	return input, sources, models, nil
}

func settingsList(name string, raw any, exists bool) ([]map[string]any, error) {
	if !exists {
		return nil, nil
	}
	list, ok := raw.([]any)
	if !ok {
		return nil, fmt.Errorf("%s must be a list of mappings", name)
	}
	items := make([]map[string]any, len(list))
	for i, value := range list {
		item, ok := value.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("%s[%d] must be a mapping", name, i)
		}
		items[i] = cloneSourceMap(item)
	}
	return items, nil
}

func cloneSourceMap(item map[string]any) map[string]any {
	copy := make(map[string]any, len(item))
	for key, value := range item {
		copy[key] = value
	}
	return copy
}

func cloneSourceMaps(items []map[string]any) []map[string]any {
	result := make([]map[string]any, len(items))
	for i, item := range items {
		result[i] = cloneSourceMap(item)
	}
	return result
}

func (s *settings) sourceList() []sourceConfig {
	result := make([]sourceConfig, len(s.sources))
	for i, item := range s.sources {
		result[i] = item
		result[i].Fields = cloneSourceMap(item.Fields)
	}
	return result
}

func (s *settings) sourceNamed(id string) (sourceConfig, bool) {
	if id == "" {
		id = defaultSourceID
	}
	for _, item := range s.sources {
		if item.ID == id {
			item.Fields = cloneSourceMap(item.Fields)
			return item, true
		}
	}
	return sourceConfig{}, false
}

func (s *settings) validateSources() error {
	parsed := make([]sourceConfig, 0, len(s.storedSources)+1)
	seen := map[string]bool{}
	defaultSeen := false
	for i, raw := range s.storedSources {
		item, err := s.parseSource(i, raw)
		if err != nil {
			return err
		}
		if seen[item.ID] {
			return fmt.Errorf("sources.%s.id is duplicated", item.ID)
		}
		seen[item.ID] = true
		if item.ID == defaultSourceID {
			defaultSeen = true
			parsed = append([]sourceConfig{item}, parsed...)
		} else {
			parsed = append(parsed, item)
		}
	}
	if !defaultSeen {
		parsed = append([]sourceConfig{s.defaultSource()}, parsed...)
	}
	if err := s.applySourceEnvironment(parsed); err != nil {
		return err
	}
	for i := range parsed {
		item := &parsed[i]
		if item.ID == defaultSourceID {
			continue
		}
		kind, _ := sourceKindNamed(item.Kind)
		for _, field := range kind.Fields {
			if field.Required && fieldText(item.Fields[field.Key]) == "" {
				return fmt.Errorf("sources.%s.%s is required", item.ID, field.Key)
			}
		}
		if item.ReadOnly {
			item.Snapshot = "keep"
		}
		if kind.Check != nil {
			if err := kind.Check(*item, s); err != nil {
				return err
			}
		}
	}
	s.sources = parsed
	return s.validateFolderSources()
}

func (s *settings) defaultSource() sourceConfig {
	return sourceConfig{
		ID: defaultSourceID, Kind: "folder", Name: "Inbox", Enabled: true, Priority: 50,
		ScheduleByName: s.flag("folders", "schedule_by_name"), Snapshot: s.str("folders", "snapshot"),
		Timeout: 30 * time.Second, Fields: map[string]any{},
	}
}

func sourceSettingName(index int, raw map[string]any, key string) string {
	if id, ok := raw["id"].(string); ok && id != "" {
		return "sources." + id + "." + key
	}
	return fmt.Sprintf("sources[%d].%s", index, key)
}

func (s *settings) parseSource(index int, raw map[string]any) (sourceConfig, error) {
	id, ok := raw["id"].(string)
	if !ok || !sourceIDPattern.MatchString(id) {
		return sourceConfig{}, fmt.Errorf("%s must match %s", sourceSettingName(index, raw, "id"), sourceIDPattern)
	}
	item := sourceConfig{ID: id, Name: id, Enabled: true, Priority: 50, Timeout: 30 * time.Second, Fields: map[string]any{}}
	if id == defaultSourceID {
		item = s.defaultSource()
	}
	allowed := map[string]bool{"id": true}
	for _, key := range sourceCommonKeys {
		allowed[key] = true
	}
	if id == defaultSourceID {
		for _, key := range []string{"kind", "schedule_by_name", "snapshot", "read_only"} {
			if _, exists := raw[key]; exists {
				return sourceConfig{}, fmt.Errorf("sources.%s.%s does not apply to the default source", id, key)
			}
		}
		allowed["kind"] = false
	} else {
		kindName, ok := raw["kind"].(string)
		if !ok || kindName == "" {
			return sourceConfig{}, fmt.Errorf("sources.%s.kind is required", id)
		}
		kind, found := sourceKindNamed(kindName)
		if !found {
			return sourceConfig{}, fmt.Errorf("sources.%s.kind is unknown: %s", id, kindName)
		}
		item.Kind = kindName
		allowed["kind"] = true
		for _, field := range kind.Fields {
			allowed[field.Key] = true
			value, exists := raw[field.Key]
			if !exists {
				value = field.Default
			}
			converted, err := sourceFieldValue(field, value)
			if err != nil {
				return sourceConfig{}, fmt.Errorf("sources.%s.%s: %w", id, field.Key, err)
			}
			if field.Required && fieldText(converted) == "" {
				return sourceConfig{}, fmt.Errorf("sources.%s.%s is required", id, field.Key)
			}
			item.Fields[field.Key] = converted
		}
	}
	for key := range raw {
		if !allowed[key] {
			return sourceConfig{}, fmt.Errorf("sources.%s.%s is unknown", id, key)
		}
	}
	var err error
	if item.Name, err = sourceString(raw, "name", item.Name); err != nil {
		return sourceConfig{}, fmt.Errorf("sources.%s.name: %w", id, err)
	}
	if item.Enabled, err = sourceBool(raw, "enabled", item.Enabled); err != nil {
		return sourceConfig{}, fmt.Errorf("sources.%s.enabled: %w", id, err)
	}
	if item.Priority, err = sourceInt(raw, "priority", item.Priority); err != nil {
		return sourceConfig{}, fmt.Errorf("sources.%s.priority: %w", id, err)
	}
	if item.Priority < 0 || item.Priority > 100 {
		return sourceConfig{}, fmt.Errorf("sources.%s.priority must be from 0 to 100", id)
	}
	if id != defaultSourceID {
		if item.ScheduleByName, err = sourceBool(raw, "schedule_by_name", false); err != nil {
			return sourceConfig{}, fmt.Errorf("sources.%s.schedule_by_name: %w", id, err)
		}
		if item.Snapshot, err = sourceString(raw, "snapshot", ""); err != nil {
			return sourceConfig{}, fmt.Errorf("sources.%s.snapshot: %w", id, err)
		}
		if !slices.Contains([]string{"", "move", "keep", "copy"}, item.Snapshot) {
			return sourceConfig{}, fmt.Errorf("sources.%s.snapshot must be empty, move, keep or copy", id)
		}
		if item.ReadOnly, err = sourceBool(raw, "read_only", false); err != nil {
			return sourceConfig{}, fmt.Errorf("sources.%s.read_only: %w", id, err)
		}
		if item.ReadOnly {
			item.Snapshot = "keep"
		}
	}
	if rawTimeout, exists := raw["timeout"]; exists {
		text, ok := rawTimeout.(string)
		if !ok {
			return sourceConfig{}, fmt.Errorf("sources.%s.timeout must be a duration", id)
		}
		item.Timeout, err = time.ParseDuration(text)
		if err != nil {
			return sourceConfig{}, fmt.Errorf("sources.%s.timeout: %w", id, err)
		}
	}
	if item.Timeout < 5*time.Second || item.Timeout > 5*time.Minute {
		return sourceConfig{}, fmt.Errorf("sources.%s.timeout must be from 5s to 5m", id)
	}
	if item.Name == "" {
		item.Name = item.ID
	}
	return item, nil
}

func sourceString(raw map[string]any, key, fallback string) (string, error) {
	value, exists := raw[key]
	if !exists {
		return fallback, nil
	}
	text, ok := value.(string)
	if !ok {
		return "", errors.New("must be text")
	}
	return text, nil
}

func sourceBool(raw map[string]any, key string, fallback bool) (bool, error) {
	value, exists := raw[key]
	if !exists {
		return fallback, nil
	}
	flag, ok := value.(bool)
	if !ok {
		return false, errors.New("must be true or false")
	}
	return flag, nil
}

func sourceInt(raw map[string]any, key string, fallback int) (int, error) {
	value, exists := raw[key]
	if !exists {
		return fallback, nil
	}
	number, ok := value.(int)
	if !ok {
		return 0, errors.New("must be a whole number")
	}
	return number, nil
}

func sourceFieldValue(field sourceField, value any) (any, error) {
	switch field.Type {
	case "text", "path", "url", "choice":
		text, ok := value.(string)
		if !ok {
			return nil, errors.New("must be text")
		}
		if field.Type == "choice" && !slices.Contains(field.Choices, text) {
			return nil, fmt.Errorf("must be one of %s", strings.Join(field.Choices, ", "))
		}
		return text, nil
	case "number":
		number, ok := value.(int)
		if !ok {
			return nil, errors.New("must be a whole number")
		}
		return number, nil
	case "bool":
		flag, ok := value.(bool)
		if !ok {
			return nil, errors.New("must be true or false")
		}
		return flag, nil
	case "duration":
		text, ok := value.(string)
		if !ok {
			return nil, errors.New("must be a duration")
		}
		return time.ParseDuration(text)
	default:
		return nil, fmt.Errorf("has unsupported field type %q", field.Type)
	}
}

func sourceEnvironmentName(id, key string) string {
	return "NIGHTAGENT_SOURCE_" + strings.ToUpper(strings.ReplaceAll(id, "-", "_")) + "_" + strings.ToUpper(key)
}

func (s *settings) applySourceEnvironment(items []sourceConfig) error {
	type target struct {
		index int
		key   string
		field *sourceField
	}
	targets := map[string]target{}
	for i := range items {
		item := &items[i]
		keys := sourceCommonKeys
		if item.ID == defaultSourceID {
			keys = []string{"name", "enabled", "priority", "timeout"}
		}
		for _, key := range keys {
			name := sourceEnvironmentName(item.ID, key)
			if earlier, exists := targets[name]; exists {
				return fmt.Errorf("sources.%s.%s has ambiguous environment name %s with sources.%s.%s", item.ID, key, name, items[earlier.index].ID, earlier.key)
			}
			targets[name] = target{i, key, nil}
		}
		if item.ID == defaultSourceID {
			continue
		}
		kind, _ := sourceKindNamed(item.Kind)
		for j := range kind.Fields {
			field := &kind.Fields[j]
			name := sourceEnvironmentName(item.ID, field.Key)
			if earlier, exists := targets[name]; exists {
				return fmt.Errorf("sources.%s.%s has ambiguous environment name %s with sources.%s.%s", item.ID, field.Key, name, items[earlier.index].ID, earlier.key)
			}
			targets[name] = target{i, field.Key, field}
		}
	}
	s.sourceEnv = map[string]string{}
	for name, target := range targets {
		raw, exists := os.LookupEnv(name)
		if !exists {
			continue
		}
		item := &items[target.index]
		var err error
		switch target.key {
		case "name":
			item.Name = raw
		case "snapshot":
			if slices.Contains([]string{"", "move", "keep", "copy"}, raw) {
				item.Snapshot = raw
			} else {
				err = errors.New("must be empty, move, keep or copy")
			}
		case "enabled", "schedule_by_name", "read_only":
			var value any
			value, err = valueAs(false, []byte(raw))
			if err == nil {
				switch target.key {
				case "enabled":
					item.Enabled = value.(bool)
				case "schedule_by_name":
					item.ScheduleByName = value.(bool)
				case "read_only":
					item.ReadOnly = value.(bool)
				}
			}
		case "priority":
			var value any
			value, err = valueAs(0, []byte(raw))
			if err == nil {
				item.Priority = value.(int)
				if item.Priority < 0 || item.Priority > 100 {
					err = errors.New("must be from 0 to 100")
				}
			}
		case "timeout":
			item.Timeout, err = time.ParseDuration(raw)
			if err == nil && (item.Timeout < 5*time.Second || item.Timeout > 5*time.Minute) {
				err = errors.New("must be from 5s to 5m")
			}
		default:
			value := any(raw)
			if target.field.Type != "text" && target.field.Type != "path" && target.field.Type != "url" && target.field.Type != "choice" && target.field.Type != "duration" {
				value, err = valueAs(target.field.Default, []byte(raw))
			}
			if err == nil {
				value, err = sourceFieldValue(*target.field, value)
			}
			if err == nil {
				item.Fields[target.key] = value
			}
		}
		if err != nil {
			return fmt.Errorf("sources.%s.%s (%s): %w", item.ID, target.key, name, err)
		}
		s.sourceEnv[item.ID+"."+target.key] = name
	}
	var unknown []string
	for _, pair := range os.Environ() {
		name, _, _ := strings.Cut(pair, "=")
		if strings.HasPrefix(name, "NIGHTAGENT_SOURCE_") {
			if _, known := targets[name]; !known {
				unknown = append(unknown, name)
			}
		}
	}
	sort.Strings(unknown)
	s.unknownSourceEnv = unknown
	return nil
}

func writeSettingsFile(path string, stored config, sources []map[string]any) error {
	return writeSettingsDocument(path, stored, sources, nil, false)
}

func writeSettingsFileWithModels(path string, stored config, sources, models []map[string]any) error {
	return writeSettingsDocument(path, stored, sources, models, true)
}

func writeSettingsDocument(path string, stored config, sources, models []map[string]any, modelsSupplied bool) error {
	document := map[string]any{}
	for section, values := range stored {
		document[section] = values
	}
	if schedule, has := stored["schedule"]; has {
		document["schedule"] = scheduleForFile(schedule)
	}
	// As schedule.windows: the release before refuses a file with ui.theme, so only a chosen theme is written.
	if stored["ui"]["theme"] == "" {
		delete(document, "ui")
	}
	if report, has := stored["report"]; has {
		document["report"] = modelExtrasForFile(report)
	}
	if len(sources) > 0 {
		document["sources"] = cloneSourceMaps(sources)
	}
	if !modelsSupplied {
		content, readErr := os.ReadFile(path)
		if readErr == nil {
			var err error
			_, _, models, err = splitSettingsDocument(content)
			if err != nil {
				return err
			}
		} else if !errors.Is(readErr, os.ErrNotExist) {
			return readErr
		}
	}
	if len(models) > 0 {
		items := make([]map[string]any, len(models))
		for i, model := range models {
			items[i] = modelExtrasForFile(model)
		}
		document["models"] = items
	}
	b, err := yaml.Marshal(document)
	if err == nil {
		err = atomic(path, b, 0600)
	}
	return err
}
