package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// A harness is the coding agent NightAgent launches, such as Claude Code or
// Codex. Nothing here is specific to one of them: the settings spell out the
// command, and harnessoutput.go recognises what it prints.

// extraArgsSlot marks where extra flags, and the resume arguments after them, go
// in a command. Without it they are added at the end. A command that ends with
// "--" and the prompt needs it, and so accepts a prompt that starts with a dash.
const extraArgsSlot = "{extra_args}"

// harnessPreset is a ready-made command that the Settings page can fill in.
// docs/CONFIG.md shows the same recipes, and a test keeps the two equal.
type harnessPreset struct {
	Name          string   `json:"name"`
	Command       []string `json:"command"`
	ResumeCommand []string `json:"resume_command"`
	ResumeArgs    []string `json:"resume_args"`
	DirArgs       []string `json:"dir_args"`
	// Unattended is the flag that lets the harness act without asking. It is
	// shown as a suggestion and never added on its own.
	Unattended string `json:"unattended"`
}

func harnessPresets() []harnessPreset {
	return []harnessPreset{
		{
			Name:          "Claude Code",
			Command:       []string{"claude", "-p", "--output-format", "stream-json", "--verbose", "--append-system-prompt", "{night_note}", extraArgsSlot, "--", "{prompt}"},
			ResumeCommand: []string{},
			ResumeArgs:    []string{"--resume", "{session_id}"},
			DirArgs:       []string{"--add-dir", "{dir}"},
			Unattended:    "--dangerously-skip-permissions",
		},
		{
			Name:          "Codex",
			Command:       []string{"codex", "exec", "--json", "--skip-git-repo-check", extraArgsSlot, "--", "{night_note}\n\n{prompt}"},
			ResumeCommand: []string{"codex", "exec", extraArgsSlot, "resume", "--json", "--skip-git-repo-check", "--", "{session_id}", "{prompt}"},
			ResumeArgs:    []string{},
			DirArgs:       []string{},
			Unattended:    "--dangerously-bypass-approvals-and-sandbox",
		},
		{
			Name:          "Copilot",
			Command:       []string{"copilot", "-p", "{night_note}\n\n{prompt}", "--output-format", "json", "--stream", "off", "--no-ask-user", "--no-auto-update"},
			ResumeCommand: []string{},
			ResumeArgs:    []string{"--resume={session_id}"},
			DirArgs:       []string{"--add-dir", "{dir}"},
			Unattended:    "--allow-all",
		},
		{
			Name:          "Pi",
			Command:       []string{"pi", "--print", "--mode", "json", "--append-system-prompt", "{night_note}", extraArgsSlot, "--", "{prompt}"},
			ResumeCommand: []string{},
			ResumeArgs:    []string{"--session", "{session_id}"},
			DirArgs:       []string{},
		},
	}
}

// harnessName identifies the configured harness by its executable.
func harnessName(s *settings) string {
	return filepath.Base(s.list("harness", "command")[0])
}

// harnessTemplate returns the arguments to run before placeholders are filled.
// A saved session uses harness.resume_command, or harness.command followed by
// harness.resume_args when there is none.
func harnessTemplate(s *settings, model string, extra []string, resuming bool) []string {
	command := s.list("harness", "command")
	flags := slices.Clone(s.list("harness", "extra_args"))
	if model != "" {
		flags = append(flags, "--model", model)
	}
	flags = append(flags, extra...)
	if resuming {
		if resume := s.list("harness", "resume_command"); len(resume) > 0 {
			command = resume
		} else {
			flags = append(flags, s.list("harness", "resume_args")...)
		}
	}
	slot := slices.Index(command, extraArgsSlot)
	if slot < 0 {
		return append(slices.Clone(command), flags...)
	}
	return slices.Replace(slices.Clone(command), slot, slot+1, flags...)
}

// harnessWarning points out flags that would land behind a closing "--". Most
// harnesses read them as text there. A wrapper script may want them, so it is
// not an error.
func harnessWarning(s *settings) string {
	for _, key := range []string{"command", "resume_command"} {
		args := s.list("harness", key)
		if slices.Contains(args, "--") && !slices.Contains(args, extraArgsSlot) {
			return fmt.Sprintf("harness.%s: flags follow the prompt after \"--\", where most harnesses ignore them; put %s before the \"--\"", key, extraArgsSlot)
		}
	}
	return ""
}

