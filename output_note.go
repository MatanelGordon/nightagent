package main

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"unicode"
)

// outputNoteText is the note for a prompt without a folder of its own. The
// second line keeps a test for code in harness.workdir out of the output folder.
const outputNoteText = "This prompt has no project. Put new files in {output_dir}, and make that folder if it is missing.\n" +
	"This is not for files that this prompt gives another place, or that belong to the code or documents you are changing.\n" +
	"Name the full path of each new file in your summary."

const outputDirBytes = 1024

// outputDir is harness.output_dir as a full path, or "" when it is not set. A
// relative path starts at the folder of the configuration file.
func outputDir(s *settings) string {
	value, _ := s.values["harness"]["output_dir"].(string)
	if value == "" {
		return ""
	}
	return filepath.Clean(s.path(value))
}

// promptOutputDir is the folder a prompt is told to put new files in: none
// when the setting is empty or the prompt has a workdir of its own.
func promptOutputDir(s *settings, p prompt) string {
	if p.Options.Workdir != "" {
		return ""
	}
	return outputDir(s)
}

// outputNote puts the output note before after. A prompt that names
// {output_dir} itself gets no note: withOutputDir fills the placeholder.
func outputNote(s *settings, p prompt, after string) string {
	dir := promptOutputDir(s, p)
	if dir == "" || strings.Contains(p.Body, "{output_dir}") {
		return after
	}
	note := strings.ReplaceAll(outputNoteText, "{output_dir}", dir)
	if after != "" {
		note += "\n\n" + after
	}
	return note
}

// withOutputDir fills {output_dir} in the body of a prompt that has an output
// folder. Without one the body keeps its words.
func withOutputDir(s *settings, p prompt) prompt {
	if dir := promptOutputDir(s, p); dir != "" {
		p.Body = strings.ReplaceAll(p.Body, "{output_dir}", dir)
	}
	return p
}

// newSessionPreamble is what stands before the prompt of a new session: the
// files note, the output note and the join note, in that order.
func newSessionPreamble(s *settings, j job, input prompt, in attemptInput) (string, error) {
	preamble, err := joinPreamble(s, j, in)
	if err != nil {
		return "", err
	}
	return filesPreamble(s, input, outputNote(s, input, preamble))
}

// validateOutputDir refuses a harness.output_dir that could change where files
// go or put new files where NightAgent reads prompts and keeps its own files.
func validateOutputDir(s *settings) error {
	value, _ := s.values["harness"]["output_dir"].(string)
	if value == "" {
		return nil
	}
	if len(value) > outputDirBytes {
		return fmt.Errorf("harness.output_dir is longer than %d bytes", outputDirBytes)
	}
	if strings.ContainsFunc(value, unicode.IsControl) {
		return errors.New("harness.output_dir must not contain control characters")
	}
	for _, element := range strings.FieldsFunc(value, func(r rune) bool { return r == '/' || r == '\\' }) {
		if element == ".." {
			return errors.New("harness.output_dir must not contain \"..\"")
		}
	}
	dir := absolutePath(outputDir(s))
	if !filepath.IsAbs(value) && !contains(absolutePath(filepath.Dir(s.file)), dir) {
		return errors.New("harness.output_dir must stay inside the folder of the configuration file, or be an absolute path")
	}
	for _, key := range checkedFolders {
		if folder := folderPath(s, key); folder != "" && contains(folder, dir) {
			return fmt.Errorf("harness.output_dir must not be folders.%s or a folder inside it: NightAgent reads and writes there itself", key)
		}
	}
	return nil
}

// recordOutputDir keeps on the step the folder its new session was told to put
// new files in, for the report, and nothing when no note was added.
func (e *engine) recordOutputDir(s *settings, j job, input prompt, in attemptInput) {
	dir := promptOutputDir(s, input)
	if strings.Contains(input.Body, "{output_dir}") {
		dir = ""
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	r := e.getRun(j.run)
	if r == nil || r.getStep(j.step) == nil || r.getStep(j.step).OutputDir == dir {
		return
	}
	r.getStep(j.step).OutputDir = dir
	if e.persist(r) != nil {
		in.cancel(errStateNotSaved)
	}
}
