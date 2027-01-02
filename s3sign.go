package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"sort"
	"strings"
	"time"
)

type s3Credentials struct {
	AccessKeyID     string
	SecretAccessKey string
	SessionToken    string
}

func s3Sign(req *http.Request, credentials s3Credentials, region string, at time.Time, payloadHash string) {
	at = at.UTC()
	stamp := at.Format("20060102T150405Z")
	date := at.Format("20060102")
	req.Header.Set("X-Amz-Date", stamp)
	req.Header.Set("X-Amz-Content-Sha256", payloadHash)
	if credentials.SessionToken != "" {
		req.Header.Set("X-Amz-Security-Token", credentials.SessionToken)
	}

	canonicalHeaders, signedHeaders := s3CanonicalHeaders(req)
	canonical := strings.Join([]string{
		req.Method,
		s3EncodePath(req.URL.Path),
		s3CanonicalQuery(req),
		canonicalHeaders,
		signedHeaders,
		payloadHash,
	}, "\n")
	scope := date + "/" + region + "/s3/aws4_request"
	toSign := "AWS4-HMAC-SHA256\n" + stamp + "\n" + scope + "\n" + s3SHA256([]byte(canonical))
	dateKey := s3HMAC([]byte("AWS4"+credentials.SecretAccessKey), date)
	regionKey := s3HMAC(dateKey, region)
	serviceKey := s3HMAC(regionKey, "s3")
	signingKey := s3HMAC(serviceKey, "aws4_request")
	signature := hex.EncodeToString(s3HMAC(signingKey, toSign))
	req.Header.Set("Authorization", "AWS4-HMAC-SHA256 Credential="+credentials.AccessKeyID+"/"+scope+",SignedHeaders="+signedHeaders+",Signature="+signature)
}

func s3CanonicalHeaders(req *http.Request) (string, string) {
	values := map[string]string{"host": s3HeaderValue(req.URL.Host)}
	for name, entries := range req.Header {
		lower := strings.ToLower(name)
		if lower == "authorization" || lower == "user-agent" {
			continue
		}
		clean := make([]string, len(entries))
		for i, value := range entries {
			clean[i] = s3HeaderValue(value)
		}
		values[lower] = strings.Join(clean, ",")
	}
	names := make([]string, 0, len(values))
	for name := range values {
		names = append(names, name)
	}
	sort.Strings(names)
	var canonical strings.Builder
	for _, name := range names {
		canonical.WriteString(name)
		canonical.WriteByte(':')
		canonical.WriteString(values[name])
		canonical.WriteByte('\n')
	}
	return canonical.String(), strings.Join(names, ";")
}

func s3HeaderValue(value string) string { return strings.Join(strings.Fields(value), " ") }

func s3CanonicalQuery(req *http.Request) string {
	type pair struct{ key, value string }
	var pairs []pair
	for key, values := range req.URL.Query() {
		encodedKey := s3Encode(key, true)
		for _, value := range values {
			pairs = append(pairs, pair{encodedKey, s3Encode(value, true)})
		}
	}
	sort.Slice(pairs, func(i, j int) bool {
		return pairs[i].key < pairs[j].key || pairs[i].key == pairs[j].key && pairs[i].value < pairs[j].value
	})
	parts := make([]string, len(pairs))
	for i, item := range pairs {
		parts[i] = item.key + "=" + item.value
	}
	return strings.Join(parts, "&")
}

func s3EncodePath(value string) string { return s3Encode(value, false) }

func s3Encode(value string, slash bool) string {
	const hexadecimal = "0123456789ABCDEF"
	var encoded strings.Builder
	for i := 0; i < len(value); i++ {
		b := value[i]
		if b >= 'A' && b <= 'Z' || b >= 'a' && b <= 'z' || b >= '0' && b <= '9' || strings.ContainsRune("-._~", rune(b)) || b == '/' && !slash {
			encoded.WriteByte(b)
			continue
		}
		encoded.WriteByte('%')
		encoded.WriteByte(hexadecimal[b>>4])
		encoded.WriteByte(hexadecimal[b&15])
	}
	return encoded.String()
}

func s3SHA256(value []byte) string {
	sum := sha256.Sum256(value)
	return hex.EncodeToString(sum[:])
}

func s3HMAC(key []byte, value string) []byte {
	hash := hmac.New(sha256.New, key)
	_, _ = hash.Write([]byte(value))
	return hash.Sum(nil)
}
