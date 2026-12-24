package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"sync"
	"time"
)

const (
	sourceTestLimit = 100
	sourceTestTTL   = 10 * time.Minute
)

type sourceTestAnswer struct {
	sourceHealth
	TestID string `json:"test_id,omitempty"`
}

type sourceTestPass struct {
	engine  *engine
	id      string
	digest  [sha256.Size]byte
	expires time.Time
	used    bool
}

var sourceTestNow = time.Now

var sourceTests = struct {
	sync.Mutex
	passes []sourceTestPass
}{}

func sourceConnectionDigest(config sourceConfig) [sha256.Size]byte {
	value := struct {
		ID       string
		Kind     string
		ReadOnly bool
		Timeout  time.Duration
		Fields   map[string]any
	}{config.ID, config.Kind, config.ReadOnly, config.Timeout, config.Fields}
	b, _ := json.Marshal(value)
	return sha256.Sum256(b)
}

func rememberSourceTest(e *engine, digest [sha256.Size]byte) string {
	var token [16]byte
	if _, err := rand.Read(token[:]); err != nil {
		panic(err)
	}
	now := sourceTestNow()
	pass := sourceTestPass{engine: e, id: hex.EncodeToString(token[:]), digest: digest, expires: now.Add(sourceTestTTL)}
	sourceTests.Lock()
	defer sourceTests.Unlock()
	kept := sourceTests.passes[:0]
	for _, item := range sourceTests.passes {
		if !item.used && item.expires.After(now) {
			kept = append(kept, item)
		}
	}
	sourceTests.passes = append(kept, pass)
	if len(sourceTests.passes) > sourceTestLimit {
		sourceTests.passes = sourceTests.passes[len(sourceTests.passes)-sourceTestLimit:]
	}
	return pass.id
}

func sourceTestMatches(e *engine, id string, digest [sha256.Size]byte) bool {
	if id == "" {
		return false
	}
	now := sourceTestNow()
	sourceTests.Lock()
	defer sourceTests.Unlock()
	for i := range sourceTests.passes {
		pass := &sourceTests.passes[i]
		if pass.engine == e && pass.id == id {
			return !pass.used && pass.expires.After(now) && pass.digest == digest
		}
	}
	return false
}

func consumeSourceTest(e *engine, id string) {
	if id == "" {
		return
	}
	sourceTests.Lock()
	defer sourceTests.Unlock()
	for i := range sourceTests.passes {
		if sourceTests.passes[i].engine == e && sourceTests.passes[i].id == id {
			sourceTests.passes[i].used = true
			return
		}
	}
}

func sourceTestRequired() *scheduleError {
	return newScheduleError(http.StatusConflict, "source_test_required", "Test this source successfully before saving its connection.")
}

func sourceCredentialsAllowed(saved *settings, draft sourceConfig, input sourceAPIInput) error {
	old, exists := saved.sourceNamed(input.ID)
	if !exists || old.Kind != draft.Kind {
		return nil
	}
	kind, ok := sourceKindNamed(draft.Kind)
	if !ok {
		return nil
	}
	destinationChanged := false
	for _, key := range []string{"endpoint", "ca_file"} {
		if fieldText(old.Fields[key]) != fieldText(draft.Fields[key]) {
			destinationChanged = true
		}
	}
	if !destinationChanged {
		return nil
	}
	for _, field := range kind.Fields {
		if !field.Secret || fieldText(old.Fields[field.Key]) == "" {
			continue
		}
		if saved.sourceEnv[input.ID+"."+field.Key] == "" {
			if sourceInputIsMask(input, field.Key) {
				return credentialsRequired()
			}
			continue
		}
		endpoint := fieldText(draft.Fields["endpoint"])
		endpointChanged := endpoint != fieldText(old.Fields["endpoint"])
		if endpointChanged && endpoint != "" && saved.sourceEnv[input.ID+".endpoint"] == "" {
			return credentialsRequired()
		}
	}
	return nil
}

func sourceInputIsMask(input sourceAPIInput, key string) bool {
	raw, ok := input.Fields[key]
	if !ok {
		return false
	}
	var value string
	return json.Unmarshal(raw, &value) == nil && value == maskedSecret
}

func credentialsRequired() *scheduleError {
	return newScheduleError(http.StatusConflict, "credentials_required", "Enter the credentials again before changing where they are sent.")
}
