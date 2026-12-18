package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// claude-setup merges NightAgent's wanted Claude Code settings into the user's
// settings.json. A Claude session proposes the merge, and NightAgent writes it
// only after checking that every value the user already had survived.

const (
	setupSessionLimit = 10 * time.Minute
	setupSystemNote   = "You are merging Claude Code settings for NightAgent. Reply with the requested JSON only. Do not edit files or run tools."
	backupSuffix      = ".nightagent-backup-"
	backupTimeFormat  = "20060102-150405"
	newSettingsMode   = 0600
	settingsDirMode   = 0700
	leftUnchanged     = "NightAgent left the file unchanged"
)

type setupOptions struct {
	target string
	dryRun bool
	out    io.Writer
}

type claudeSettingsFile struct {
	path   string // the real file, after following symlinks
	exists bool
	raw    []byte
	tree   map[string]any
	mode   os.FileMode
}

func runClaudeSetup(ctx context.Context, s *settings, args []string) error {
	flags := flag.NewFlagSet("claude-setup", flag.ContinueOnError)
	target := flags.String("settings", "", "Claude settings file (default $CLAUDE_CONFIG_DIR/settings.json, else ~/.claude/settings.json)")
	dryRun := flags.Bool("dry-run", false, "show the merged settings without writing them")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("claude-setup takes no arguments, got %q", flags.Arg(0))
	}
	return claudeSetup(ctx, s, setupOptions{target: *target, dryRun: *dryRun, out: os.Stdout})
}

func settingsTarget(explicit string) (string, error) {
	if explicit != "" {
		return filepath.Abs(explicit)
	}
	if dir := os.Getenv("CLAUDE_CONFIG_DIR"); dir != "" {
		return filepath.Join(dir, "settings.json"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("find the home folder for Claude settings: %w", err)
	}
	return filepath.Join(home, ".claude", "settings.json"), nil
}

func claudeSetup(ctx context.Context, s *settings, o setupOptions) error {
	target, err := settingsTarget(o.target)
	if err != nil {
		return err
	}
	current, err := loadClaudeSettings(target)
	if err != nil {
		return err
	}
	wanted, err := loadWantedSettings(s)
	if err != nil {
		return err
	}
	wanted, allowed := withoutOverrides(wanted, current.tree)
	before := append(gaps(wanted, current.tree, ""), allowed...)
	if !hasMissing(before) {
		fmt.Fprintf(o.out, "%s already has NightAgent's Claude settings. Nothing to merge.\n", current.path)
		reportKept(o.out, before)
		return nil
	}
	fmt.Fprintf(o.out, "Starting a %s session to merge NightAgent's settings into %s\n", harnessName(s), current.path)
	proposal, merged, err := proposeMerge(ctx, s, current, wanted)
	if err != nil {
		return err
	}
	if err = checkMerge(current.tree, wanted, merged, proposal.Skipped); err != nil {
		return fmt.Errorf("%w, so %s", err, leftUnchanged)
	}
	formatted := append(encodeJSON(merged, true), '\n')
	reportMerge(o.out, current.tree, merged, before, proposal.Skipped)
	if o.dryRun {
		fmt.Fprintf(o.out, "\n%s\nDry run: nothing was written.\n", formatted)
		return nil
	}
	if current.exists && bytes.Equal(formatted, current.raw) {
		fmt.Fprintln(o.out, "The merge matches the current file. Nothing to write.")
		return nil
	}
	return replaceClaudeSettings(current, formatted, o.out)
}

func loadClaudeSettings(target string) (claudeSettingsFile, error) {
	path, err := filepath.EvalSymlinks(target)
	if errors.Is(err, fs.ErrNotExist) {
		if info, lerr := os.Lstat(target); lerr == nil && info.Mode()&os.ModeSymlink != 0 {
			return claudeSettingsFile{}, fmt.Errorf("%s is a symlink to a missing file", target)
		}
		return claudeSettingsFile{path: target, tree: map[string]any{}, mode: newSettingsMode}, nil
	}
	if err != nil {
		return claudeSettingsFile{}, err
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return claudeSettingsFile{}, err
	}
	info, err := os.Stat(path)
	if err != nil {
		return claudeSettingsFile{}, err
	}
	file := claudeSettingsFile{path: path, exists: true, raw: raw, tree: map[string]any{}, mode: info.Mode().Perm()}
	if len(bytes.TrimSpace(raw)) == 0 {
		return file, nil
	}
	var tree any
	if err = json.Unmarshal(raw, &tree); err != nil {
		return claudeSettingsFile{}, fmt.Errorf("%s is not valid JSON, so %s: %w", path, leftUnchanged, err)
	}
	object, ok := tree.(map[string]any)
	if !ok {
		return claudeSettingsFile{}, fmt.Errorf("%s must hold a JSON object, so %s", path, leftUnchanged)
	}
	file.tree = object
	return file, nil
}

func loadWantedSettings(s *settings) (map[string]any, error) {
	path := s.path(s.str("claude", "settings_wanted"))
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read claude.settings_wanted: %w", err)
	}
	var wanted map[string]any
	if err = json.Unmarshal(raw, &wanted); err != nil || wanted == nil {
		return nil, fmt.Errorf("claude.settings_wanted (%s) must hold a JSON object: %v", path, err)
	}
	return wanted, nil
}

