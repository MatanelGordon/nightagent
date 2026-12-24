package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"time"
)

const (
	s3MaxListPages = 10
	s3MaxXMLBytes  = 2 << 20
)

var (
	errS3TooLarge = errors.New("S3 object is larger than the allowed limit")
	errS3LongList = errors.New("S3 listing is too long")
)

type s3ClientOptions struct {
	Endpoint, Region, Bucket, Addressing, CAFile string
	Credentials                                  s3Credentials
}

type s3Client struct {
	endpoint    *url.URL
	region      string
	bucket      string
	addressing  string
	credentials s3Credentials
	http        *http.Client
	now         func() time.Time
	backoff     func(time.Duration)
	wait        func(context.Context, time.Duration) error
}

// s3PutMark is metadata that says which request made an object.
const s3PutMark = "X-Amz-Meta-Nightagent-Put"

type s3Object struct {
	Key     string
	ETag    string
	Size    int64
	Changed time.Time
	Served  time.Time // the server's own time of the answer; zero without one
	Mark    string    // the s3PutMark of the object; a listing does not give it
}

type s3PutOptions struct {
	IfNoneMatch bool
	Repeat      bool // try again after a failure, for an object only we write
	ContentType string
	Mark        string
}

func newS3Client(options s3ClientOptions) (*s3Client, error) {
	endpoint, err := url.Parse(options.Endpoint)
	if err != nil || endpoint.Host == "" || endpoint.Scheme != "http" && endpoint.Scheme != "https" {
		return nil, errors.New("S3 endpoint must be an http or https URL with a host")
	}
	if endpoint.Path != "" || endpoint.RawQuery != "" || endpoint.Fragment != "" || endpoint.User != nil {
		return nil, errors.New("S3 endpoint must not contain a path, query, fragment or user information")
	}
	roots, err := x509.SystemCertPool()
	if err != nil || roots == nil {
		roots = x509.NewCertPool()
	}
	if options.CAFile != "" {
		pem, readErr := os.ReadFile(options.CAFile)
		if readErr != nil {
			return nil, fmt.Errorf("read S3 CA file: %w", readErr)
		}
		if !roots.AppendCertsFromPEM(pem) {
			return nil, errors.New("S3 CA file contains no certificates")
		}
	}
	transport := &http.Transport{
		Proxy:                 nil,
		DialContext:           (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		TLSClientConfig:       &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots},
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
	}
	return &s3Client{
		endpoint: endpoint, region: options.Region, bucket: options.Bucket, addressing: options.Addressing,
		credentials: options.Credentials,
		http:        &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		now:         time.Now, backoff: time.Sleep, wait: waitFor,
	}, nil
}

