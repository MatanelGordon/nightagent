package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	s3MaxPromptBytes = 8 << 20
	s3MaxOutputBytes = int64(5) << 30
)

var s3BucketPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$`)

func init() {
	registerSourceKind(sourceKind{
		Name: "s3", Label: "S3-compatible storage", Remote: true,
		Fields: []sourceField{
			{Key: "endpoint", Label: "Endpoint", Help: "S3 endpoint; empty uses AWS", Type: "url", Default: ""},
			{Key: "region", Label: "Region", Help: "Signing region", Type: "text", Required: true, Default: "us-east-1"},
			{Key: "bucket", Label: "Bucket", Help: "S3 bucket", Type: "text", Required: true, Default: ""},
			{Key: "addressing", Label: "Addressing", Help: "Bucket addressing style", Type: "choice", Choices: []string{"auto", "path", "virtual"}, Default: "auto"},
			{Key: "prefix", Label: "Prefix", Help: "Root key prefix", Type: "text", Default: ""},
			{Key: "inbox", Label: "Inbox", Help: "Prompt key prefix", Type: "text", Default: "inbox/"},
			{Key: "outputs", Label: "Outputs", Help: "Published output prefix; empty disables copies", Type: "text", Default: "outputs/"},
			{Key: "access_key_id", Label: "Access key ID", Help: "S3 access key", Type: "text", Default: ""},
			{Key: "secret_access_key", Label: "Secret access key", Help: "S3 secret key", Type: "text", Secret: true, Default: ""},
			{Key: "session_token", Label: "Session token", Help: "Temporary credential token", Type: "text", Secret: true, Default: ""},
			{Key: "ca_file", Label: "CA file", Help: "Additional PEM certificate authorities", Type: "path", Default: ""},
			{Key: "refresh_interval", Label: "Refresh interval", Help: "Waiting-list cache duration", Type: "duration", Default: "1m"},
		},
		Check: checkS3Source,
		Open:  openS3Source,
	})
}

type s3Source struct {
	config sourceConfig
	s      *settings
	client *s3Client
	limits filesLimits
	root   string
	inbox  string
	output string

	mu      sync.RWMutex
	held    map[string]bool
	folders map[string]bool
}

func checkS3Source(config sourceConfig, _ *settings) error {
	endpoint := fieldText(config.Fields["endpoint"])
	region := fieldText(config.Fields["region"])
	if region == "" {
		return fmt.Errorf("sources.%s.region is required", config.ID)
	}
	if endpoint != "" {
		parsed, err := url.Parse(endpoint)
		if err != nil || parsed.Host == "" || parsed.Scheme != "http" && parsed.Scheme != "https" || parsed.Path != "" || parsed.RawQuery != "" || parsed.Fragment != "" || parsed.User != nil {
			return fmt.Errorf("sources.%s.endpoint must be an http or https URL without a path, query, fragment or user information", config.ID)
		}
	}
	bucket := fieldText(config.Fields["bucket"])
	if !s3BucketPattern.MatchString(bucket) || strings.Contains(bucket, "..") || net.ParseIP(bucket) != nil {
		return fmt.Errorf("sources.%s.bucket is not a valid S3 bucket name", config.ID)
	}
	for _, key := range []string{"prefix", "inbox", "outputs"} {
		value := fieldText(config.Fields[key])
		if key == "inbox" && value == "" {
			return fmt.Errorf("sources.%s.inbox is required", config.ID)
		}
		if value == "" {
			continue
		}
		normalized, err := normalizeS3Prefix(value)
		if err != nil {
			return fmt.Errorf("sources.%s.%s %w", config.ID, key, err)
		}
		config.Fields[key] = normalized
	}
	inbox := fieldText(config.Fields["prefix"]) + fieldText(config.Fields["inbox"])
	outputs := fieldText(config.Fields["prefix"]) + fieldText(config.Fields["outputs"])
	if fieldText(config.Fields["outputs"]) != "" && (strings.HasPrefix(inbox, outputs) || strings.HasPrefix(outputs, inbox)) {
		return fmt.Errorf("sources.%s.outputs must be separate from sources.%s.inbox", config.ID, config.ID)
	}
	access := fieldText(config.Fields["access_key_id"])
	secret := fieldText(config.Fields["secret_access_key"])
	if (access == "") != (secret == "") {
		return fmt.Errorf("sources.%s.access_key_id and secret_access_key must both be set", config.ID)
	}
	if access == "" && !config.ReadOnly {
		return fmt.Errorf("sources.%s anonymous access requires read_only", config.ID)
	}
	refresh, ok := config.Fields["refresh_interval"].(time.Duration)
	if !ok || refresh < 10*time.Second || refresh > time.Hour {
		return fmt.Errorf("sources.%s.refresh_interval must be from 10s to 1h", config.ID)
	}
	return nil
}

func normalizeS3Prefix(value string) (string, error) {
	if strings.HasPrefix(value, "/") || strings.Contains(value, "\\") {
		return "", errors.New("must be a relative prefix without .. segments")
	}
	parts := strings.Split(strings.TrimSuffix(value, "/"), "/")
	for _, part := range parts {
		if part == "" || part == "." || part == ".." {
			return "", errors.New("must be a relative prefix without .. or empty segments")
		}
	}
	return strings.TrimSuffix(value, "/") + "/", nil
}

func openS3Source(config sourceConfig, env sourceEnv) (source, error) {
	if err := checkS3Source(config, env.Settings); err != nil {
		return nil, err
	}
	endpoint := fieldText(config.Fields["endpoint"])
	region := fieldText(config.Fields["region"])
	if endpoint == "" {
		endpoint = "https://s3." + region + ".amazonaws.com"
	}
	client, err := newS3Client(s3ClientOptions{
		Endpoint: endpoint, Region: region, Bucket: fieldText(config.Fields["bucket"]), Addressing: fieldText(config.Fields["addressing"]),
		CAFile: fieldText(config.Fields["ca_file"]), Credentials: s3Credentials{
			AccessKeyID: fieldText(config.Fields["access_key_id"]), SecretAccessKey: fieldText(config.Fields["secret_access_key"]), SessionToken: fieldText(config.Fields["session_token"]),
		},
	})
	if err != nil {
		return nil, err
	}
	root := fieldText(config.Fields["prefix"])
	limits := filesLimits{}
	if env.Settings != nil {
		limits = limitsOf(env.Settings)
	}
	return &s3Source{
		config: config, s: env.Settings, client: client, limits: limits, root: root,
		inbox: root + fieldText(config.Fields["inbox"]), output: root + fieldText(config.Fields["outputs"]),
		held: map[string]bool{}, folders: map[string]bool{},
	}, nil
}

func (s *s3Source) Config() sourceConfig { return s.config }

func (s *s3Source) List(ctx context.Context) ([]sourceEntry, error) {
	objects, prefixes, err := s.client.listDetailed(ctx, s.inbox, "/")
	if err != nil {
		return nil, err
	}
	s.mu.RLock()
	held := make(map[string]bool, len(s.held))
	for key, value := range s.held {
		held[key] = value
	}
	s.mu.RUnlock()
	entries := make([]sourceEntry, 0, len(objects))
	for _, object := range objects {
		name := strings.TrimPrefix(object.Key, s.inbox)
		if !safeName(name) || name == object.Key {
			continue
		}
		entries = append(entries, sourceEntry{Name: name, Version: object.ETag, Size: object.Size, Changed: object.Changed, Held: held[s.claimID(name, object.ETag)]})
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name < entries[j].Name })
	folders := map[string]bool{}
	for _, prefix := range prefixes {
		rel := strings.TrimSuffix(strings.TrimPrefix(prefix, s.inbox), "/")
		if rel != prefix {
			folders[rel] = true
		}
	}
	s.mu.Lock()
	s.folders = folders
	s.mu.Unlock()
	return entries, nil
}

func (s *s3Source) Read(ctx context.Context, entry sourceEntry) ([]byte, sourceEntry, error) {
	if !safeName(entry.Name) {
		return nil, sourceEntry{}, wrongInput{fmt.Errorf("%q is not a source file name", entry.Name)}
	}
	body, object, err := s.client.Get(ctx, s.inbox+entry.Name, s3MaxPromptBytes)
	if s3Status(err) == http.StatusNotFound {
		return nil, sourceEntry{}, fmt.Errorf("%w: %s", errPromptGone, entry.Name)
	}
	if err != nil {
		return nil, sourceEntry{}, err
	}
	current := sourceEntry{Name: entry.Name, Version: object.ETag, Digest: digest(body), Size: object.Size, Changed: object.Changed}
	return body, current, nil
}

func (s *s3Source) Put(ctx context.Context, name string, raw []byte, replace bool) error {
	if !safeName(name) {
		return wrongInput{fmt.Errorf("%q is not a source file name", name)}
	}
	key := s.inbox + name
	if !replace {
		if _, err := s.client.Head(ctx, key); err == nil {
			return &fs.PathError{Op: "put", Path: name, Err: fs.ErrExist}
		} else if s3Status(err) != http.StatusNotFound {
			return err
		}
	}
	_, err := s.client.Put(ctx, key, raw, s3PutOptions{IfNoneMatch: !replace, ContentType: "text/markdown; charset=utf-8"})
	if !replace && s3Status(err) == http.StatusPreconditionFailed {
		return &fs.PathError{Op: "put", Path: name, Err: fs.ErrExist}
	}
	return err
}

func (s *s3Source) Remove(ctx context.Context, name string) error {
	if !safeName(name) {
		return wrongInput{fmt.Errorf("%q is not a source file name", name)}
	}
	key := s.inbox + name
	object, err := s.client.Head(ctx, key)
	if s3Status(err) == http.StatusNotFound {
		return fmt.Errorf("%w: %s", errPromptGone, name)
	}
	if err != nil {
		return err
	}
	return s.client.Delete(ctx, key, object.ETag)
}

func (s *s3Source) Publish(ctx context.Context, output outputSet) error {
	if s.output == "" {
		return nil
	}
	wanted := map[string]bool{}
	var result error
	for _, item := range output.Files {
		rel := path.Clean(item.Rel)
		if rel == "." || rel == ".." || strings.HasPrefix(rel, "../") || strings.HasPrefix(rel, "/") {
			result = errors.Join(result, fmt.Errorf("invalid output path %q", item.Rel))
			continue
		}
		key := s.output + rel
		wanted[key] = true
		file, err := os.Open(item.Path)
		if err != nil {
			result = errors.Join(result, err)
			continue
		}
		info, err := file.Stat()
		if err == nil && (!info.Mode().IsRegular() || info.Size() > s3MaxOutputBytes) {
			err = fmt.Errorf("%s is not a regular file of at most 5 GiB", item.Rel)
		}
		hash := sha256.New()
		if err == nil {
			_, err = io.Copy(hash, file)
		}
		if err == nil {
			contentType := mime.TypeByExtension(path.Ext(rel))
			if contentType == "" {
				contentType = "application/octet-stream"
			}
			_, err = s.client.PutReader(ctx, key, file, info.Size(), hex.EncodeToString(hash.Sum(nil)), contentType)
		}
		result = errors.Join(result, err, file.Close())
	}
	if output.Folder != "" {
		remote, err := s.client.List(ctx, s.output+strings.TrimPrefix(output.Folder, "/"), "")
		if err != nil {
			result = errors.Join(result, err)
		} else {
			for _, object := range remote {
				if !wanted[object.Key] {
					result = errors.Join(result, s.client.Delete(ctx, object.Key, ""))
				}
			}
		}
	}
	return result
}

func (s *s3Source) Check(ctx context.Context) sourceHealth {
	started := time.Now()
	objects, err := s.client.List(ctx, s.inbox, "/")
	detail := oneLine(fieldText(err))
	checks := []sourceCheck{
		{Name: "reach", OK: err == nil, Detail: detail, LatencyMS: time.Since(started).Milliseconds()},
		{Name: "list", OK: err == nil, Detail: detail, LatencyMS: time.Since(started).Milliseconds()},
	}
	if err == nil && len(objects) > 0 {
		_, _, readErr := s.client.Get(ctx, objects[0].Key, s3MaxPromptBytes)
		checks = append(checks, sourceCheck{Name: "read", OK: readErr == nil, Detail: oneLine(fieldText(readErr))})
	}
	warnings := []string{}
	if s.client.endpoint.Scheme == "http" && !localS3Host(s.client.endpoint.Hostname()) {
		warnings = append(warnings, "plain HTTP sends S3 credentials and data without encryption")
	}
	if err == nil && !s.config.ReadOnly {
		probe := s.root + ".nightagent/probe/check"
		_, writeErr := s.client.Put(ctx, probe, []byte("nightagent"), s3PutOptions{IfNoneMatch: true})
		checks = append(checks, sourceCheck{Name: "write", OK: writeErr == nil, Detail: oneLine(fieldText(writeErr))})
		if writeErr == nil {
			_, secondErr := s.client.Put(ctx, probe, []byte("nightagent"), s3PutOptions{IfNoneMatch: true})
			conditional := s3Status(secondErr) == http.StatusPreconditionFailed
			if secondErr == nil {
				warnings = append(warnings, "conditional writes are not supported: one NightAgent only")
			}
			checks = append(checks, sourceCheck{Name: "conditional_write", OK: conditional || secondErr == nil, Detail: oneLine(fieldText(secondErr))})
		}
		_ = s.client.Delete(ctx, probe, "")
		if s.output != "" {
			outputProbe := s.output + ".nightagent-check"
			_, outputErr := s.client.Put(ctx, outputProbe, []byte("nightagent"), s3PutOptions{})
			if outputErr == nil {
				outputErr = s.client.Delete(ctx, outputProbe, "")
			}
			checks = append(checks, sourceCheck{Name: "outputs", OK: outputErr == nil, Detail: oneLine(fieldText(outputErr))})
		}
	}
	ok := true
	for _, check := range checks {
		ok = ok && check.OK
	}
	return sourceHealth{OK: ok, Checks: checks, Warnings: warnings}
}

func localS3Host(host string) bool {
	return strings.EqualFold(host, "localhost") || net.ParseIP(host) != nil && net.ParseIP(host).IsLoopback()
}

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
	objects, err := s.fileObjects(ctx, name, limits)
	if err != nil || len(objects) == 0 {
		return nil, err
	}
	if err := os.Mkdir(to, 0750); err != nil {
		return nil, err
	}
	keep := false
	defer func() {
		if !keep {
			_ = os.RemoveAll(to)
		}
	}()
	manifest := &filesManifest{}
	hash := sha256.New()
	for _, object := range objects {
		rel := strings.TrimPrefix(object.Key, s.filesPrefix(name))
		body, _, err := s.client.Get(ctx, object.Key, object.Size)
		if err != nil {
			return nil, err
		}
		target := filepath.Join(to, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(target), 0750); err != nil {
			return nil, err
		}
		if err := os.WriteFile(target, body, 0640); err != nil {
			return nil, err
		}
		_, _ = fmt.Fprintf(hash, "%s\t%d\t%s\n", rel, len(body), digest(body))
		manifest.Count++
		manifest.Bytes += int64(len(body))
	}
	manifest.Digest = hex.EncodeToString(hash.Sum(nil))
	keep = true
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

func (s *s3Source) MoveFiles(ctx context.Context, from, to string) error {
	existing, err := s.fileObjects(ctx, to, filesLimits{})
	if err != nil {
		return err
	}
	if len(existing) != 0 {
		return &fs.PathError{Op: "move", Path: filesFolder(to), Err: fs.ErrExist}
	}
	objects, err := s.fileObjects(ctx, from, s.limits)
	if err != nil {
		return err
	}
	for _, object := range objects {
		rel := strings.TrimPrefix(object.Key, s.filesPrefix(from))
		body, _, err := s.client.Get(ctx, object.Key, object.Size)
		if err == nil {
			_, err = s.client.Put(ctx, s.filesPrefix(to)+rel, body, s3PutOptions{IfNoneMatch: true})
		}
		if err != nil {
			return err
		}
	}
	for _, object := range objects {
		if err := s.client.Delete(ctx, object.Key, ""); err != nil {
			return err
		}
	}
	return nil
}
