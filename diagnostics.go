package main

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
	"time"
)

func diagnostics(s *settings) error {
	folders := map[string]any{}
	for _, name := range append([]string{"scheduled", "logs"}, shareFolders...) {
		path := s.folder(name)
		readable := false
		if f, err := os.Open(path); err == nil {
			readable = true
			f.Close()
		}
		folders[name] = map[string]any{"path": path, "readable": readable}
	}
	executables := map[string]string{}
	path, err := exec.LookPath(s.list("harness", "command")[0])
	if err != nil {
		path = "unavailable on service PATH"
	}
	executables["harness"] = path
	result := map[string]any{
		"version": version, "platform": runtime.GOOS + "/" + runtime.GOARCH, "go": runtime.Version(),
		"config_file": s.file, "env_overrides": s.env, "executables": executables, "folders": folders,
		"timezone": s.zone.String(), "next_run": s.next(time.Now()), "recurring": recurringDiagnostics(s, time.Now()),
		"listener": map[string]any{"bind": s.str("server", "bind"), "port": s.integer("server", "port"), "base_path": s.str("server", "base_path"), "basic_auth": s.str("server", "username") != ""},
		"sources":  diagnosticSources(s),
	}
	if parsed, err := url.Parse(s.str("report", "url")); err == nil && parsed.Host != "" {
		result["report_model"] = map[string]string{"host": parsed.Host, "model": s.str("report", "model")}
	}
	var stat syscall.Statfs_t
	if syscall.Statfs(s.folder("results"), &stat) == nil {
		result["results_available_bytes"] = uint64(stat.Bsize) * uint64(stat.Bavail)
	}
	entries, _ := os.ReadDir(s.folder("results"))
	recent := []map[string]any{}
	for i := len(entries) - 1; i >= 0 && len(recent) < 10; i-- {
		dir := entries[i]
		if !dir.IsDir() || !safeName(dir.Name()) {
			continue
		}
		statePath := filepath.Join(s.folder("results"), dir.Name(), ".state", "run.json")
		b, err := os.ReadFile(statePath)
		if err != nil {
			continue
		}
		var run run
		if err = json.Unmarshal(b, &run); err != nil {
			recent = append(recent, map[string]any{"id": dir.Name(), "state": "invalid JSON", "state_file": statePath})
			continue
		}
		counts := map[string]int{}
		reports := map[string]int{}
		for _, s := range run.Steps {
			counts[s.Status]++
			if s.Report != "" {
				reports[s.Report]++
			}
		}
		recent = append(recent, map[string]any{"id": run.ID, "state_file": statePath, "started": run.Started, "finished": run.Finished, "paused": run.Paused, "steps": counts, "reports": reports})
	}
	result["recent_runs"] = recent
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(result); err != nil {
		return fmt.Errorf("write diagnostics: %w", err)
	}
	return nil
}

func diagnosticSources(s *settings) []map[string]any {
	result := make([]map[string]any, 0, len(s.sources))
	for _, config := range s.sourceList() {
		item := map[string]any{
			"id": config.ID, "kind": config.Kind, "name": config.Name, "enabled": config.Enabled,
			"priority": config.Priority, "schedule_by_name": config.ScheduleByName, "snapshot": config.Snapshot,
			"read_only": config.ReadOnly, "timeout": config.Timeout.String(),
		}
		fields := cloneSourceMap(config.Fields)
		if kind, ok := sourceKindNamed(config.Kind); ok {
			for _, field := range kind.Fields {
				if field.Secret {
					delete(fields, field.Key)
				}
			}
		}
		if len(fields) > 0 {
			item["fields"] = fields
		}
		result = append(result, item)
	}
	return result
}
