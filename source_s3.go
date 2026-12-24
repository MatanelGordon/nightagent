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
	"regexp"
	"sort"
	"strings"
	"sync"
	"syscall"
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
			{Key: "endpoint", Label: "Endpoint", Help: "The web address of the storage, without a path. Leave it empty for AWS.", Type: "url", Default: ""},
			{Key: "region", Label: "Region", Help: "The region of the bucket. Use auto for Cloudflare R2.", Type: "text", Required: true, Default: "us-east-1"},
			{Key: "bucket", Label: "Bucket", Help: "The name of the bucket, without a path.", Type: "text", Required: true, Default: ""},
			{Key: "addressing", Label: "Addressing", Help: "How requests name the bucket. Keep auto unless your storage needs path or virtual.", Type: "choice", Choices: []string{"auto", "path", "virtual"}, Default: "auto"},
			{Key: "prefix", Label: "Prefix", Help: "The path in the bucket that belongs to this source, such as team-a/. Leave it empty for the whole bucket.", Type: "text", Default: ""},
			{Key: "inbox", Label: "Inbox", Help: "The path below the prefix where the prompts are.", Type: "text", Default: "inbox/"},
			{Key: "outputs", Label: "Outputs", Help: "The path below the prefix for copies of the answers. Leave it empty to copy nothing.", Type: "text", Default: "outputs/"},
			{Key: "access_key_id", Label: "Access key ID", Help: "The ID of the access key. Leave it and the secret empty only for a public, read-only source.", Type: "text", Default: ""},
			{Key: "secret_access_key", Label: "Secret access key", Help: "The secret that belongs to the access key ID.", Type: "text", Secret: true, Default: ""},
			{Key: "session_token", Label: "Session token", Help: "The token that came with a temporary key. Leave it empty for a normal key.", Type: "text", Secret: true, Default: ""},
			{Key: "ca_file", Label: "CA file", Help: "The full path of a PEM file on the NightAgent machine with certificate authorities to trust as well as the usual ones.", Type: "path", Default: ""},
			{Key: "refresh_interval", Label: "Refresh interval", Help: "How long the list of waiting prompts is kept before it is read again, from 10s to 1h.", Type: "duration", Default: "1m"},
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
	held    map[string]string // the objects that are held, with who holds each unless this instance does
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
		held: map[string]string{}, folders: map[string]bool{},
	}, nil
}

func (s *s3Source) Config() sourceConfig { return s.config }

func (s *s3Source) List(ctx context.Context) ([]sourceEntry, error) {
	objects, prefixes, err := s.client.listDetailed(ctx, s.inbox, "/")
	if err != nil {
		return nil, err
	}
	s.mu.RLock()
	held := make(map[string]string, len(s.held))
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
		by, isHeld := held[s.claimID(name, object.ETag, object.Changed)]
		entries = append(entries, sourceEntry{Name: name, Version: object.ETag, Size: object.Size, Changed: object.Changed, Held: isHeld, HeldBy: by})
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
	const contentType = "text/markdown; charset=utf-8"
	if !replace {
		mark, err := randomSourceID()
		if err != nil {
			return err
		}
		return s.putNew(ctx, key, raw, contentType, mark)
	}
	_, err := s.client.Put(ctx, key, raw, s3PutOptions{ContentType: contentType})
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
	if !s.publishes() {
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
		file, info, err := openRegular(item.Path)
		if err != nil {
			result = errors.Join(result, err)
			continue
		}
		if info.Size() > s3MaxOutputBytes {
			err = fmt.Errorf("%s is larger than 5 GiB", item.Rel)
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

// openRegular opens a file that must be a regular one, and the same that is
// there under this name. A link that takes its place meanwhile is not followed.
func openRegular(path string) (*os.File, os.FileInfo, error) {
	before, err := os.Lstat(path)
	if err != nil {
		return nil, nil, err
	}
	if !before.Mode().IsRegular() {
		return nil, nil, fmt.Errorf("not a regular file: %s", path)
	}
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, err
	}
	after, err := file.Stat()
	if err == nil && (!after.Mode().IsRegular() || !os.SameFile(before, after)) {
		err = fmt.Errorf("%s changed while it was opened", path)
	}
	if err != nil {
		return nil, nil, errors.Join(err, file.Close())
	}
	return file, after, nil
}
