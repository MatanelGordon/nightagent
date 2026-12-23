package main

import "path/filepath"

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
