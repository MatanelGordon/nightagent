package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
)

func init() {
	registerSourceKind(sourceKind{
		Name: "folder", Label: "Shared folder",
		Fields: []sourceField{
			{Key: "path", Label: "Folder", Help: "Root folder of the source", Type: "path", Required: true, Default: ""},
			{Key: "inbox", Label: "Inbox", Help: "Prompt folder below the root", Type: "path", Default: "inbox"},
			{Key: "outputs", Label: "Outputs", Help: "Published copies below the root; empty disables copies", Type: "path", Default: "outputs"},
		},
		Check: checkFolderSource,
		Open:  openFolderSource,
	})
}

type folderSource struct {
	config  sourceConfig
	s       *settings
	inbox   string
	outputs string
	limits  filesLimits
	mu      sync.RWMutex
	folders map[string]bool
}

func openFolderSource(config sourceConfig, env sourceEnv) (source, error) {
	inbox, ok := folderInbox(config, env.Settings)
	if !ok {
		return nil, fmt.Errorf("sources.%s.kind is not folder", config.ID)
	}
	return &folderSource{
		config: config, s: env.Settings, inbox: inbox, outputs: folderOutputs(config, env.Settings),
		limits: limitsOf(env.Settings), folders: map[string]bool{},
	}, nil
}

func folderRoot(config sourceConfig, s *settings) string {
	if config.ID == defaultSourceID {
		return s.path(s.str("folders", "share"))
	}
	path, _ := config.Fields["path"].(string)
	return s.path(path)
}

func folderInbox(config sourceConfig, s *settings) (string, bool) {
	if config.ID == defaultSourceID {
		return s.folder("inbox"), true
	}
	if config.Kind != "folder" {
		return "", false
	}
	inbox, _ := config.Fields["inbox"].(string)
	return filepath.Join(folderRoot(config, s), filepath.FromSlash(inbox)), true
}

func folderOutputs(config sourceConfig, s *settings) string {
	if config.ID == defaultSourceID || config.Kind != "folder" {
		return ""
	}
	outputs, _ := config.Fields["outputs"].(string)
	if outputs == "" {
		return ""
	}
	return filepath.Join(folderRoot(config, s), filepath.FromSlash(outputs))
}

func checkFolderSource(config sourceConfig, s *settings) error {
	for _, key := range []string{"inbox", "outputs"} {
		value, _ := config.Fields[key].(string)
		if key == "outputs" && value == "" {
			continue
		}
		if value == "" || filepath.IsAbs(value) || filepath.Clean(value) == "." || filepath.Clean(value) == ".." || strings.HasPrefix(filepath.ToSlash(filepath.Clean(value)), "../") {
			return fmt.Errorf("sources.%s.%s must be a relative folder without .. segments", config.ID, key)
		}
	}
	inbox, _ := folderInbox(config, s)
	if outputs := folderOutputs(config, s); outputs != "" && pathsOverlap(inbox, outputs) {
		return fmt.Errorf("sources.%s.outputs must be separate from sources.%s.inbox", config.ID, config.ID)
	}
	return nil
}

func (s *settings) validateFolderSources() error {
	type folderPath struct {
		id, key, path string
	}
	var paths []folderPath
	for _, source := range s.sources {
		if source.Kind != "folder" || source.ID == defaultSourceID {
			continue
		}
		inbox, _ := folderInbox(source, s)
		paths = append(paths, folderPath{source.ID, "inbox", inbox})
		if outputs := folderOutputs(source, s); outputs != "" {
			paths = append(paths, folderPath{source.ID, "outputs", outputs})
		}
	}
	for _, item := range paths {
		for _, key := range append([]string{"scheduled", "logs"}, shareFolders...) {
			if pathsOverlap(item.path, s.folder(key)) {
				return fmt.Errorf("sources.%s.%s must be separate from folders.%s", item.id, item.key, key)
			}
		}
	}
	for i := range paths {
		for j := i + 1; j < len(paths); j++ {
			if paths[i].id != paths[j].id && pathsOverlap(paths[i].path, paths[j].path) {
				return fmt.Errorf("sources.%s.%s must be separate from sources.%s.%s", paths[j].id, paths[j].key, paths[i].id, paths[i].key)
			}
		}
	}
	return nil
}

func pathsOverlap(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	return contains(a, b) || contains(b, a)
}

func (f *folderSource) Config() sourceConfig { return f.config }

func folderVersion(info fs.FileInfo) string {
	return fmt.Sprintf("%d:%d", info.Size(), info.ModTime().UnixNano())
}

