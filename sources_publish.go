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
	"syscall"
	"time"
)

const (
	maxPublishing       = 2
	maxPublishBackoff   = time.Hour
	firstPublishBackoff = time.Minute
	// A copy gives up after this many failed tries in a row, or this long after
	// the first of them, whichever comes first. Time in which nothing is tried
	// (source off, service stopped) does not count: dispatchPublish moves the
	// first failure on by it. A constant failure reaches 100 tries after 3.9
	// days when each try fails at once, and 4 days first when each one takes
	// its time.
	maxPublishTries = 100
	maxPublishAge   = 4 * 24 * time.Hour
)

// publishTimeout is the time limit of one try; a test shortens it.
var publishTimeout = 15 * time.Minute

var walkPublishedOutputs = filepath.WalkDir

func (e *engine) dispatchPublish(now time.Time) {
	active := 0
	for _, state := range e.sourceStates {
		active += state.Publishing
	}
	for _, r := range e.runs {
		for _, p := range r.Steps {
			if active >= maxPublishing {
				return
			}
			if p.Publish == nil || p.Publish.State != "queued" || p.Publish.Next.After(now) {
				continue
			}
			src, ok := e.currentSources().byID[p.Source]
			if !ok {
				p.Publish.State = "skipped"
				p.Publish.Next = time.Time{}
				p.Publish.Error = errSourceGone.Error()
				if err := e.persist(r); err != nil {
					return
				}
				continue
			}
			if !src.Config().Enabled {
				continue
			}
			outputs, _ := src.Config().Fields["outputs"].(string)
			if outputs == "" {
				p.Publish.State = "skipped"
				p.Publish.Next = time.Time{}
				p.Publish.Error = "this source no longer publishes outputs"
				if err := e.persist(r); err != nil {
					return
				}
				continue
			}
			state := e.sourceStates[p.Source]
			if state.Publishing != 0 {
				continue
			}
			p.Publish.skipOverdue(now)
			p.Publish.State = "publishing"
			p.Publish.Next = time.Time{}
			state.Publishing++
			e.sourceStates[p.Source] = state
			active++
			if e.persist(r) != nil {
				state.Publishing--
				e.sourceStates[p.Source] = state
				return
			}
			e.launchPublish(src, job{run: r.ID, step: p.Name}, p.Source, p.Publish, e.s)
		}
	}
}

