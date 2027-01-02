package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unicode"
	"unicode/utf8"

	"go.yaml.in/yaml/v4"
)

// outputNoteBytes is the most that the file of the output note may hold.
const outputNoteBytes = 4 << 10

// builtinOutputNote is the note for a prompt without a folder of its own, from
// the shipped file templates/output.txt. The second line keeps a test for code
// in harness.workdir out of the output folder.
func builtinOutputNote() string {
	text, err := shippedTemplates.ReadFile("templates/output.txt")
	if err != nil {
		panic("the shipped output note is missing: " + err.Error())
	}
	return strings.TrimSpace(string(text))
}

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

// outputDirInside says that harness.output_dir is a relative path, which has to
// stay inside the folder of the configuration file.
func outputDirInside(s *settings) bool {
	value, _ := s.values["harness"]["output_dir"].(string)
	return value != "" && !filepath.IsAbs(value)
}

// outputFolder is where a prompt puts new files.
type outputFolder struct {
	// dir is the folder, or "" for none.
	dir string
	// inside says that dir has to stay inside the folder of the configuration file.
	inside bool
	// own says that the front matter of the prompt decides, also for none.
	own bool
}

// named says that the prompt names the folder itself.
func (f outputFolder) named() bool { return f.own && f.dir != "" }

// promptFolder is the one place that decides where new files of a prompt go:
// none beside a project, else the output_dir of its front matter, else none for
// a prompt with a workdir, else harness.output_dir. An empty output_dir means none.
func promptFolder(s *settings, p prompt) outputFolder {
	if p.Options.hasProject() {
		return outputFolder{own: true}
	}
	dir, set, err := p.Options.ownOutputDir()
	switch {
	case err != nil || set && dir == "":
		return outputFolder{own: true}
	case set:
		return outputFolder{dir: filepath.Clean(dir), own: true}
	case p.Options.Workdir != "":
		return outputFolder{}
	}
	return outputFolder{dir: outputDir(s), inside: outputDirInside(s)}
}

// ownOutputDir is output_dir of the front matter: set is false when the key is
// missing, and dir is "" when it is set and empty (nothing, null, ~ or "").
func (o overrides) ownOutputDir() (dir string, set bool, err error) {
	node := o.OutputDir
	if node.Kind == yaml.AliasNode { // a yaml.Node field gets the alias, not what it stands for
		node = *node.Alias
	}
	switch {
	case node.Kind == 0:
		return "", false, nil
	case node.Kind != yaml.ScalarNode:
		return "", true, errors.New("output_dir must be one path, or empty")
	}
	switch node.ShortTag() {
	case "!!null":
		return "", true, nil
	case "!!str":
		return node.Value, true, nil
	}
	return "", true, errors.New("output_dir must be one path, or empty")
}

// outputDirIssue is what is wrong with output_dir of a prompt, or "".
func outputDirIssue(o overrides) string {
	dir, _, err := o.ownOutputDir()
	if err != nil {
		return err.Error()
	}
	if dir == "" {
		return ""
	}
	if err := outputDirValue("output_dir", dir); err != nil {
		return err.Error()
	}
	if !filepath.IsAbs(dir) {
		return "output_dir must be an absolute path"
	}
	return ""
}

// checkOutputNote has the rules for the text of an output note: not longer than
// outputNoteBytes, valid UTF-8 without a NUL byte, which no argument of a command
// can hold, and the place for the folder.
func checkOutputNote(text string) error {
	switch {
	case len(text) > outputNoteBytes:
		return fmt.Errorf("it is longer than %d KiB", outputNoteBytes>>10)
	case !utf8.ValidString(text):
		return errors.New("it is not valid UTF-8")
	case strings.ContainsRune(text, 0):
		return errors.New("it contains a NUL byte")
	case !strings.Contains(text, "{output_dir}"):
		return errors.New("it does not contain {output_dir}, the place for the folder")
	}
	return nil
}

// outputNoteText is the text of the output note, and the path of its file. The
// built-in text stands in when the setting is empty or nothing is at the path.
// A file that cannot be used gives the built-in text and the reason.
func outputNoteText(s *settings) (text, file string, problem error) {
	setting := s.str("harness", "output_note")
	if setting == "" {
		return builtinOutputNote(), "", nil
	}
	file = s.path(setting)
	raw, err := readOutputNote(file)
	if err == nil {
		err = checkOutputNote(raw)
	}
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return builtinOutputNote(), file, nil
	case err != nil:
		return builtinOutputNote(), file, templateProblem(err)
	}
	return strings.TrimSpace(raw), file, nil
}

