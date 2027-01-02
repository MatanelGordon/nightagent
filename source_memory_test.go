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
	"time"
)

func init() {
	registerSourceKind(sourceKind{
		Name: "memory", Label: "Memory", Remote: true,
		Open: func(config sourceConfig, _ sourceEnv) (source, error) { return newMemorySource(config), nil },
	})
}

// memorySource is the shared test double for engine and API source tests. Its
// fault fields model a down source, a slow call, lost claims and publish errors.
type memorySource struct {
	mu         sync.Mutex
	config     sourceConfig
	prompts    map[string][]byte
	files      map[string]map[string][]byte
	held       map[string]bool
	down       bool
	slow       <-chan struct{}
	reached    chan<- struct{}
	lost       map[string]bool
	publishErr error
	published  []outputSet
}

func newMemorySource(config sourceConfig) *memorySource {
	if config.Timeout == 0 {
		config.Timeout = 30 * time.Second
	}
	if config.Fields == nil {
		config.Fields = map[string]any{}
	}
	return &memorySource{config: config, prompts: map[string][]byte{}, files: map[string]map[string][]byte{}, held: map[string]bool{}, lost: map[string]bool{}}
}

func (m *memorySource) wait(ctx context.Context) error {
	m.mu.Lock()
	down, slow, reached := m.down, m.slow, m.reached
	m.mu.Unlock()
	if down {
		return errors.New("memory source is down")
	}
	if slow != nil {
		select {
		case reached <- struct{}{}:
		default:
		}
		select {
		case <-slow:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return ctx.Err()
}

func (m *memorySource) Config() sourceConfig { return m.config }

func (m *memorySource) List(ctx context.Context) ([]sourceEntry, error) {
	if err := m.wait(ctx); err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	items := make([]sourceEntry, 0, len(m.prompts))
	for name, raw := range m.prompts {
		if safeName(name) {
			items = append(items, sourceEntry{Name: name, Version: digest(raw), Size: int64(len(raw)), Held: m.held[name]})
		}
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Name < items[j].Name })
	return items, nil
}

func (m *memorySource) Read(ctx context.Context, entry sourceEntry) ([]byte, sourceEntry, error) {
	if err := m.wait(ctx); err != nil {
		return nil, sourceEntry{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	raw, ok := m.prompts[entry.Name]
	if !ok {
		return nil, sourceEntry{}, fmt.Errorf("%w: %s", errPromptGone, entry.Name)
	}
	copy := append([]byte(nil), raw...)
	current := sourceEntry{Name: entry.Name, Version: digest(copy), Digest: digest(copy), Size: int64(len(copy)), Held: m.held[entry.Name]}
	return copy, current, nil
}

func (m *memorySource) Begin(ctx context.Context, start sourceStart) (sourceLease, error) {
	if err := m.wait(ctx); err != nil {
		return sourceLease{}, err
	}
	return sourceLease{Start: start}, nil
}

func (m *memorySource) Claim(ctx context.Context, _ sourceLease, entries []sourceEntry) ([]sourceEntry, error) {
	if err := m.wait(ctx); err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	var lost []sourceEntry
	for _, entry := range entries {
		if m.lost[entry.Name] || m.held[entry.Name] {
			lost = append(lost, entry)
			continue
		}
		m.held[entry.Name] = true
	}
	return lost, nil
}

func (m *memorySource) Finish(ctx context.Context, _ sourceLease, committed bool, entries []sourceEntry) []sourceLeft {
	if err := m.wait(ctx); err != nil {
		return []sourceLeft{{Why: "unreachable", Err: err}}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	var left []sourceLeft
	for _, entry := range entries {
		delete(m.held, entry.Name)
		if !committed || m.config.ReadOnly || m.config.Snapshot == "keep" || m.config.Snapshot == "copy" {
			continue
		}
		raw, ok := m.prompts[entry.Name]
		if !ok {
			continue
		}
		if entry.Digest != "" && digest(raw) != entry.Digest {
			left = append(left, sourceLeft{Name: entry.Name, Why: "changed", Err: errors.New("prompt changed")})
			continue
		}
		delete(m.prompts, entry.Name)
		delete(m.files, entry.Name)
	}
	return left
}

func (m *memorySource) Put(ctx context.Context, name string, raw []byte, replace bool) error {
	if err := m.wait(ctx); err != nil {
		return err
	}
	if !safeName(name) {
		return wrongInput{fmt.Errorf("%q is not a source file name", name)}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, exists := m.prompts[name]; exists && !replace {
		return &fs.PathError{Op: "put", Path: name, Err: fs.ErrExist}
	}
	m.prompts[name] = append([]byte(nil), raw...)
	return nil
}

func (m *memorySource) Remove(ctx context.Context, name string) error {
	if err := m.wait(ctx); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, exists := m.prompts[name]; !exists {
		return fmt.Errorf("%w: %s", errPromptGone, name)
	}
	delete(m.prompts, name)
	return nil
}

func (m *memorySource) Publish(ctx context.Context, out outputSet) error {
	if err := m.wait(ctx); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.publishErr != nil {
		return m.publishErr
	}
	m.published = append(m.published, out)
	return nil
}

func (m *memorySource) Check(ctx context.Context) sourceHealth {
	err := m.wait(ctx)
	return sourceHealth{OK: err == nil, Checks: []sourceCheck{{Name: "reach", OK: err == nil, Detail: oneLine(fieldText(err))}}}
}

func (m *memorySource) HasFiles(name string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.files[name]) > 0
}

func (m *memorySource) ListFiles(ctx context.Context, name string) ([]fileItem, error) {
	if err := m.wait(ctx); err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	items := make([]fileItem, 0, len(m.files[name]))
	for path, raw := range m.files[name] {
		items = append(items, fileItem{Path: path, Bytes: int64(len(raw))})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Path < items[j].Path })
	return items, nil
}

func (m *memorySource) CopyFiles(ctx context.Context, name, to string, limits filesLimits) (*filesManifest, error) {
	if err := m.wait(ctx); err != nil {
		return nil, err
	}
	m.mu.Lock()
	files := map[string][]byte{}
	for path, raw := range m.files[name] {
		files[path] = append([]byte(nil), raw...)
	}
	m.mu.Unlock()
	if len(files) == 0 {
		return nil, nil
	}
	if err := os.Mkdir(to, 0750); err != nil {
		return nil, err
	}
	for path, raw := range files {
		if issue := checkFilesName(path); issue != nil {
			return nil, issue
		}
		target := filepath.Join(to, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(target), 0750); err != nil {
			return nil, err
		}
		if err := os.WriteFile(target, raw, 0440); err != nil {
			return nil, err
		}
	}
	return filesManifestAt(to, limits)
}

func (m *memorySource) PutFile(ctx context.Context, name, path string, reader io.Reader, max int64) error {
	if err := m.wait(ctx); err != nil {
		return err
	}
	if issue := checkFilesName(path); issue != nil {
		return issue
	}
	raw, err := io.ReadAll(io.LimitReader(reader, max+1))
	if err != nil {
		return err
	}
	if int64(len(raw)) > max {
		return &filesError{Why: "too_large", Path: path, Limit: max}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.files[name] == nil {
		m.files[name] = map[string][]byte{}
	}
	m.files[name][path] = raw
	return nil
}

func (m *memorySource) RemoveFiles(ctx context.Context, name, path string) error {
	if err := m.wait(ctx); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if path == "" {
		delete(m.files, name)
		return nil
	}
	if _, exists := m.files[name][path]; !exists {
		return fs.ErrNotExist
	}
	delete(m.files[name], path)
	return nil
}

func (m *memorySource) MoveFiles(ctx context.Context, from, to string) error {
	if err := m.wait(ctx); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.files[to]) > 0 {
		return fs.ErrExist
	}
	m.files[to] = m.files[from]
	delete(m.files, from)
	return nil
}

func memoryFileText(m *memorySource, name, path string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return strings.TrimSpace(string(m.files[name][path]))
}