func (e *engine) launchPublish(src source, j job, sourceID string, publish *publishState, s *settings) {
	started := time.Now()
	e.tasks.Add(1)
	go func() {
		defer e.tasks.Done()
		ctx, cancel := context.WithTimeout(context.Background(), publishTimeout)
		defer cancel()
		finished := make(chan struct{})
		defer close(finished)
		go func() {
			select {
			case <-e.stop:
				cancel()
			case <-finished:
			}
		}()
		outputs, collectErr := collectOutputs(s, j)
		publishErr := src.Publish(ctx, outputs)
		err := errors.Join(collectErr, publishErr)
		ended := time.Now()
		// Taken before the wait for e.mu: only a stop cancels the context
		// (context.Canceled), and a try that ran out of its own time limit
		// (DeadlineExceeded) is a failure that counts, stop or not.
		cutByStop := err != nil && errors.Is(ctx.Err(), context.Canceled)

		e.mu.Lock()
		defer e.mu.Unlock()
		state := e.sourceStates[sourceID]
		if state.Publishing > 0 {
			state.Publishing--
		}
		r := e.getRun(j.run)
		if r == nil || r.getStep(j.step) == nil || r.getStep(j.step).Publish != publish || publish.State != "publishing" {
			e.sourceStates[sourceID] = state
			return
		}
		p := r.getStep(j.step)
		gaveUp := false
		tries := 0 // the failed tries of this row that the events name
		if cutByStop {
			p.Publish.State = "queued"
			p.Publish.Next = ended
		} else if err != nil {
			p.Publish.State = "queued"
			p.Publish.Tries++
			tries = p.Publish.Tries
			p.Publish.Error = err.Error()
			p.Publish.Next = ended.Add(publishBackoff(p.Publish.Tries))
			if p.Publish.First.IsZero() {
				p.Publish.First = ended
			}
			changedMeanwhile := false
			if current, ok := e.currentSources().byID[sourceID]; ok {
				if sameSourceClient(current, src) {
					state.PublishError = err.Error()
					state.PublishAt = ended
				}
				// The failure says nothing about a connection that was changed meanwhile.
				// The new connection starts a fresh row of tries, as in settleCopies.
				if changed, compareErr := sourceConnectionChanged(src.Config(), current.Config()); compareErr == nil && changed {
					p.Publish.Next = ended
					p.Publish.Tries, p.Publish.First = 0, time.Time{}
					changedMeanwhile = true
				}
			}
			// Only right after a try that failed, and the time in which nothing
			// was tried is not in First (dispatchPublish moved it on).
			if !changedMeanwhile && publishGivesUp(p.Publish, ended) {
				p.Publish.State = "failed"
				p.Publish.Next = time.Time{}
				gaveUp = true
			}
		} else if e.copyHasNewPlace(src, sourceID) {
			// The answers are at the place from before the change. They go to the new one too.
			p.Publish.State, p.Publish.Next, p.Publish.Error = "queued", ended, ""
			p.Publish.Tries, p.Publish.First = 0, time.Time{}
		} else {
			p.Publish.State = "done"
			p.Publish.Next = time.Time{}
			p.Publish.Error = ""
			p.Publish.At = ended
			if current, ok := e.currentSources().byID[sourceID]; ok && sameSourceClient(current, src) {
				state.PublishError = ""
				state.PublishAt = time.Time{}
			}
		}
		e.sourceStates[sourceID] = state
		if e.persist(r) != nil {
			return
		}
		e.updateIndex(r)
		duration := time.Since(started).Milliseconds()
		if gaveUp {
			events.emit(sourcePublishGaveUp, where{Run: j.run, Step: j.step}, fmt.Sprintf("Outputs of %s could not be copied to source %s after %s, so NightAgent stopped trying; use Copy now when the source works again", outputName(j.step, ""), sourceID, plural(tries, "try", "tries")), fields{
				"source": sourceID, "tries": tries, "first_failed_at": p.Publish.First.UTC(), "duration_ms": duration, "err": err,
			})
		} else if err != nil && !cutByStop {
			events.emit(sourcePublishFailed, where{Run: j.run, Step: j.step}, fmt.Sprintf("Outputs of %s could not be copied to source %s and will be tried again", outputName(j.step, ""), sourceID), fields{
				"source": sourceID, "retry_at": p.Publish.Next.UTC(), "tries": tries, "duration_ms": duration, "err": err,
			})
		} else if err == nil {
			events.emit(sourcePublished, where{Run: j.run, Step: j.step}, fmt.Sprintf("Outputs of %s were copied to source %s", outputName(j.step, ""), sourceID), fields{
				"source": sourceID, "files": len(outputs.Files), "duration_ms": duration,
			})
		}
		e.notify()
	}()
}

// copyHasNewPlace says whether the connection of a source that still takes answers
// changed since src made a copy.
func (e *engine) copyHasNewPlace(src source, sourceID string) bool {
	current, ok := e.currentSources().byID[sourceID]
	if !ok {
		return false
	}
	if outputs, _ := current.Config().Fields["outputs"].(string); outputs == "" {
		return false
	}
	changed, err := sourceConnectionChanged(src.Config(), current.Config())
	return err == nil && changed
}

