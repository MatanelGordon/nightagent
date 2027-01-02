package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

func (s *s3Source) filesPrefix(name string) string { return s.inbox + filesFolder(name) + "/" }

func (s *s3Source) HasFiles(name string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return safeName(name) && s.folders[filesFolder(name)]
}

func (s *s3Source) ListFiles(ctx context.Context, name string) ([]fileItem, error) {
	objects, err := s.fileObjects(ctx, name, s.limits)
	if err != nil {
		return nil, err
	}
	items := make([]fileItem, len(objects))
	for i, object := range objects {
		items[i] = fileItem{Path: strings.TrimPrefix(object.Key, s.filesPrefix(name)), Bytes: object.Size}
	}
	return items, nil
}

func (s *s3Source) fileObjects(ctx context.Context, name string, limits filesLimits) ([]s3Object, error) {
	if !safeName(name) {
		return nil, wrongInput{fmt.Errorf("%q is not a source file name", name)}
	}
	maxObjects := 0
	if limits.MaxCount > 0 {
		maxObjects = limits.MaxCount + 1
	}
	objects, _, err := s.client.listDetailedMax(ctx, s.filesPrefix(name), "", maxObjects)
	if err != nil {
		return nil, err
	}
	var bytes int64
	for i, object := range objects {
		rel := strings.TrimPrefix(object.Key, s.filesPrefix(name))
		if issue := checkFilesName(rel); issue != nil {
			return nil, issue
		}
		if limits.MaxCount > 0 && i >= limits.MaxCount {
			return nil, &filesError{Why: "too_many", Path: rel, Limit: int64(limits.MaxCount)}
		}
		if limits.MaxBytes > 0 && object.Size > limits.MaxBytes-bytes {
			return nil, &filesError{Why: "too_large", Path: rel, Limit: limits.MaxBytes}
		}
		bytes += object.Size
	}
	return objects, nil
}

func (s *s3Source) CopyFiles(ctx context.Context, name, to string, limits filesLimits) (*filesManifest, error) {
	made := false
	manifest, err := s.readFiles(ctx, name, limits, func(rel string, body []byte) error {
		if !made {
			if err := os.Mkdir(to, 0750); err != nil {
				return err
			}
			made = true
		}
		target := filepath.Join(to, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(target), 0750); err != nil {
			return err
		}
		return os.WriteFile(target, body, 0640)
	})
	if err != nil && made {
		err = errors.Join(err, os.RemoveAll(to))
	}
	return manifest, err
}

// readFiles gives each file of a prompt to visit, and then their manifest, with
// the objects that were read. The manifest is nil when there are no files.
func (s *s3Source) readFiles(ctx context.Context, name string, limits filesLimits, visit func(rel string, body []byte) error) (*filesManifest, error) {
	objects, err := s.fileObjects(ctx, name, limits)
	if err != nil || len(objects) == 0 {
		return nil, err
	}
	manifest := &filesManifest{}
	hash := sha256.New()
	for _, object := range objects {
		rel := strings.TrimPrefix(object.Key, s.filesPrefix(name))
		body, current, err := s.client.Get(ctx, object.Key, object.Size)
		if err == nil {
			err = visit(rel, body)
		}
		if err != nil {
			return nil, err
		}
		_, _ = fmt.Fprintf(hash, "%s\t%d\t%s\n", rel, len(body), digest(body))
		manifest.Count++
		manifest.Bytes += int64(len(body))
		manifest.objects = append(manifest.objects, current)
	}
	manifest.Digest = hex.EncodeToString(hash.Sum(nil))
	return manifest, nil
}

func (s *s3Source) PutFile(ctx context.Context, name, rel string, reader io.Reader, max int64) error {
	if !safeName(name) {
		return wrongInput{fmt.Errorf("%q is not a source file name", name)}
	}
	if issue := checkFilesName(rel); issue != nil {
		return issue
	}
	body, err := io.ReadAll(io.LimitReader(reader, max+1))
	if err != nil {
		return err
	}
	if int64(len(body)) > max {
		return &filesError{Why: "too_large", Path: rel, Limit: max}
	}
	_, err = s.client.Put(ctx, s.filesPrefix(name)+rel, body, s3PutOptions{})
	return err
}

func (s *s3Source) RemoveFiles(ctx context.Context, name, rel string) error {
	if rel != "" {
		if issue := checkFilesName(rel); issue != nil {
			return issue
		}
		err := s.client.Delete(ctx, s.filesPrefix(name)+rel, "")
		if s3Status(err) == http.StatusNotFound {
			return fs.ErrNotExist
		}
		return err
	}
	return s.removeFiles(ctx, name)
}

func (s *s3Source) removeFiles(ctx context.Context, name string) error {
	objects, err := s.fileObjects(ctx, name, filesLimits{})
	if err != nil {
		return err
	}
	for _, object := range objects {
		if err := s.client.Delete(ctx, object.Key, ""); err != nil && s3Status(err) != http.StatusNotFound {
			return err
		}
	}
	return nil
}
