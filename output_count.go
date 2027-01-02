package main

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	syncatomic "sync/atomic"
	"syscall"
	"time"
)

// The count of the new files of a step that has a folder of its own.

// outputFiles is how many files were in the folder of a step when its harness
// had ended. More says that there are more of them, or that not all was seen.
type outputFiles struct {
	Count int  `json:"count"`
	More  bool `json:"more,omitempty"`
}

// outputCountLimit and outputCountTime end a count. Tests shorten them.
var (
	outputCountLimit = 1000
	outputCountTime  = 2 * time.Second
)

// outputReadBatch is how many entries of a folder are read at a time, and
// outputWaitingFolders how many subfolders can wait for their turn, so that a
// folder with millions of either does not fill the memory.
const outputReadBatch = 256

var outputWaitingFolders = 10_000

// countedOutput counts the files in the folder of the step alone. nil means not
// counted: the step has no such folder, or it is not on this machine.
func (e *engine) countedOutput(s *settings, j job) *outputFiles {
	folder := e.pinnedFolder(j)
	if folder.check() != nil || folder.told.Machine != "" || throughSSH(s) {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), outputCountTime)
	defer cancel()
	return countOutputFiles(ctx, folder.told.Dir, outputCountLimit)
}

// pinnedFolder is the folder of the step alone as run.json has it now.
func (e *engine) pinnedFolder(j job) stepFolder {
	e.mu.Lock()
	defer e.mu.Unlock()
	r := e.getRun(j.run)
	if r == nil || r.getStep(j.step) == nil {
		return stepFolder{}
	}
	p := r.getStep(j.step)
	return stepFolder{id: p.OutputID, pinned: true, told: p.Told}
}

// countOutputFiles counts the regular files in dir and its subfolders, up to
// limit and no longer than ctx. It gives what it has when the time is over, and
// nil when that is nothing or dir cannot be read. Its key in folderChecks is not
// that of the looks: what a harness left in dir can hang, and must not make the
// folder above look dead to the other steps.
func countOutputFiles(ctx context.Context, dir string, limit int) *outputFiles {
	c := &outputCount{limit: limit, folders: []string{dir}}
	err := folderChecks.answer(ctx, "count "+filepath.Dir(dir), func() error { return c.run(ctx, dir) })
	// After an error the count can still go on, so only found may be read then.
	found := int(c.found.Load())
	switch {
	case err == nil:
		return &outputFiles{Count: found, More: c.more}
	case found > 0:
		return &outputFiles{Count: found, More: true}
	}
	return nil
}

// outputCount is one count. folders are those that are still to be read.
type outputCount struct {
	limit   int
	found   syncatomic.Int64
	more    bool
	full    bool // the limit is reached, and there is one more file
	folders []string
}

func (c *outputCount) run(ctx context.Context, top string) error {
	for len(c.folders) > 0 && !c.full {
		last := len(c.folders) - 1
		folder := c.folders[last]
		c.folders = c.folders[:last]
		err := c.read(ctx, folder)
		switch {
		case err == nil || errors.Is(err, fs.ErrNotExist): // the harness made none, or removed it
		case folder == top || ctx.Err() != nil:
			return err
		default:
			c.more = true
		}
	}
	return nil
}

// read counts the files of one folder. It opens no link: O_NOFOLLOW covers the
// folder itself, and the kind of an entry is that of the link.
func (c *outputCount) read(ctx context.Context, folder string) error {
	f, err := os.OpenFile(folder, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_DIRECTORY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	for {
		entries, err := f.ReadDir(outputReadBatch)
		for _, entry := range entries {
			if c.add(folder, entry); c.full {
				return nil
			}
		}
		switch {
		case err == io.EOF:
			return nil
		case err != nil:
			return err
		case ctx.Err() != nil:
			return ctx.Err()
		}
	}
}

func (c *outputCount) add(folder string, entry fs.DirEntry) {
	switch {
	case entry.IsDir() && len(c.folders) >= outputWaitingFolders:
		c.more = true
	case entry.IsDir():
		c.folders = append(c.folders, filepath.Join(folder, entry.Name()))
	case !entry.Type().IsRegular():
	case int(c.found.Load()) >= c.limit:
		c.more, c.full = true, true
	default:
		c.found.Add(1)
	}
}
