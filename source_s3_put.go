package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"path/filepath"
	"strings"
)

// putNew creates an object and never replaces one. The mark tells our object
// from one of another request, since the answer to a write can get lost: the
// next try then finds an object, and that may be ours.
func (s *s3Source) putNew(ctx context.Context, key string, body []byte, contentType, mark string) error {
	_, err := s.client.Put(ctx, key, body, s3PutOptions{IfNoneMatch: true, ContentType: contentType, Mark: mark})
	if s3Status(err) != http.StatusPreconditionFailed {
		return err
	}
	object, err := s.client.Head(ctx, key)
	if err != nil && s3Status(err) != http.StatusNotFound {
		return err
	}
	if err == nil && object.Mark == mark {
		return nil
	}
	return &fs.PathError{Op: "put", Path: strings.TrimPrefix(key, s.inbox), Err: fs.ErrExist}
}

// removeMarked removes those of the keys that the request with this mark made.
func (s *s3Source) removeMarked(ctx context.Context, keys []string, mark string) error {
	var problems []error
	for _, key := range keys {
		object, err := s.client.Head(ctx, key)
		if err == nil && object.Mark == mark {
			err = s.client.Delete(ctx, key, object.ETag)
		}
		if status := s3Status(err); err != nil && status != http.StatusNotFound && status != http.StatusPreconditionFailed {
			problems = append(problems, err)
		}
	}
	return errors.Join(problems...)
}

// putNewPrompt puts a prompt with the files of a local folder. The files go
// first, since a prompt that is there can be taken. Another NightAgent may do
// the same with the same name: each file and the prompt are only created, never
// replaced, and a request that loses removes only what it made.
func (s *s3Source) putNewPrompt(ctx context.Context, name string, raw []byte, dir string, items []fileItem, limit int64) error {
	mark, err := randomSourceID()
	if err != nil {
		return err
	}
	taken := &fs.PathError{Op: "put", Path: name, Err: fs.ErrExist}
	if _, err = s.client.Head(ctx, s.inbox+name); err == nil {
		return taken
	} else if s3Status(err) != http.StatusNotFound {
		return err
	}
	var keys []string
	undo := func(cause error) error {
		// The time of the request may be over.
		back, cancel := sourceTimeout(context.WithoutCancel(ctx), s.config.Timeout)
		defer cancel()
		return errors.Join(cause, s.removeMarked(back, keys, mark))
	}
	for _, item := range items {
		body, err := readStagedFile(dir, item.Path, limit)
		if err != nil {
			return undo(err)
		}
		key := s.filesPrefix(name) + item.Path
		keys = append(keys, key)
		if err = s.putNew(ctx, key, body, "", mark); err != nil {
			return undo(err)
		}
	}
	// Another request can have put files with other names, which none of the
	// conditions sees. Neither prompt may get the files of both.
	present, err := s.client.List(ctx, s.filesPrefix(name), "")
	if err != nil {
		return undo(err)
	}
	if len(present) != len(keys) {
		return undo(taken)
	}
	err = s.putNew(ctx, s.inbox+name, raw, "text/markdown; charset=utf-8", mark)
	if err == nil || errors.Is(err, fs.ErrExist) {
		if err != nil {
			err = undo(err)
		}
		return err
	}
	// The prompt may be there although no answer came. It must keep its files.
	back, cancel := sourceTimeout(context.WithoutCancel(ctx), s.config.Timeout)
	defer cancel()
	object, headErr := s.client.Head(back, s.inbox+name)
	switch {
	case headErr == nil && object.Mark == mark:
		return nil
	case headErr != nil && s3Status(headErr) != http.StatusNotFound:
		return errors.Join(err, fmt.Errorf("the files of %s stay, because it is not known whether the prompt was written: %w", name, headErr))
	}
	return undo(err)
}

func readStagedFile(dir, rel string, limit int64) ([]byte, error) {
	path, err := filesResolve(dir, rel)
	if err != nil {
		return nil, err
	}
	file, _, err := openRegular(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	body, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err == nil && int64(len(body)) > limit {
		err = &filesError{Why: "too_large", Path: rel, Limit: limit}
	}
	return body, err
}

// MoveFiles copies the files and then removes the originals, each only when it
// is still the one that was copied. When that fails, the originals are put back
// and only the copies made here are removed.
func (s *s3Source) MoveFiles(ctx context.Context, from, to string) error {
	mark, err := randomSourceID()
	if err != nil {
		return err
	}
	copied, copies, err := s.copyFilesTo(ctx, from, to, mark)
	if err != nil {
		return s.undoMove(ctx, nil, copies, mark, err)
	}
	for i, object := range copied {
		if err := s.client.Delete(ctx, object.Key, object.ETag); err != nil && s3Status(err) != http.StatusNotFound {
			return s.undoMove(ctx, copied[:i+1], copies, mark, err)
		}
	}
	return nil
}

// copyFilesTo copies the files of a prompt to another name that has none. It
// gives the objects that were copied and the keys of the copies, which may not
// all be there after an error.
func (s *s3Source) copyFilesTo(ctx context.Context, from, to, mark string) (copied []s3Object, copies []string, err error) {
	existing, err := s.fileObjects(ctx, to, filesLimits{})
	if err != nil {
		return nil, nil, err
	}
	taken := &fs.PathError{Op: "move", Path: filesFolder(to), Err: fs.ErrExist}
	if len(existing) != 0 {
		return nil, nil, taken
	}
	objects, err := s.fileObjects(ctx, from, s.limits)
	if err != nil {
		return nil, nil, err
	}
	for _, object := range objects {
		body, current, err := s.client.Get(ctx, object.Key, object.Size)
		if err == nil {
			key := s.filesPrefix(to) + strings.TrimPrefix(object.Key, s.filesPrefix(from))
			copies, copied = append(copies, key), append(copied, current)
			err = s.putNew(ctx, key, body, "", mark)
		}
		if err != nil {
			return copied, copies, err
		}
	}
	if len(copies) > 0 {
		present, err := s.client.List(ctx, s.filesPrefix(to), "")
		if err != nil {
			return copied, copies, err
		}
		if len(present) != len(copies) { // Another request puts files there as well.
			return copied, copies, taken
		}
	}
	return copied, copies, nil
}

// undoMove puts the originals back that are gone, then removes the copies. The
// copies stay when an original cannot be put back.
func (s *s3Source) undoMove(ctx context.Context, originals []s3Object, copies []string, mark string, cause error) error {
	back, cancel := sourceTimeout(context.WithoutCancel(ctx), s.config.Timeout)
	defer cancel()
	for i, original := range originals {
		_, err := s.client.Head(back, original.Key)
		if err == nil {
			continue
		}
		var body []byte
		if s3Status(err) == http.StatusNotFound {
			body, _, err = s.client.Get(back, copies[i], original.Size)
		}
		if err == nil {
			err = s.putNew(back, original.Key, body, "", mark)
		}
		if err != nil {
			return errors.Join(cause, fmt.Errorf("put back %s: %w", filepath.Base(original.Key), err))
		}
	}
	return errors.Join(cause, s.removeMarked(back, copies, mark))
}