func (f *folderSource) List(ctx context.Context) ([]sourceEntry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(f.inbox)
	if err != nil {
		return nil, err
	}
	items := make([]sourceEntry, 0, len(entries))
	folders := map[string]bool{}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if entry.IsDir() {
			folders[entry.Name()] = true
			continue
		}
		if !safeName(entry.Name()) {
			continue
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		items = append(items, sourceEntry{Name: entry.Name(), Version: folderVersion(info), Size: info.Size(), Changed: info.ModTime()})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Name < items[j].Name })
	f.mu.Lock()
	f.folders = folders
	f.mu.Unlock()
	return items, nil
}

func (f *folderSource) Read(ctx context.Context, entry sourceEntry) ([]byte, sourceEntry, error) {
	if err := ctx.Err(); err != nil {
		return nil, sourceEntry{}, err
	}
	if !safeName(entry.Name) {
		return nil, sourceEntry{}, wrongInput{fmt.Errorf("%q is not a source file name", entry.Name)}
	}
	path := filepath.Join(f.inbox, entry.Name)
	before, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, sourceEntry{}, fmt.Errorf("%w: %s", errPromptGone, entry.Name)
	}
	if err != nil {
		return nil, sourceEntry{}, err
	}
	if !before.Mode().IsRegular() {
		return nil, sourceEntry{}, errRefused
	}
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, sourceEntry{}, fmt.Errorf("%w: %s", errPromptGone, entry.Name)
		}
		return nil, sourceEntry{}, err
	}
	defer func() { _ = file.Close() }()
	after, err := file.Stat()
	if err != nil || !after.Mode().IsRegular() || !os.SameFile(before, after) {
		if err == nil {
			err = errors.New("the waiting file changed while it was being read")
		}
		return nil, sourceEntry{}, err
	}
	raw, err := readWaitingFile(file)
	if err != nil {
		return nil, sourceEntry{}, err
	}
	done, err := file.Stat()
	if err != nil || int64(len(raw)) != after.Size() || done.Size() != after.Size() || !done.ModTime().Equal(after.ModTime()) {
		if err == nil {
			err = errors.New("the waiting file changed while it was being read")
		}
		return nil, sourceEntry{}, err
	}
	current := sourceEntry{Name: entry.Name, Version: folderVersion(after), Digest: digest(raw), Size: after.Size(), Changed: after.ModTime()}
	return raw, current, nil
}

func (f *folderSource) Begin(_ context.Context, start sourceStart) (sourceLease, error) {
	return sourceLease{Start: start}, nil
}

func (f *folderSource) Claim(_ context.Context, _ sourceLease, _ []sourceEntry) ([]sourceEntry, error) {
	return nil, nil
}

func (f *folderSource) Finish(ctx context.Context, _ sourceLease, committed bool, taken []sourceEntry) []sourceLeft {
	if !committed || f.config.ReadOnly || sourceSnapshot(f.config, f.s) != "move" {
		return nil
	}
	var left []sourceLeft
	for _, entry := range taken {
		raw, current, err := f.Read(ctx, entry)
		switch {
		case errors.Is(err, errPromptGone):
			continue
		case err != nil:
			left = append(left, sourceLeft{Name: entry.Name, Why: "unreadable", Err: err})
		case entry.Digest != "" && current.Digest != entry.Digest:
			left = append(left, sourceLeft{Name: entry.Name, Why: "changed", Err: errors.New("the prompt changed after the run took it")})
		case digest(raw) != current.Digest:
			left = append(left, sourceLeft{Name: entry.Name, Why: "changed", Err: errors.New("the prompt changed after the run took it")})
		default:
			if err := f.removePromptAndFiles(ctx, entry.Name); err != nil && !errors.Is(err, errPromptGone) {
				left = append(left, sourceLeft{Name: entry.Name, Why: "not_removed", Err: err})
			}
		}
	}
	return left
}

func (f *folderSource) removePromptAndFiles(ctx context.Context, name string) error {
	files := filepath.Join(f.inbox, filesFolder(name))
	removing := ""
	if _, err := os.Lstat(files); err == nil {
		other, shareErr := filesSharer(f.inbox, name)
		if shareErr != nil {
			return shareErr
		}
		if other == "" {
			removing, err = os.MkdirTemp(f.inbox, ".nightagent-removing-"+promptStem(name)+"-*")
			if err == nil {
				err = os.Remove(removing)
			}
			if err == nil {
				err = os.Rename(files, removing)
			}
		}
		if err != nil {
			return err
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := f.Remove(ctx, name); err != nil {
		if removing != "" {
			err = errors.Join(err, os.Rename(removing, files))
		}
		return err
	}
	if removing != "" {
		return os.RemoveAll(removing)
	}
	return nil
}

func sourceSnapshot(config sourceConfig, s *settings) string {
	if config.Snapshot != "" {
		return config.Snapshot
	}
	return s.str("folders", "snapshot")
}

func (f *folderSource) Put(ctx context.Context, name string, raw []byte, replace bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !safeName(name) {
		return wrongInput{fmt.Errorf("%q is not a source file name", name)}
	}
	path := filepath.Join(f.inbox, name)
	if replace {
		return atomic(path, raw, 0640)
	}
	tmp, err := stageInboxPrompt(f.inbox, raw)
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp) }()
	if err = ctx.Err(); err == nil {
		err = linkPrompt(tmp, path)
	}
	if err != nil {
		return err
	}
	return syncFolder(f.inbox)
}

