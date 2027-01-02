package main

import (
	"fmt"
	"os"
	"strings"
)

// The line that says where the new files of a step are. NightAgent writes it,
// not the model, and the step page and the report show the same words.

// outputLine is the line of a step that ended, or "" when there is nothing to
// say: it did not run, it had no folder, or its own folder is empty.
func (p *step) outputLine() string {
	if !terminal(p.Status) || p.Attempts == 0 || p.OutputDir == "" {
		return ""
	}
	dir, machine, files := p.OutputDir, "", p.OutputFiles
	if p.Told != nil {
		machine = p.Told.Machine
	}
	if p.OutputID == "" || machine != "" { // nobody can tell whose files they are, or count them
		files = nil
	}
	if p.OutputID != "" {
		if (stepFolder{id: p.OutputID, told: p.Told}).check() != nil {
			return ""
		}
		dir = p.Told.Dir
	}
	if files != nil && *files == (outputFiles{}) {
		return ""
	}
	line := "New files, if any, are in " + dir
	if files != nil && files.Count > 0 {
		line = "New files: " + files.words() + " in " + dir
	}
	if machine != "" {
		line += " on " + machine
	}
	if cleanedFolder(dir) {
		line += ". The system may clean this folder."
	}
	return line
}

// words is the number of files in a sentence, such as "1,000 or more".
func (f outputFiles) words() string {
	words := fmt.Sprint(f.Count)
	if f.Count >= 1000 {
		words = fmt.Sprintf("%d,%03d", f.Count/1000, f.Count%1000)
	}
	if f.More {
		words += " or more"
	}
	return words
}

// cleanedFolder says that dir is in the folder for temporary files, which many
// systems empty at a restart or after some days.
func cleanedFolder(dir string) bool { return contains("/tmp", dir) || contains("/private/tmp", dir) }

// outputMachine names the machine that the harness works on, or is "" for this
// one. nightagent-ssh reads the same variable.
func outputMachine(s *settings) string {
	if !throughSSH(s) {
		return ""
	}
	target := os.Getenv("NIGHTAGENT_SSH_TARGET")
	if target == "" || strings.ContainsFunc(target, unsafeOutputRune) {
		return "the other machine"
	}
	return target
}