// skipOverdue moves the first failure on by the time since the try was due, in
// which nothing was tried (the source was off, the service stopped, or the copy
// waited for another): that is not time of trying. The scheduler and Copy now
// both call it before they start a try.
func (p *publishState) skipOverdue(now time.Time) {
	if !p.First.IsZero() && !p.Next.IsZero() && now.After(p.Next) {
		p.First = p.First.Add(now.Sub(p.Next))
	}
}

// publishGivesUp says whether a copy that has just failed at now has failed
// too often, or for too long, to be tried again without the person asking.
func publishGivesUp(p *publishState, now time.Time) bool {
	return p.Tries >= maxPublishTries || (!p.First.IsZero() && now.Sub(p.First) >= maxPublishAge)
}

func publishBackoff(tries int) time.Duration {
	delay := firstPublishBackoff
	for n := 1; n < tries && delay < maxPublishBackoff; n++ {
		delay *= 2
	}
	if delay > maxPublishBackoff {
		return maxPublishBackoff
	}
	return delay
}

func collectOutputs(s *settings, j job) (outputSet, error) {
	stem := outputName(j.step, "")
	out := outputSet{Run: j.run, Step: j.step}
	var problems []error
	add := func(root, rel string) {
		path := filepath.Join(root, filepath.FromSlash(rel))
		info, err := os.Lstat(path)
		if errors.Is(err, fs.ErrNotExist) {
			return
		}
		if err != nil {
			problems = append(problems, err)
			return
		}
		if info.Mode().IsRegular() {
			out.Files = append(out.Files, outputFile{Rel: rel, Path: path})
		}
	}
	resultsRel := "results/" + j.run + "/"
	responsesRel := "responses/" + j.run + "/"
	add(s.folder("results"), j.run+"/"+stem+".md")
	add(s.folder("results"), j.run+"/"+stem+".diff")
	add(s.folder("responses"), j.run+"/"+stem+".html")

	folder := filepath.Join(s.folder("results"), j.run, stem)
	info, err := os.Lstat(folder)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		problems = append(problems, err)
	case info.IsDir() && info.Mode()&os.ModeSymlink == 0:
		folderRel := resultsRel + stem + "/"
		walkErr := walkPublishedOutputs(folder, func(path string, entry fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if path == folder || entry.IsDir() {
				return nil
			}
			current, statErr := os.Lstat(path)
			if statErr != nil {
				return statErr
			}
			if current.Mode().IsRegular() {
				rel, relErr := filepath.Rel(folder, path)
				if relErr != nil {
					return relErr
				}
				out.Files = append(out.Files, outputFile{Rel: folderRel + filepath.ToSlash(rel), Path: path})
			}
			return nil
		})
		if walkErr != nil {
			problems = append(problems, walkErr)
		} else {
			out.Folder = folderRel
		}
	}
	for i := range out.Files {
		if strings.HasPrefix(out.Files[i].Rel, j.run+"/") {
			if strings.HasSuffix(out.Files[i].Rel, ".html") {
				out.Files[i].Rel = responsesRel + strings.TrimPrefix(out.Files[i].Rel, j.run+"/")
			} else {
				out.Files[i].Rel = resultsRel + strings.TrimPrefix(out.Files[i].Rel, j.run+"/")
			}
		}
	}
	sort.Slice(out.Files, func(i, k int) bool { return out.Files[i].Rel < out.Files[k].Rel })
	return out, errors.Join(problems...)
}

func validOutputRel(rel string) bool {
	clean := filepath.ToSlash(filepath.Clean(filepath.FromSlash(rel)))
	return rel != "" && clean == strings.TrimSuffix(rel, "/") && clean != "." && clean != ".." && !strings.HasPrefix(clean, "../") && !filepath.IsAbs(filepath.FromSlash(rel))
}

