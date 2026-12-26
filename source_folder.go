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
)

func init() {
	registerSourceKind(sourceKind{
		Name: "folder", Label: "Shared folder",
		Fields: []sourceField{
			{Key: "path", Label: "Folder", Help: "", Type: "path", Required: true, Default: ""},
			{Key: "inbox", Label: "Inbox", Help: "The folder below it where prompts wait.", Type: "path", Default: "inbox"},
			{Key: "outputs", Label: "Outputs", Help: "The folder below it that gets the answers. Leave it empty to copy none back.", Type: "path", Default: "outputs"},
		},
		Check: checkFolderSource,
		Open:  openFolderSource,
	})
}

// readFolder lists the inbox of a source. Tests replace it.
var readFolder = os.ReadDir

type folderSource struct {
	config  sourceConfig
	s       *settings
	inbox   string
	outputs string
	state   string
	limits  filesLimits
	mu      sync.RWMutex
	folders map[string]bool
	held    map[string]string // the prompts that are held, with who holds each unless this instance does
}

func openFolderSource(config sourceConfig, env sourceEnv) (source, error) {
	inbox, ok := folderInbox(config, env.Settings)
	if !ok {
		return nil, fmt.Errorf("sources.%s.kind is not folder", config.ID)
	}
	if err := env.Settings.folderSourceApart(config, env.Settings.sources, resolvedInTime); err != nil {
		return nil, err
	}
	state := env.StateDir
	if state == "" {
		state = filepath.Join(env.Settings.folder("results"), ".sources", config.ID)
	}
	return &folderSource{
		config: config, s: env.Settings, inbox: inbox, outputs: folderOutputs(config, env.Settings),
		state: state, limits: limitsOf(env.Settings), folders: map[string]bool{}, held: map[string]string{},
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

func pathsOverlap(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	return contains(a, b) || contains(b, a)
}

func (f *folderSource) Config() sourceConfig { return f.config }

func folderVersion(info fs.FileInfo) string {
	return fmt.Sprintf("%d:%d", info.Size(), info.ModTime().UnixNano())
}

func (f *folderSource) List(ctx context.Context) ([]sourceEntry, error) {
	var items []sourceEntry
	if err := f.bounded(ctx, "list", func() (err error) { items, err = f.list(ctx); return err }); err != nil {
		return nil, err
	}
	return items, nil
}

func (f *folderSource) list(ctx context.Context) ([]sourceEntry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	entries, err := readFolder(f.inbox)
	if err != nil {
		return nil, f.explain("read", err)
	}
	settled, err := f.settleListedSwaps(ctx, entries)
	if err != nil {
		return nil, err
	}
	if settled {
		if entries, err = readFolder(f.inbox); err != nil {
			return nil, f.explain("read", err)
		}
	}
	return f.listed(ctx, entries)
}

func (f *folderSource) listed(ctx context.Context, entries []os.DirEntry) ([]sourceEntry, error) {
	items := make([]sourceEntry, 0, len(entries))
	folders := map[string]bool{}
	f.mu.RLock()
	held := make(map[string]string, len(f.held))
	for name, holder := range f.held {
		held[name] = holder
	}
	f.mu.RUnlock()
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
		holder, isHeld := held[entry.Name()]
		items = append(items, sourceEntry{Name: entry.Name(), Version: folderVersion(info), Size: info.Size(), Changed: info.ModTime(), Held: isHeld, HeldBy: holder})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Name < items[j].Name })
	f.mu.Lock()
	f.folders = folders
	f.mu.Unlock()
	return items, nil
}

func (f *folderSource) Read(ctx context.Context, entry sourceEntry) ([]byte, sourceEntry, error) {
	var raw []byte
	var current sourceEntry
	if err := f.bounded(ctx, "read", func() (err error) { raw, current, err = f.read(ctx, entry); return err }); err != nil {
		return nil, sourceEntry{}, err
	}
	return raw, current, nil
}

func (f *folderSource) read(ctx context.Context, entry sourceEntry) ([]byte, sourceEntry, error) {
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

func (f *folderSource) Begin(ctx context.Context, start sourceStart) (sourceLease, error) {
	return f.begin(ctx, start)
}

func (f *folderSource) Claim(_ context.Context, _ sourceLease, _ []sourceEntry) ([]sourceEntry, error) {
	return nil, nil
}

func (f *folderSource) Finish(ctx context.Context, lease sourceLease, committed bool, taken []sourceEntry) []sourceLeft {
	return f.finish(ctx, lease, committed, taken)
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

// sourceClaims says whether a start takes the files of the source away: it
// moves them, and the source can be written. Any other source leaves them
// where they are.
func sourceClaims(config sourceConfig, s *settings) bool {
	return !config.ReadOnly && sourceSnapshot(config, s) == "move"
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

// syncInboxFolder is replaced in tests to model a folder that cannot be synced.
var syncInboxFolder = syncFolder

// putPrompt commits a prompt and its files as one visible folder-source pair.
// A hard link is the no-replace operation for the prompt name.
func (f *folderSource) putPrompt(ctx context.Context, name string, raw []byte, files string, created *folderTaken) error {
	if created == nil {
		created = &folderTaken{Size: int64(len(raw)), Digest: digest(raw)}
	}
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
		created.Files = manifest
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
	info, err := os.Lstat(tmp)
	if err != nil {
		return err
	}
	created.Name, created.ChangedNS, created.created = name, info.ModTime().UnixNano(), info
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
	if err = syncInboxFolder(f.inbox); err != nil { // What failed must not wait for a start.
		return errors.Join(err, f.removeDraft(*created))
	}
	return nil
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

func (f *folderSource) Publish(ctx context.Context, out outputSet) error {
	if f.outputs == "" {
		return nil
	}
	if err := f.ensureOutputs(); err != nil {
		return fmt.Errorf("source outputs folder %s: %w", f.outputs, err)
	}
	return publishFolderOutputs(ctx, f.outputs, out)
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
	var items []fileItem
	if err := f.bounded(ctx, "list files", func() (err error) { items, err = f.fileStore().ListFiles(ctx, name); return err }); err != nil {
		return nil, err
	}
	return items, nil
}
func (f *folderSource) CopyFiles(ctx context.Context, name, to string, limits filesLimits) (*filesManifest, error) {
	var manifest *filesManifest
	if err := f.bounded(ctx, "copy files", func() (err error) {
		manifest, err = f.fileStore().CopyFiles(ctx, name, to, limits)
		return err
	}); err != nil {
		return nil, err
	}
	return manifest, nil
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
