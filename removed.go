package main

import (
	"fmt"
	"slices"
	"strings"
)

// NightAgent works for a whole machine, not for one Git repository. These
// settings and the per-prompt option repo belonged to the Git support of earlier
// releases. A configuration, an environment variable or a prompt that still
// sets one loads, and a warning names it. Nothing else reads it.

// removedSettings are the settings that this release ignores, by section.
var removedSettings = map[string][]string{
	"chains":  {"repo", "base_branch", "git_command", "never_push", "cleanup_days"},
	"folders": {"worktrees"},
}

// removedPromptOptions are the front matter keys that this release ignores.
var removedPromptOptions = []string{"repo"}

// Where a removed key was found.
const (
	removedInFileSource        = "file"
	removedInEnvironmentSource = "environment"
	removedInPromptSource      = "prompt"
)

// removedKey is one use of a removed key.
type removedKey struct {
	Key    string // chains.repo, or repo for a prompt
	Source string // file, environment or prompt
	Name   string // the environment variable or the prompt, empty for the file
}

func isRemovedSetting(section, key string) bool {
	return slices.Contains(removedSettings[section], key)
}

// removedSettingNames lists the removed settings as section.key, in a fixed order.
func removedSettingNames() []string {
	var names []string
	for _, section := range []string{"chains", "folders"} {
		for _, key := range removedSettings[section] {
			names = append(names, section+"."+key)
		}
	}
	return names
}

// removedInFile finds the removed settings of a configuration file.
func removedInFile(input config) []removedKey {
	var found []removedKey
	for _, name := range removedSettingNames() {
		section, key, _ := strings.Cut(name, ".")
		if _, ok := input[section][key]; ok {
			found = append(found, removedKey{Key: name, Source: removedInFileSource})
		}
	}
	return found
}

// removedInEnvironment finds the removed settings that an environment variable sets.
func removedInEnvironment(lookup func(string) (string, bool)) []removedKey {
	var found []removedKey
	for _, name := range removedSettingNames() {
		section, key, _ := strings.Cut(name, ".")
		for _, variable := range envNames(section, key) {
			if _, ok := lookup(variable); ok {
				found = append(found, removedKey{Key: name, Source: removedInEnvironmentSource, Name: variable})
				break
			}
		}
	}
	return found
}

// removedInPrompt finds the removed options that a prompt's front matter sets.
func removedInPrompt(p prompt) []removedKey {
	var found []removedKey
	if p.Options.Repo.Kind != 0 {
		found = append(found, removedKey{Key: "repo", Source: removedInPromptSource, Name: p.Name})
	}
	return found
}

// noteRemoved writes one settings.key_removed for each use of a removed key.
func noteRemoved(at where, found []removedKey) {
	for _, k := range found {
		f := fields{"key": k.Key, "source": k.Source, "err": k.Key + " was removed and is ignored"}
		if k.Name != "" {
			f["name"] = k.Name
		}
		events.emit(settingsKeyRemoved, at, fmt.Sprintf("%s is not used any more: %s", k.Key, removedAdvice(k)), f)
	}
}

// removedAdvice says what to do about a removed key.
func removedAdvice(k removedKey) string {
	switch k.Source {
	case removedInEnvironmentSource:
		return "remove the environment variable " + k.Name
	case removedInPromptSource:
		return "remove it from the front matter of " + k.Name + ", and use project to choose a folder"
	}
	return "the next save from Settings drops it from the configuration file"
}
