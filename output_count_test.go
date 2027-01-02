package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	syncatomic "sync/atomic"
	"testing"
	"time"
)

// filesIn makes this many files in a folder, and the folder.
func filesIn(t *testing.T, dir string, count int) {
	t.Helper()
	must(t, os.MkdirAll(dir, 0o755))
	for i := range count {
		write(t, filepath.Join(dir, fmt.Sprintf("%04d.txt", i)), "")
	}
}

func TestOutputReportCount(t *testing.T) {
	for name, test := range map[string]struct {
		make  func(t *testing.T, dir string)
		limit int
		want  *outputFiles
	}{
		"a folder that is not there": {func(*testing.T, string) {}, 9, &outputFiles{}},
		"an empty folder":            {func(t *testing.T, dir string) { filesIn(t, dir, 0) }, 9, &outputFiles{}},
		"files in folders": {func(t *testing.T, dir string) {
			filesIn(t, dir, 2)
			filesIn(t, filepath.Join(dir, "a", "b"), 3)
			filesIn(t, filepath.Join(dir, ".hidden"), 1)
		}, 9, &outputFiles{Count: 6}},
		"as many as the limit":   {func(t *testing.T, dir string) { filesIn(t, dir, 5) }, 5, &outputFiles{Count: 5}},
		"one more":               {func(t *testing.T, dir string) { filesIn(t, dir, 6) }, 5, &outputFiles{Count: 5, More: true}},
		"more than one reading":  {func(t *testing.T, dir string) { filesIn(t, dir, 2*outputReadBatch+1) }, 1000, &outputFiles{Count: 2*outputReadBatch + 1}},
		"links are not followed": {linkedFiles, 9, &outputFiles{Count: 1}},
		"a link itself": {func(t *testing.T, dir string) {
			elsewhere := t.TempDir()
			filesIn(t, elsewhere, 2)
			linkOrSkip(t, elsewhere, dir)
		}, 9, nil},
		"a file": {func(t *testing.T, dir string) { write(t, dir, "") }, 9, nil},
	} {
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "own")
			test.make(t, dir)
			wantFiles(t, countOutputFiles(t.Context(), dir, test.limit), test.want)
		})
	}
	t.Run("folders that cannot be read", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root reads every folder")
		}
		dir := t.TempDir()
		closed := filepath.Join(dir, "closed")
		filesIn(t, dir, 2)
		must(t, os.Mkdir(closed, 0))
		t.Cleanup(func() { _ = os.Chmod(closed, 0o700) })
		wantFiles(t, countOutputFiles(t.Context(), dir, 9), &outputFiles{Count: 2, More: true})
		wantFiles(t, countOutputFiles(t.Context(), closed, 9), nil)
	})
	t.Run("more folders than it keeps in mind", func(t *testing.T) {
		before := outputWaitingFolders
		outputWaitingFolders = 3
		t.Cleanup(func() { outputWaitingFolders = before })
		dir := t.TempDir()
		for i := range 5 {
			filesIn(t, filepath.Join(dir, fmt.Sprint(i)), 1)
		}
		wantFiles(t, countOutputFiles(t.Context(), dir, 9), &outputFiles{Count: 3, More: true})
	})
	t.Run("the time is over in the middle", func(t *testing.T) {
		dir := t.TempDir()
		filesIn(t, dir, 2*outputReadBatch)
		wantFiles(t, countOutputFiles(endsAt(t, 2), dir, 1000), &outputFiles{Count: outputReadBatch, More: true})
	})
	t.Run("the time is over before the first file", func(t *testing.T) {
		dir := t.TempDir()
		filesIn(t, filepath.Join(dir, "a", "b"), 2)
		wantFiles(t, countOutputFiles(endsAt(t, 2), dir, 1000), nil)
	})
	t.Run("a folder that does not answer", func(t *testing.T) {
		dir := t.TempDir()
		blockedLook(t, "count "+filepath.Dir(dir))
		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
		defer cancel()
		wantFiles(t, countOutputFiles(ctx, dir, 9), nil)
		// The folder above still answers the other steps.
		if err := boundedOutputDir(t.Context(), quietSettings(t, func(c config) { c["harness"]["output_dir"] = filepath.Dir(dir) }), validateOutputDir); err != nil {
			t.Errorf("a count that hangs: %v", err)
		}
	})
}

// linkedFiles is one file beside links to a file and to a folder with files.
func linkedFiles(t *testing.T, dir string) {
	t.Helper()
	elsewhere := t.TempDir()
	filesIn(t, elsewhere, 3)
	filesIn(t, dir, 1)
	linkOrSkip(t, elsewhere, filepath.Join(dir, "folder"))
	linkOrSkip(t, filepath.Join(elsewhere, "0000.txt"), filepath.Join(dir, "file"))
}

func wantFiles(t *testing.T, got, want *outputFiles) {
	t.Helper()
	if (got == nil) != (want == nil) || got != nil && *got != *want {
		t.Errorf("counted %+v, want %+v", got, want)
	}
}

// endingContext ends when its error was asked for the nth time, so that a test
// decides where a count is cut.
type endingContext struct {
	context.Context
	left syncatomic.Int32
	end  context.CancelFunc
}

func endsAt(t *testing.T, n int32) context.Context {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	c := &endingContext{Context: ctx, end: cancel}
	c.left.Store(n)
	return c
}

func (c *endingContext) Err() error {
	if c.left.Add(-1) == 0 {
		c.end()
	}
	return c.Context.Err()
}