// waitFor returns after d, or with the error of ctx when that ends first.
func waitFor(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (c *s3Client) List(ctx context.Context, prefix, delimiter string) ([]s3Object, error) {
	objects, _, err := c.listDetailed(ctx, prefix, delimiter)
	return objects, err
}

func (c *s3Client) listDetailed(ctx context.Context, prefix, delimiter string) ([]s3Object, []string, error) {
	return c.listDetailedMax(ctx, prefix, delimiter, 0)
}

func (c *s3Client) listDetailedMax(ctx context.Context, prefix, delimiter string, maxObjects int) ([]s3Object, []string, error) {
	var objects []s3Object
	prefixSet := map[string]bool{}
	continuation := ""
	for page := 0; page < s3MaxListPages; page++ {
		query := url.Values{"list-type": {"2"}, "encoding-type": {"url"}, "prefix": {prefix}}
		if delimiter != "" {
			query.Set("delimiter", delimiter)
		}
		if continuation != "" {
			query.Set("continuation-token", continuation)
		}
		response, err := c.do(ctx, http.MethodGet, "", query, nil, nil, true, false)
		if err != nil {
			return nil, nil, err
		}
		var result s3ListResult
		err = decodeS3XML(response, &result)
		if err != nil {
			return nil, nil, err
		}
		for _, item := range result.Contents {
			key := item.Key
			if result.EncodingType == "url" {
				key, err = url.PathUnescape(key)
				if err != nil {
					return nil, nil, fmt.Errorf("decode S3 object key: %w", err)
				}
			}
			objects = append(objects, s3Object{Key: key, ETag: s3ETag(item.ETag), Size: item.Size, Changed: item.LastModified})
			if maxObjects > 0 && len(objects) >= maxObjects {
				return objects, nil, nil
			}
		}
		for _, item := range result.CommonPrefixes {
			value := item.Prefix
			if result.EncodingType == "url" {
				value, err = url.PathUnescape(value)
				if err != nil {
					return nil, nil, fmt.Errorf("decode S3 common prefix: %w", err)
				}
			}
			prefixSet[value] = true
		}
		if !result.IsTruncated {
			prefixes := make([]string, 0, len(prefixSet))
			for value := range prefixSet {
				prefixes = append(prefixes, value)
			}
			sort.Strings(prefixes)
			return objects, prefixes, nil
		}
		if result.NextContinuationToken == "" {
			return nil, nil, errors.New("S3 listing was truncated without a continuation token")
		}
		continuation = result.NextContinuationToken
	}
	return nil, nil, fmt.Errorf("%w: it exceeds %d pages", errS3LongList, s3MaxListPages)
}

func (c *s3Client) Get(ctx context.Context, key string, limit int64) ([]byte, s3Object, error) {
	response, err := c.do(ctx, http.MethodGet, key, nil, nil, nil, true, false)
	if err != nil {
		return nil, s3Object{}, err
	}
	defer func() { _ = response.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if err != nil {
		return nil, s3Object{}, err
	}
	if int64(len(body)) > limit {
		return nil, s3Object{}, errS3TooLarge
	}
	return body, objectFromResponse(key, response, int64(len(body))), nil
}

func (c *s3Client) Head(ctx context.Context, key string) (s3Object, error) {
	response, err := c.do(ctx, http.MethodHead, key, nil, nil, nil, true, false)
	if err != nil {
		return s3Object{}, err
	}
	defer func() { _ = response.Body.Close() }()
	return objectFromResponse(key, response, response.ContentLength), nil
}

func (c *s3Client) Put(ctx context.Context, key string, body []byte, options s3PutOptions) (s3Object, error) {
	headers := http.Header{}
	if options.IfNoneMatch {
		headers.Set("If-None-Match", "*")
	}
	if options.ContentType != "" {
		headers.Set("Content-Type", options.ContentType)
	}
	if options.Mark != "" {
		headers.Set(s3PutMark, options.Mark)
	}
	response, err := c.do(ctx, http.MethodPut, key, nil, body, headers, options.Repeat, options.IfNoneMatch)
	if err != nil {
		return s3Object{}, err
	}
	defer func() { _ = response.Body.Close() }()
	object := objectFromResponse(key, response, int64(len(body)))
	if object.ETag == "" {
		object.ETag = s3SHA256(body)
	}
	return object, nil
}

func (c *s3Client) PutReader(ctx context.Context, key string, body io.ReadSeeker, size int64, payloadHash, contentType string) (s3Object, error) {
	if _, err := body.Seek(0, io.SeekStart); err != nil {
		return s3Object{}, err
	}
	request, err := c.requestReader(ctx, http.MethodPut, key, nil, body, size, payloadHash, http.Header{"Content-Type": {contentType}})
	if err != nil {
		return s3Object{}, err
	}
	response, err := c.http.Do(request)
	if err != nil {
		return s3Object{}, fmt.Errorf("S3 request failed: %w", err)
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return s3Object{}, c.responseError(response)
	}
	defer func() { _ = response.Body.Close() }()
	return objectFromResponse(key, response, size), nil
}

func (c *s3Client) Delete(ctx context.Context, key, ifMatch string) error {
	headers := http.Header{}
	if ifMatch != "" {
		headers.Set("If-Match", s3IfMatch(ifMatch))
	}
	response, err := c.do(ctx, http.MethodDelete, key, nil, nil, headers, true, false)
	if response != nil {
		_ = response.Body.Close()
	}
	return err
}

func (c *s3Client) do(ctx context.Context, method, key string, query url.Values, body []byte, headers http.Header, retry, conditional bool) (*http.Response, error) {
	tries := 1
	if retry {
		tries = 3
	} else if conditional {
		tries = 2
	}
	var last error
	for attempt := 0; attempt < tries; attempt++ {
		request, err := c.request(ctx, method, key, query, body, headers)
		if err != nil {
			return nil, err
		}
		response, err := c.http.Do(request)
		if err == nil && response.StatusCode >= 200 && response.StatusCode < 300 {
			return response, nil
		}
		if err == nil {
			last = c.responseError(response)
		} else {
			last = fmt.Errorf("S3 request failed: %w", err)
		}
		if attempt+1 == tries || !s3Retryable(last, err != nil, conditional) {
			return nil, last
		}
		c.backoff(time.Duration(1<<attempt) * 100 * time.Millisecond)
		if err = ctx.Err(); err != nil {
			return nil, err
		}
	}
	return nil, last
}

func (c *s3Client) request(ctx context.Context, method, key string, query url.Values, body []byte, headers http.Header) (*http.Request, error) {
	return c.requestReader(ctx, method, key, query, bytes.NewReader(body), int64(len(body)), s3SHA256(body), headers)
}

func (c *s3Client) requestReader(ctx context.Context, method, key string, query url.Values, body io.Reader, size int64, payloadHash string, headers http.Header) (*http.Request, error) {
	target := *c.endpoint
	path := "/" + c.bucket
	if key != "" {
		path += "/" + key
	}
	if c.virtualHosted() {
		target.Host = c.bucket + "." + target.Host
		path = "/" + key
	}
	target.Path = path
	target.RawPath = s3EncodePath(path)
	target.RawQuery = encodeS3Query(query)
	var requestBody io.Reader
	if size > 0 {
		requestBody = io.NopCloser(body)
	}
	request, err := http.NewRequestWithContext(ctx, method, target.String(), requestBody)
	if err != nil {
		return nil, err
	}
	for name, values := range headers {
		for _, value := range values {
			request.Header.Add(name, value)
		}
	}
	request.ContentLength = size
	if c.credentials.AccessKeyID != "" {
		s3Sign(request, c.credentials, c.region, c.now(), payloadHash)
	} else {
		request.Header.Set("X-Amz-Content-Sha256", payloadHash)
	}
	return request, nil
}

func (c *s3Client) virtualHosted() bool {
	if c.addressing == "virtual" {
		return true
	}
	host := strings.ToLower(c.endpoint.Hostname())
	return c.addressing == "auto" && strings.HasSuffix(host, "amazonaws.com") && !strings.Contains(c.bucket, ".")
}

func (c *s3Client) responseError(response *http.Response) error {
	defer func() { _ = response.Body.Close() }()
	var document s3ErrorDocument
	_ = xml.NewDecoder(io.LimitReader(response.Body, 64<<10)).Decode(&document)
	if document.Message == "" {
		document.Message = http.StatusText(response.StatusCode)
	}
	for _, secret := range []string{c.credentials.AccessKeyID, c.credentials.SecretAccessKey, c.credentials.SessionToken} {
		if secret != "" {
			document.Message = strings.ReplaceAll(document.Message, secret, "[redacted]")
			document.Code = strings.ReplaceAll(document.Code, secret, "[redacted]")
		}
	}
	return &s3Error{Status: response.StatusCode, Code: document.Code, Message: document.Message, Region: response.Header.Get("X-Amz-Bucket-Region")}
}

func s3Retryable(err error, transport, conditional bool) bool {
	if transport {
		return true
	}
	value, ok := err.(*s3Error)
	if !ok {
		return false
	}
	if value.Code == "SlowDown" || value.Status >= 500 {
		return true
	}
	return conditional && value.Status == http.StatusConflict
}

func decodeS3XML(response *http.Response, target any) error {
	defer func() { _ = response.Body.Close() }()
	return xml.NewDecoder(io.LimitReader(response.Body, s3MaxXMLBytes)).Decode(target)
}

func objectFromResponse(key string, response *http.Response, size int64) s3Object {
	changed, _ := http.ParseTime(response.Header.Get("Last-Modified"))
	served, _ := http.ParseTime(response.Header.Get("Date"))
	return s3Object{
		Key: key, ETag: s3ETag(response.Header.Get("ETag")), Size: size, Changed: changed, Served: served,
		Mark: response.Header.Get(s3PutMark),
	}
}

func encodeS3Query(values url.Values) string {
	if len(values) == 0 {
		return ""
	}
	type item struct{ key, value string }
	var items []item
	for key, list := range values {
		for _, value := range list {
			items = append(items, item{s3Encode(key, true), s3Encode(value, true)})
		}
	}
	sort.Slice(items, func(i, j int) bool {
		return items[i].key < items[j].key || items[i].key == items[j].key && items[i].value < items[j].value
	})
	parts := make([]string, len(items))
	for i, item := range items {
		parts[i] = item.key + "=" + item.value
	}
	return strings.Join(parts, "&")
}
