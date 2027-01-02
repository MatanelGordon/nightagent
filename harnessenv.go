package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// optionalVariables are left out of the environment of the harness when they
// have no value for its step, also when NightAgent itself has them.
var optionalVariables = []string{"NIGHTAGENT_FILES_DIR", "NIGHTAGENT_CONTEXT_DIR", "NIGHTAGENT_PROJECT", "NIGHTAGENT_PROJECT_CONTEXT_DIR", "NIGHTAGENT_OUTPUT_DIR"}

// harnessEnv is the whole environment of the harness for a prompt.
func harnessEnv(s *settings, j job, p prompt) []string {
	env := slices.DeleteFunc(os.Environ(), func(v string) bool {
		name, _, _ := strings.Cut(v, "=")
		return slices.Contains(optionalVariables, name)
	})
	env = append(env, stepEnv(s, j, p.FilesPath, p.ContextPath)...)
	env = append(env, projectEnv(p.Project)...)
	if p.Output.dir != "" {
		env = append(env, "NIGHTAGENT_OUTPUT_DIR="+p.Output.dir)
	}
	return env
}

// projectEnv tells the harness which project its prompt works in.
func projectEnv(p promptProject) []string {
	var env []string
	if p.ID != "" {
		env = append(env, "NIGHTAGENT_PROJECT="+p.ID)
	}
	if p.Context != "" {
		env = append(env, "NIGHTAGENT_PROJECT_CONTEXT_DIR="+p.Context)
	}
	return env
}

// stepEnv tells the harness which run and step it serves, and the folder where
// files of that step belong, beside its answer and report. NightAgent does not
// create that folder. A wrapper such as remote/nightagent-ssh uses it to keep
// each step apart on another machine and to bring its files back.
//
// The harness starts in its own working directory, so the folder is absolute.
func stepEnv(s *settings, j job, files, context string) []string {
	results := filepath.Join(s.folder("results"), j.run, outputName(j.step, ""))
	if absolute, err := filepath.Abs(results); err == nil {
		results = absolute
	}
	env := []string{
		"NIGHTAGENT_RUN_ID=" + j.run,
		"NIGHTAGENT_STEP=" + j.step,
		"NIGHTAGENT_RESULTS_DIR=" + results,
	}
	if files != "" {
		env = append(env, "NIGHTAGENT_FILES_DIR="+files)
	}
	if context != "" {
		env = append(env, "NIGHTAGENT_CONTEXT_DIR="+context)
	}
	return env
}