// canResume reports whether the settings say how to continue a session.
func canResume(s *settings) bool {
	return len(s.list("harness", "resume_command")) > 0 || len(s.list("harness", "resume_args")) > 0 ||
		strings.Contains(strings.Join(s.list("harness", "command"), " "), "{session_id}")
}

func harnessArgs(template []string, body, note, session string) []string {
	replace := strings.NewReplacer("{prompt}", body, "{night_note}", note, "{session_id}", session)
	args := make([]string, len(template))
	for i, arg := range template {
		args[i] = replace.Replace(arg)
	}
	return args
}

// commandArgs builds the command for a prompt. A saved session gets the
// continue prompt in place of the original one.
func commandArgs(s *settings, p prompt, session string) ([]string, error) {
	read := func(key string) (string, error) {
		_, b, err := s.readTemplate("harness", key)
		return strings.TrimSpace(string(b)), err
	}
	model := p.Options.Model
	if model == "" {
		model = s.str("harness", "model")
	}
	extra := slices.Clone(p.Options.ExtraArgs)
	extra = append(extra, harnessFolderArgs(s, p)...)
	template := harnessTemplate(s, model, extra, session != "")
	note, body := "", p.Body
	var err error
	if strings.Contains(strings.Join(template, " "), "{night_note}") {
		if note, err = read("night_note"); err != nil {
			return nil, err
		}
	}
	if session != "" {
		if body, err = read("continue_prompt"); err != nil {
			return nil, err
		}
	}
	body = withBranch(body, p.Branch, p.InRun)
	body = withPromptFolders(body, p)
	if session == "" && p.Preamble != "" {
		body = p.Preamble + "\n\n" + body
	}
	note = withPromptFolders(withBranch(note, p.Branch, p.InRun), p)
	return harnessArgs(template, body, note, session), nil
}

// promptPlaceholders are the placeholders of the folders and the project of a
// prompt, each with its value, or "" when it has none.
func promptPlaceholders(p prompt) [][2]string {
	return [][2]string{
		{"{files}", p.FilesPath},
		{"{context}", p.ContextPath},
		{"{project}", p.Project.Name},
		{"{project_context}", p.Project.Context},
	}
}

// withPromptFolders fills the placeholders that have a value, all in one pass,
// so that a name or a path with a placeholder in it is not filled again.
func withPromptFolders(text string, p prompt) string {
	var pairs []string
	for _, pair := range promptPlaceholders(p) {
		if pair[1] != "" {
			pairs = append(pairs, pair[0], pair[1])
		}
	}
	return strings.NewReplacer(pairs...).Replace(text)
}

func harnessFolderArgs(s *settings, p prompt) []string {
	var result []string
	add := func(path string) {
		for _, arg := range s.list("harness", "dir_args") {
			result = append(result, strings.ReplaceAll(arg, "{dir}", path))
		}
	}
	for _, path := range []string{p.FilesPath, p.ContextPath} {
		if path == "" {
			continue
		}
		info, err := os.Lstat(path)
		if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			continue
		}
		add(path)
	}
	// The attempt looked at these. Another look has no limit of time, and the
	// folder can be on a share.
	for _, path := range []string{p.Project.Context, p.Output.pass} {
		if path != "" {
			add(path)
		}
	}
	return result
}

// filesPreamble puts the files note before after. A prompt that names one of
// the folders itself gets none. {project_context} counts only with a value: a
// prompt without a project can have the word in its text for another reason.
func filesPreamble(s *settings, p prompt, after string) (string, error) {
	names := func(placeholder string) bool { return strings.Contains(p.Body, placeholder) }
	given := p.FilesPath != "" || p.ContextPath != "" || p.Project.Context != ""
	named := names("{files}") || names("{context}") || p.Project.Context != "" && names("{project_context}")
	if !given || named || s.str("harness", "files_note") == "" {
		return after, nil
	}
	_, b, err := s.readTemplate("harness", "files_note")
	if err != nil {
		return "", err
	}
	var lines []string
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if !lacksValue(line, p) {
			lines = append(lines, withPromptFolders(line, p))
		}
	}
	note := strings.TrimSpace(strings.Join(lines, "\n"))
	if note == "" {
		return after, nil
	}
	if after != "" {
		note += "\n\n" + after
	}
	return note, nil
}

