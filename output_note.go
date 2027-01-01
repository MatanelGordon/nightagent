package main

import (
	"context"
	"errors"
	"fmt"
	"os"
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
// files note, the output note, the note about failed steps before it and the
// join note, in that order.
func newSessionPreamble(s *settings, j job, input prompt, in attemptInput) (string, error) {
	preamble, err := joinPreamble(s, j, in)
	if err == nil {
		preamble, err = withParentNote(s, in.failed, preamble)
	}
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
	if strings.ContainsFunc(value, unsafeOutputRune) {
		return errors.New("harness.output_dir must not contain control characters, line separators, invisible format characters, { or }")
	}
	for _, element := range strings.FieldsFunc(value, func(r rune) bool { return r == '/' || r == '\\' }) {
		if element == ".." {
			return errors.New("harness.output_dir must not contain \"..\"")
		}
	}
	if link := danglingLink(outputDir(s)); link != "" {
		return fmt.Errorf("harness.output_dir must not be or pass through a symbolic link whose target does not exist (%s): it could later point into a folder of NightAgent", link)
	}
	dir := resolvedPath(outputDir(s))
	home := resolvedPath(filepath.Dir(s.file))
	if !filepath.IsAbs(value) && !containsFold(home, dir) {
		return errors.New("harness.output_dir must stay inside the folder of the configuration file, or be an absolute path")
	}
	if strings.EqualFold(home, dir) {
		return errors.New("harness.output_dir must not be the folder of the configuration file: name a folder inside it")
	}
	for _, key := range checkedFolders {
		folder := folderPath(s, key)
		if folder == "" {
			continue
		}
		if link := danglingLink(folder); link != "" {
			return unfollowedFolder("folders."+key, link)
		}
		if containsFold(resolvedPath(folder), dir) {
			return fmt.Errorf("harness.output_dir must not be folders.%s or a folder inside it: NightAgent reads and writes there itself", key)
		}
	}
	for _, name := range templateSettings {
		section, key, _ := strings.Cut(name, ".")
		file, _ := s.values[section][key].(string)
		if file == "" {
			continue
		}
		if link := danglingLink(filepath.Dir(s.path(file))); link != "" {
			return unfollowedFolder(name, link)
		}
		// A template beside the configuration file does not close the whole folder.
		if folder := resolvedPath(filepath.Dir(s.path(file))); !strings.EqualFold(folder, home) && containsFold(folder, dir) {
			return fmt.Errorf("harness.output_dir must not be the folder of %s or a folder inside it: NightAgent keeps its templates there", name)
		}
	}
	return nil
}

// checkedOutputDir repeats validateOutputDir for a prompt that is about to be
// told its output folder, against the file system as it is now: a link made or
// pointed elsewhere after the settings were loaded is seen here. A prompt
// without an output folder is not checked. It reads the disk, so it runs
// outside the lock of the engine, and waits no longer than folderCheckTime and
// ctx: a network share that died can block such a call for good. The look can
// go on after that, so it reads only s, which is not written once it is loaded.
func checkedOutputDir(ctx context.Context, s *settings, p prompt) error {
	if promptOutputDir(s, p) == "" {
		return nil
	}
	limited, cancel := context.WithTimeout(ctx, folderCheckTime)
	defer cancel()
	var refusal error
	err := folderChecks.answer(limited, outputCheckKey(s), func() error { refusal = outputDirRefusal(s); return nil })
	switch {
	case ctx.Err() != nil: // canceled, or NightAgent stops
		return ctx.Err()
	case err != nil: // also when too many looks at folders wait already
		return fmt.Errorf("the prompt was not started, because its output folder (harness.output_dir) did not answer within %s: check that the disk or the network share is there", folderCheckTime)
	case refusal != nil:
		return fmt.Errorf("the prompt was not started, because its output folder is no longer allowed: %w", refusal)
	}
	return nil
}

// outputDirRefusal is validateOutputDir, and says where the folder leads now
// when that is not the path of the setting: the owner sees that it is a link.
func outputDirRefusal(s *settings) error {
	err := validateOutputDir(s)
	if dir, real := outputDir(s), resolvedPath(outputDir(s)); err != nil && real != dir {
		return fmt.Errorf("%w (harness.output_dir is %s, which now leads to %s)", err, dir, real)
	}
	return err
}

// outputCheckKey names the look at the output folder of s in folderChecks.
func outputCheckKey(s *settings) string { return "output " + outputDir(s) }

// unfollowedFolder refuses the output folder while a folder it must stay out
// of is behind a link that cannot be followed: nothing says where that folder
// will be once the target is made, so it could become the output folder.
func unfollowedFolder(setting, link string) error {
	return fmt.Errorf("harness.output_dir cannot be checked against %s, which is or passes through a symbolic link whose target does not exist (%s): repair the link or change %s first", setting, link, setting)
}

// templateSettings are the settings that name a template file.
var templateSettings = []string{
	"harness.night_note", "harness.continue_prompt", "harness.join_note", "harness.files_note",
	"claude.settings_wanted", "claude.settings_prompt",
	"report.map_template", "report.reduce_template", "report.final_template", "report.html_template",
	"logs.chat_template", "assistant.template",
}

// unsafeOutputRune reports a character that could break the one-line note into
// several lines, hide text in it, or be read as a placeholder of a prompt.
func unsafeOutputRune(r rune) bool {
	return unicode.IsControl(r) || unicode.In(r, unicode.Zl, unicode.Zp, unicode.Cf) || r == '{' || r == '}'
}

// resolvedPath is a full path with the symbolic links of its existing part
// followed, so that a link into a folder is seen as that folder.
func resolvedPath(path string) string {
	path = absolutePath(path)
	rest := ""
	for existing := path; ; existing = filepath.Dir(existing) {
		if real, err := filepath.EvalSymlinks(existing); err == nil {
			return filepath.Join(real, rest)
		}
		if filepath.Dir(existing) == existing {
			return path
		}
		rest = filepath.Join(filepath.Base(existing), rest)
	}
}

// danglingLink is the first symbolic link on the path, from its end up, that
// cannot be followed: its target is missing or it goes in a circle. Such a
// link hides where the path will lead once the target is made, so
// resolvedPath cannot answer for it. "" means there is none; elements that
// simply do not exist yet are no link.
func danglingLink(path string) string {
	for at := absolutePath(path); ; at = filepath.Dir(at) {
		if info, err := os.Lstat(at); err == nil && info.Mode()&os.ModeSymlink != 0 {
			if _, err := filepath.EvalSymlinks(at); err != nil {
				return at
			}
		}
		if filepath.Dir(at) == at {
			return ""
		}
	}
}

// containsFold is contains without regard to letter case: on a disk that
// ignores case Share/Inbox is share/inbox.
func containsFold(parent, path string) bool {
	return contains(strings.ToLower(parent), strings.ToLower(path))
}

// recordOutputDir keeps on the step the folder its new session was told to put
// new files in, for the report, and nothing when no note was added. A state that cannot be
// saved is an error: the harness is not started.
func (e *engine) recordOutputDir(s *settings, j job, input prompt, in attemptInput) error {
	dir := promptOutputDir(s, input)
	if strings.Contains(input.Body, "{output_dir}") {
		dir = ""
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	r := e.getRun(j.run)
	if r == nil || r.getStep(j.step) == nil || r.getStep(j.step).OutputDir == dir {
		return nil
	}
	before := r.getStep(j.step).OutputDir
	r.getStep(j.step).OutputDir = dir
	if err := e.persist(r); err != nil {
		r.getStep(j.step).OutputDir = before
		in.cancel(errStateNotSaved)
		return fmt.Errorf("save the output folder of the step: %w", err)
	}
	return nil
}