// readOutputNote reads a regular file of at most outputNoteBytes, and one byte
// more to tell that it is longer. A pipe does not block it.
func readOutputNote(path string) (string, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("it is not a regular file")
	}
	b, err := io.ReadAll(io.LimitReader(f, outputNoteBytes+1))
	return string(b), err
}

// outputNote puts the output note before after. A prompt that names
// {output_dir} itself gets no note: withOutputDir fills the placeholder.
func outputNote(s *settings, at where, p prompt, after string) string {
	dir := promptFolder(s, p).dir
	if dir == "" || strings.Contains(p.Body, "{output_dir}") {
		return after
	}
	text, file, problem := outputNoteText(s)
	if problem != nil {
		events.emit(promptOutputNoteFailed, at, "The output note file cannot be used, so the built-in text is used", fields{"file": file, "err": problem.Error()})
	}
	note := strings.ReplaceAll(text, "{output_dir}", dir)
	if after != "" {
		note += "\n\n" + after
	}
	return note
}

// withOutputDir fills {output_dir} in the body of a prompt. Without a folder for
// it the body keeps its words.
func withOutputDir(s *settings, p prompt) prompt {
	if dir := placeholderFolder(s, p); dir != "" {
		p.Body = strings.ReplaceAll(p.Body, "{output_dir}", dir)
	}
	return p
}

// placeholderFolder is what {output_dir} in the text of a prompt becomes, or "":
// the output_dir of the prompt, else the folder it works in when it chose that
// by a project or a workdir, else harness.output_dir. Behind nightagent-ssh the
// agent does not work in that folder. A name that could be read as another
// placeholder is left out too, because commandArgs fills those after this one.
func placeholderFolder(s *settings, p prompt) string {
	folder := promptFolder(s, p)
	chosen := p.Options.hasProject() || p.Options.Workdir != ""
	switch {
	case folder.named() || !chosen:
		return folder.dir
	case p.WorkFolder == "" || throughSSH(s):
		return ""
	}
	dir := absolutePath(p.WorkFolder)
	if strings.ContainsFunc(dir, unsafeOutputRune) {
		return ""
	}
	return dir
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
	return filesPreamble(s, input, outputNote(s, where{Run: j.run, Step: j.step}, input, preamble))
}

// validateOutputDir refuses a harness.output_dir that could change where files
// go or put new files where NightAgent reads prompts and keeps its own files.
// It reads the disk and can block there; output_check.go has the bounded looks.
func validateOutputDir(s *settings) error {
	value, _ := s.values["harness"]["output_dir"].(string)
	if value == "" {
		return nil
	}
	if err := outputDirValue(outputDirKey, value); err != nil {
		return err
	}
	return outputFolderRules(s, outputDirKey, outputDir(s), outputDirInside(s))
}

// outputDirKey is the name of the setting, in its messages.
const outputDirKey = "harness.output_dir"

// outputDirValue has the rules for the text of a value, which need no disk. key
// names where it is from.
func outputDirValue(key, value string) error {
	if len(value) > outputDirBytes {
		return fmt.Errorf("%s is longer than %d bytes", key, outputDirBytes)
	}
	if strings.ContainsFunc(value, unsafeOutputRune) {
		return errors.New(key + " must not contain control characters, line separators, invisible format characters, { or }")
	}
	for _, element := range strings.FieldsFunc(value, func(r rune) bool { return r == '/' || r == '\\' }) {
		if element == ".." {
			return errors.New(key + " must not contain \"..\"")
		}
	}
	return nil
}