func publishFolderOutputs(ctx context.Context, root string, out outputSet) error {
	info, err := os.Lstat(root)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("source outputs is not a folder: %s", root)
	}
	present := map[string]bool{}
	var problems []error
	for _, file := range out.Files {
		if err = ctx.Err(); err != nil {
			problems = append(problems, err)
			break
		}
		if !validOutputRel(file.Rel) {
			problems = append(problems, fmt.Errorf("invalid published output path %q", file.Rel))
			continue
		}
		present[file.Rel] = true
		if err = copyPublishedFile(ctx, root, file); err != nil {
			problems = append(problems, err)
		}
	}
	if out.Folder != "" {
		prefix := strings.TrimSuffix(out.Folder, "/")
		if !validOutputRel(out.Folder) {
			problems = append(problems, fmt.Errorf("invalid published output folder %q", out.Folder))
		} else if err = removeStaleOutputs(ctx, root, prefix, present); err != nil {
			problems = append(problems, err)
		}
	}
	return errors.Join(problems...)
}

func copyPublishedFile(ctx context.Context, root string, file outputFile) error {
	before, err := os.Lstat(file.Path)
	if err != nil {
		return err
	}
	if !before.Mode().IsRegular() {
		return fmt.Errorf("published output is not a regular file: %s", file.Path)
	}
	input, err := os.OpenFile(file.Path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer func() { _ = input.Close() }()
	after, err := input.Stat()
	if err != nil || !after.Mode().IsRegular() || !os.SameFile(before, after) {
		if err == nil {
			err = errors.New("published output changed while it was opened")
		}
		return err
	}
	target := filepath.Join(root, filepath.FromSlash(file.Rel))
	if err = ensureOutputParents(root, filepath.Dir(target)); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(target), ".nightagent-publish-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if err = tmp.Chmod(0640); err == nil {
		_, err = io.Copy(tmp, &contextReader{ctx: ctx, reader: input})
	}
	if err == nil {
		err = tmp.Sync()
	}
	closeErr := tmp.Close()
	if err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), target)
	}
	if err == nil {
		err = syncFolder(filepath.Dir(target))
	}
	return err
}

type contextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r *contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(p)
}

func ensureOutputParents(root, parent string) error {
	rel, err := filepath.Rel(root, parent)
	if err != nil || rel == ".." || strings.HasPrefix(filepath.ToSlash(rel), "../") {
		return errors.New("published output leaves its source root")
	}
	current := root
	for _, part := range strings.Split(filepath.ToSlash(rel), "/") {
		if part == "" || part == "." {
			continue
		}
		current = filepath.Join(current, filepath.FromSlash(part))
		info, statErr := os.Lstat(current)
		if errors.Is(statErr, fs.ErrNotExist) {
			if statErr = os.Mkdir(current, 0750); statErr != nil && !errors.Is(statErr, fs.ErrExist) {
				return statErr
			}
			info, statErr = os.Lstat(current)
		}
		if statErr != nil {
			return statErr
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("published output parent is not a folder: %s", current)
		}
	}
	return nil
}

func removeStaleOutputs(ctx context.Context, root, prefix string, present map[string]bool) error {
	target := filepath.Join(root, filepath.FromSlash(prefix))
	info, err := os.Lstat(target)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("published output folder is not a folder: %s", target)
	}
	var paths []string
	err = filepath.WalkDir(target, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if path != target {
			paths = append(paths, path)
		}
		return nil
	})
	if err != nil {
		return err
	}
	for i := len(paths) - 1; i >= 0; i-- {
		if err = ctx.Err(); err != nil {
			return err
		}
		path := paths[i]
		rel, relErr := filepath.Rel(root, path)
		if relErr != nil {
			return relErr
		}
		info, statErr := os.Lstat(path)
		if errors.Is(statErr, fs.ErrNotExist) {
			continue
		}
		if statErr != nil {
			return statErr
		}
		if info.IsDir() && info.Mode()&os.ModeSymlink == 0 {
			_ = os.Remove(path)
			continue
		}
		if !present[filepath.ToSlash(rel)] {
			if err = os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
		}
	}
	return nil
}
