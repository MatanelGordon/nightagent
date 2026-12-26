package main

import (
	"context"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// historyStore is where the copies of the prompts are read from. A run writes
// its copies to folders.archive first, because the harness reads them there
// while it runs; a store elsewhere takes them over from that folder.
type historyStore interface {
	// open opens the copy of a step. A copy that is not there, or is a link or
	// a folder, is 410 prompt_missing.
	open(runID, step string) (*os.File, fs.FileInfo, error)
	// filesDir is a local folder with the files of a step.
	filesDir(runID, step string) (string, error)
	// usage counts what is kept, until ctx ends.
	usage(ctx context.Context) (historyUsage, error)
}

// historyFolder keeps the copies in a folder: <run>/<step>, with the files of a
// step in <run>/.files/<step>/.
type historyFolder struct{ root string }

func historyStoreOf(s *settings) historyStore { return historyFolder{root: s.folder("archive")} }

// historyUsage is what the copies take.
type historyUsage struct {
	Runs    int   `json:"runs"`
	Prompts int   `json:"prompts"`
	Bytes   int64 `json:"bytes"`
	// Partial says that there is more: counting took too long, or something
	// could not be read.
	Partial bool `json:"partial,omitempty"`
}

const historyUsageTime = 2 * time.Second

func (h historyFolder) usage(ctx context.Context) (historyUsage, error) {
	var found historyUsage
	err := filepath.WalkDir(h.root, func(path string, entry fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			found.Partial = true
			return fs.SkipAll
		}
		if err != nil {
			if path == h.root {
				return err
			}
			// Retention can remove a run while it is counted.
			found.Partial = found.Partial || !errors.Is(err, fs.ErrNotExist)
			return nil
		}
		rel, err := filepath.Rel(h.root, path)
		if err != nil || rel == "." {
			return err
		}
		parts := strings.Split(rel, string(filepath.Separator))
		if strings.HasPrefix(parts[0], ".") || len(parts) == 1 && !entry.IsDir() {
			if entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if entry.IsDir() {
			if len(parts) == 1 {
				found.Runs++
			}
			return nil
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() {
			found.Partial = found.Partial || err != nil && !errors.Is(err, fs.ErrNotExist)
			return nil
		}
		found.Bytes += info.Size()
		if len(parts) == 2 {
			found.Prompts++
		}
		return nil
	})
	return found, err
}

// historyStorage answers GET /api/history/storage: where history is, how much
// it holds and how long.
func (e *engine) historyStorage(_ http.ResponseWriter, req *http.Request, _ historyRef) (any, error) {
	e.mu.Lock()
	s := e.s
	e.mu.Unlock()
	path := folderPath(s, "archive")
	usage, err := inFolderTime(req.Context(), "count "+path, func(ctx context.Context) (historyUsage, error) {
		ctx, cancel := context.WithTimeout(ctx, historyUsageTime)
		defer cancel()
		return historyStoreOf(s).usage(ctx)
	})
	if err != nil {
		return nil, err
	}
	return struct {
		Path     string `json:"path"`
		KeepDays int    `json:"keep_days"`
		historyUsage
	}{path, s.integer("history", "keep_days"), usage}, nil
}