// outputFolderRules has the rules for a folder that new files go to, which need
// not be the one of the setting. subject names it in the messages. inside asks
// for a place in the folder of the configuration file. A link that cannot be
// followed is returned, as an outputUnchecked, only when no rule refuses the
// folder by what is known.
func outputFolderRules(s *settings, subject, folder string, inside bool) error {
	var unchecked error
	note := func(problem error) {
		if unchecked == nil {
			unchecked = problem
		}
	}
	if link := danglingLink(folder); link != "" {
		note(&outputUnchecked{fmt.Sprintf("%s must not be or pass through a symbolic link whose target does not exist (%s): it could later point into a folder of NightAgent", subject, link)})
	}
	dir := resolvedPath(folder)
	home := resolvedPath(filepath.Dir(s.file))
	if inside && !containsFold(home, dir) {
		return errors.New(subject + " must stay inside the folder of the configuration file, or be an absolute path")
	}
	if strings.EqualFold(home, dir) {
		return errors.New(subject + " must not be the folder of the configuration file: name a folder inside it")
	}
	for _, key := range usedFolders(s) {
		folder := folderPath(s, key)
		if folder == "" {
			continue
		}
		if containsFold(resolvedPath(folder), dir) {
			return fmt.Errorf("%s must not be folders.%s or a folder inside it: NightAgent reads and writes there itself", subject, key)
		}
		if link := danglingLink(folder); link != "" {
			note(unfollowedFolder(subject, "folders."+key, link))
		}
	}
	for _, name := range templateSettings {
		section, key, _ := strings.Cut(name, ".")
		file, _ := s.values[section][key].(string)
		if file == "" {
			continue
		}
		// A template beside the configuration file does not close the whole folder.
		if folder := resolvedPath(filepath.Dir(s.path(file))); !strings.EqualFold(folder, home) && containsFold(folder, dir) {
			return fmt.Errorf("%s must not be the folder of %s or a folder inside it: NightAgent keeps its templates there", subject, name)
		}
		if link := danglingLink(filepath.Dir(s.path(file))); link != "" {
			note(unfollowedFolder(subject, name, link))
		}
	}
	return unchecked
}

// unfollowedFolder is the problem of an output folder while a folder it must
// stay out of is behind a link that cannot be followed: nothing says where that
// folder will be once the target is made, so it could become the output folder.
func unfollowedFolder(subject, setting, link string) error {
	return &outputUnchecked{fmt.Sprintf("%s cannot be checked against %s, which is or passes through a symbolic link whose target does not exist (%s): repair the link or change %s first", subject, setting, link, setting)}
}

// templateSettings are the settings that name a template file.
var templateSettings = []string{
	"harness.night_note", "harness.continue_prompt", "harness.join_note", "harness.files_note", "harness.output_note",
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

// toldOutput is the output folder that a session was told, by the note or in
// place of {output_dir}. Dir is "" when a prompt with {output_dir} had none.
type toldOutput struct {
	Dir string `json:"dir"`
	// Inside says that the setting was a relative path, so that the folder has
	// to stay inside the folder of the configuration file.
	Inside bool `json:"inside,omitempty"`
}

// newToldOutput is what a new session of a prompt is told, or nil for nothing.
func newToldOutput(s *settings, p prompt) *toldOutput {
	folder := promptFolder(s, p)
	if folder.dir == "" && (p.Options.hasProject() || p.Options.Workdir != "" || !strings.Contains(p.Body, "{output_dir}")) {
		return nil
	}
	return &toldOutput{Dir: folder.dir, Inside: folder.inside}
}

// toldOutputDir is what the saved session of the step was told. A step of an
// earlier release has only the folder of the note: when that is the folder of
// the setting, the setting says whether it has to stay inside.
func (p *step) toldOutputDir(s *settings) *toldOutput {
	if p.Told == nil && p.OutputDir != "" {
		return &toldOutput{Dir: p.OutputDir, Inside: p.OutputDir == outputDir(s) && outputDirInside(s)}
	}
	return p.Told
}

// recordOutputDir keeps on the step the folder its new session was told, for
// the check of a session that goes on, and for the report when the note named
// it. A state that cannot be saved is an error: the harness is not started.
func (e *engine) recordOutputDir(s *settings, j job, input prompt, in attemptInput) error {
	dir := promptFolder(s, input).dir
	if strings.Contains(input.Body, "{output_dir}") {
		dir = ""
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	r := e.getRun(j.run)
	if r == nil || r.getStep(j.step) == nil {
		return nil
	}
	p, told := r.getStep(j.step), newToldOutput(s, input)
	beforeDir, beforeTold := p.OutputDir, p.Told
	if beforeDir == dir && (beforeTold == told || beforeTold != nil && told != nil && *beforeTold == *told) {
		return nil
	}
	p.OutputDir, p.Told = dir, told
	if err := e.persist(r); err != nil {
		p.OutputDir, p.Told = beforeDir, beforeTold
		in.cancel(errStateNotSaved)
		return fmt.Errorf("save the output folder of the step: %w", err)
	}
	return nil
}