// putPrompt commits a prompt and its files as one visible folder-source pair.
// A hard link is the no-replace operation for the prompt name.
func (f *folderSource) putPrompt(ctx context.Context, name string, raw []byte, files string) error {
	stagedFiles := ""
	if files != "" {
		staging, err := os.MkdirTemp(f.inbox, ".nightagent-enqueue-*")
		if err != nil {
			return err
		}
		defer func() { _ = os.RemoveAll(staging) }()
		stagedFiles = filepath.Join(staging, "files")
		manifest, err := filesWalk(files, stagedFiles, f.limits)
		if err != nil {
			return err
		}
		if manifest == nil {
			return &filesError{Why: "unreadable", Path: filepath.Base(files)}
		}
	}
	targetFiles := filepath.Join(f.inbox, filesFolder(name))
	if _, err := os.Lstat(targetFiles); err == nil {
		return &fs.PathError{Op: "enqueue", Path: targetFiles, Err: fs.ErrExist}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if stagedFiles != "" {
		other, err := filesSharer(f.inbox, name)
		if err != nil {
			return err
		}
		if other != "" {
			return &fs.PathError{Op: "enqueue", Path: targetFiles, Err: fs.ErrExist}
		}
	}
	tmp, err := stageInboxPrompt(f.inbox, raw)
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp) }()
	if err = ctx.Err(); err != nil {
		return err
	}
	if stagedFiles != "" {
		if err = os.Rename(stagedFiles, targetFiles); err != nil {
			return err
		}
	}
	if err = linkPrompt(tmp, filepath.Join(f.inbox, name)); err != nil {
		if stagedFiles != "" {
			err = errors.Join(err, os.RemoveAll(targetFiles))
		}
		if errors.Is(err, fs.ErrExist) {
			return err
		}
		return fmt.Errorf("%w; the inbox folder must support hard links, so that a prompt put back never replaces a file", err)
	}
	return syncFolder(f.inbox)
}

func (f *folderSource) Remove(ctx context.Context, name string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !safeName(name) {
		return wrongInput{fmt.Errorf("%q is not a source file name", name)}
	}
	err := os.Remove(filepath.Join(f.inbox, name))
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%w: %s", errPromptGone, name)
	}
	return err
}

func (f *folderSource) Publish(context.Context, outputSet) error { return nil }

func (f *folderSource) Check(ctx context.Context) sourceHealth {
	start := time.Now()
	checks := []sourceCheck{{Name: "reach", OK: true}}
	_, err := f.List(ctx)
	checks = append(checks, sourceCheck{Name: "list", OK: err == nil, Detail: oneLine(fieldText(err)), LatencyMS: time.Since(start).Milliseconds()})
	if err == nil && !f.config.ReadOnly {
		probe, probeErr := os.CreateTemp(f.inbox, ".nightagent-source-check-*")
		if probeErr == nil {
			probeErr = probe.Close()
			probeErr = errors.Join(probeErr, os.Remove(probe.Name()))
		}
		checks = append(checks, sourceCheck{Name: "write", OK: probeErr == nil, Detail: oneLine(fieldText(probeErr))})
	}
	ok := true
	for _, check := range checks {
		ok = ok && check.OK
	}
	return sourceHealth{OK: ok, Checks: checks}
}

func (f *folderSource) fileStore() folderFiles {
	f.mu.RLock()
	defer f.mu.RUnlock()
	folders := make(map[string]bool, len(f.folders))
	for name, present := range f.folders {
		folders[name] = present
	}
	return folderFiles{rootDir: f.inbox, limits: f.limits, folders: folders}
}

func (f *folderSource) HasFiles(name string) bool { return f.fileStore().HasFiles(name) }
func (f *folderSource) ListFiles(ctx context.Context, name string) ([]fileItem, error) {
	return f.fileStore().ListFiles(ctx, name)
}
func (f *folderSource) CopyFiles(ctx context.Context, name, to string, limits filesLimits) (*filesManifest, error) {
	return f.fileStore().CopyFiles(ctx, name, to, limits)
}
func (f *folderSource) PutFile(ctx context.Context, name, path string, reader io.Reader, max int64) error {
	return f.fileStore().PutFile(ctx, name, path, reader, max)
}
func (f *folderSource) RemoveFiles(ctx context.Context, name, path string) error {
	return f.fileStore().RemoveFiles(ctx, name, path)
}
func (f *folderSource) MoveFiles(ctx context.Context, from, to string) error {
	return f.fileStore().MoveFiles(ctx, from, to)
}