func hasMissing(list []gap) bool {
	for _, g := range list {
		if !g.conflict {
			return true
		}
	}
	return false
}

// proposeMerge asks Claude for the merged settings, with secrets hidden, and
// returns its proposal and the merged object with the secrets restored.
func proposeMerge(ctx context.Context, s *settings, current claudeSettingsFile, wanted map[string]any) (mergeProposal, map[string]any, error) {
	hidden, secrets := redact(current.tree)
	template, err := os.ReadFile(s.path(s.str("claude", "settings_prompt")))
	if err != nil {
		return mergeProposal{}, nil, fmt.Errorf("read claude.settings_prompt: %w", err)
	}
	prompt := strings.NewReplacer(
		"{target}", current.path,
		"{current}", string(encodeJSON(hidden, true)),
		"{wanted}", string(encodeJSON(wanted, true)),
	).Replace(string(template))
	args := harnessArgs(harnessTemplate(s, s.str("harness", "model"), nil, false), prompt, setupSystemNote, "")
	// An empty folder keeps project instructions and files out of the session.
	workdir, err := os.MkdirTemp("", "nightagent-claude-setup-*")
	if err != nil {
		return mergeProposal{}, nil, err
	}
	defer os.RemoveAll(workdir)
	ctx, cancel := context.WithTimeout(ctx, min(s.duration("harness", "timeout"), setupSessionLimit))
	defer cancel()
	result := execute(ctx, args, workdir, os.Environ(), func(string) {}, func(string) {})
	if result.err != nil {
		return mergeProposal{}, nil, fmt.Errorf("the %s session failed, so %s: %w\n%s", harnessName(s), leftUnchanged, result.err, strings.TrimSpace(result.diagnostics))
	}
	proposal, err := parseProposal(result.answer)
	if err != nil {
		return mergeProposal{}, nil, fmt.Errorf("%w, so %s", err, leftUnchanged)
	}
	var proposed any
	if err = json.Unmarshal(proposal.Settings, &proposed); err != nil {
		return mergeProposal{}, nil, fmt.Errorf("the proposal is not valid JSON, so %s: %w", leftUnchanged, err)
	}
	restored, err := restoreSecrets(proposed, secrets)
	if err != nil {
		return mergeProposal{}, nil, fmt.Errorf("%w, so %s", err, leftUnchanged)
	}
	merged, ok := restored.(map[string]any)
	if !ok {
		return mergeProposal{}, nil, fmt.Errorf("the proposal is not a JSON object, so %s", leftUnchanged)
	}
	return proposal, merged, nil
}

func reportKept(out io.Writer, before []gap) {
	for _, g := range before {
		if g.conflict {
			fmt.Fprintf(out, "  Kept your value: %s\n", g.path)
		}
	}
}

func reportMerge(out io.Writer, current map[string]any, merged any, before []gap, skipped []skipNote) {
	fmt.Fprintln(out, "Claude's merge keeps every setting you had.")
	for _, g := range gaps(merged, current, "") {
		fmt.Fprintf(out, "  Added: %s\n", g.path)
	}
	reportKept(out, before)
	for _, note := range skipped {
		fmt.Fprintf(out, "  Skipped: %s (%s)\n", note.Path, note.Reason)
	}
}

func replaceClaudeSettings(current claudeSettingsFile, content []byte, out io.Writer) error {
	latest, err := os.ReadFile(current.path)
	existsNow := err == nil
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if existsNow != current.exists || !bytes.Equal(latest, current.raw) {
		return fmt.Errorf("%s changed while Claude was merging, so %s. Run claude-setup again", current.path, leftUnchanged)
	}
	// Root must not take the file over: Claude ignores settings its user cannot read.
	owner, err := ownerFor(current.path)
	if err != nil {
		return err
	}
	if current.exists {
		backup, err := backupPath(current.path)
		if err != nil {
			return err
		}
		if err = atomicAs(backup, current.raw, current.mode, owner); err != nil {
			return fmt.Errorf("back up %s: %w", current.path, err)
		}
		fmt.Fprintf(out, "Backup: %s\n", backup)
	} else if err = makeDirsAs(filepath.Dir(current.path), settingsDirMode, owner); err != nil {
		return err
	}
	if err = atomicAs(current.path, content, current.mode, owner); err != nil {
		return fmt.Errorf("write %s: %w", current.path, err)
	}
	fmt.Fprintf(out, "Updated %s\n", current.path)
	return nil
}

// backupPath picks a backup name that does not overwrite an earlier backup.
func backupPath(path string) (string, error) {
	base := path + backupSuffix + time.Now().Format(backupTimeFormat)
	candidate := base
	for n := 2; ; n++ {
		if _, err := os.Lstat(candidate); errors.Is(err, fs.ErrNotExist) {
			return candidate, nil
		} else if err != nil {
			return "", err
		}
		candidate = fmt.Sprintf("%s-%d", base, n)
	}
}