// lacksValue says that the line has a placeholder that has no value.
func lacksValue(line string, p prompt) bool {
	return slices.ContainsFunc(promptPlaceholders(p), func(pair [2]string) bool {
		return pair[1] == "" && strings.Contains(line, pair[0])
	})
}

// branchName is the chains.branch_pattern of a chain in a run. {date} and
// {run_id} both become the run ID, and {chain} the chain. NightAgent only
// passes the name on: it never creates, checks out or pushes a branch.
func branchName(s *settings, runID, chain string) string {
	return strings.NewReplacer("{date}", runID, "{run_id}", runID, "{chain}", chain).Replace(s.str("chains", "branch_pattern"))
}

// withBranch fills {branch} in a prompt or a night note. Outside a run the text
// stays as it is, so a prompt that is not part of a run keeps its words. In a
// run an empty branch_pattern gives an empty name.
func withBranch(text, branch string, inRun bool) string {
	if !inRun {
		return text
	}
	return strings.ReplaceAll(text, "{branch}", branch)
}

func validateHarness(s *settings) error {
	command, resume := s.list("harness", "command"), s.list("harness", "resume_command")
	hasExecutable := func(args []string) bool {
		return len(args) > 0 && args[0] != "" && !strings.HasPrefix(args[0], "{")
	}
	if !hasExecutable(command) || !strings.Contains(strings.Join(command, " "), "{prompt}") {
		return errors.New("harness.command requires an executable and {prompt}")
	}
	if len(resume) > 0 {
		joined := strings.Join(resume, " ")
		if !hasExecutable(resume) || !strings.Contains(joined, "{prompt}") || !strings.Contains(joined, "{session_id}") {
			return errors.New("harness.resume_command requires an executable, {session_id} and {prompt}")
		}
	}
	for _, key := range []string{"command", "resume_command", "resume_args", "extra_args"} {
		slots := 0
		for _, arg := range s.list("harness", key) {
			if !strings.Contains(arg, extraArgsSlot) {
				continue
			}
			slots++
			if slots > 1 || arg != extraArgsSlot || !strings.HasSuffix(key, "command") {
				return fmt.Errorf("harness.%s: %s must be one separate item of command or resume_command", key, extraArgsSlot)
			}
		}
	}
	dirArgs := s.list("harness", "dir_args")
	if len(dirArgs) > 0 {
		withDir := 0
		for _, arg := range dirArgs {
			if strings.Contains(arg, extraArgsSlot) {
				return errors.New("harness.dir_args must not contain {extra_args}")
			}
			if strings.Contains(arg, "{dir}") {
				withDir++
			}
		}
		if withDir != 1 {
			return errors.New("harness.dir_args requires {dir} in one item")
		}
	}
	return nil
}

// checkHarness confirms that the executables a run needs can be found.
func checkHarness(s *settings) error {
	for _, key := range []string{"command", "resume_command"} {
		if args := s.list("harness", key); len(args) > 0 {
			if _, err := exec.LookPath(args[0]); err != nil {
				return fmt.Errorf("harness.%s: %w", key, err)
			}
		}
	}
	return nil
}

var plainWord = regexp.MustCompile(`^[A-Za-z0-9_@%+=:,./{}-]+$`)

// harnessSummary shows the commands a run uses, with placeholders left in.
func harnessSummary(s *settings) []string {
	var lines []string
	for _, kind := range []struct {
		label    string
		resuming bool
	}{{"new session", false}, {"saved session", true}} {
		words := harnessTemplate(s, s.str("harness", "model"), nil, kind.resuming)
		for i, word := range words {
			if !plainWord.MatchString(word) {
				words[i] = strconv.Quote(word)
			}
		}
		lines = append(lines, kind.label+": "+strings.Join(words, " "))
	}
	return lines
}
