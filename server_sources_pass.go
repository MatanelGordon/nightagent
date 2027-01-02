package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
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
	id      string
	digest  [sha256.Size]byte
	expires time.Time
}

var sourceTestNow = time.Now

// sourceTestPasses are the successful source tests that a save may still use.
type sourceTestPasses struct {
	mu    sync.Mutex
	items []sourceTestPass
}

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

// remember adds a pass for the tested connection and returns its ID.
func (p *sourceTestPasses) remember(digest [sha256.Size]byte) string {
	var token [16]byte
	if _, err := rand.Read(token[:]); err != nil {
		panic(err)
	}
	now := sourceTestNow()
	pass := sourceTestPass{id: hex.EncodeToString(token[:]), digest: digest, expires: now.Add(sourceTestTTL)}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.items = slices.DeleteFunc(p.items, func(item sourceTestPass) bool { return !item.expires.After(now) })
	p.items = append(p.items, pass)
	if len(p.items) > sourceTestLimit {
		p.items = slices.Clone(p.items[len(p.items)-sourceTestLimit:])
	}
	return pass.id
}

func (p *sourceTestPasses) matches(id string, digest [sha256.Size]byte) bool {
	now := sourceTestNow()
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.ContainsFunc(p.items, func(item sourceTestPass) bool {
		return item.id == id && item.digest == digest && item.expires.After(now)
	})
}

// consume removes a pass, once a save has used it.
func (p *sourceTestPasses) consume(id string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.items = slices.DeleteFunc(p.items, func(item sourceTestPass) bool { return item.id == id })
}

func sourceTestRequired() *scheduleError {
	return newScheduleError(http.StatusConflict, "source_test_required", "Test this source successfully before saving its connection.")
}

// sourceCredentialsAllowed refuses to send a secret to an address that the
// request chose. A stored secret (sent as the mask) stays with the saved
// endpoint and CA file. A secret from the environment also goes to no endpoint
// (AWS), and to an endpoint and CA file that the environment sets too. That
// holds for a new source and a changed kind as well, which have no saved address.
func sourceCredentialsAllowed(saved, draft *settings, input sourceAPIInput) error {
	config, ok := draft.sourceNamed(input.ID)
	if !ok {
		return nil
	}
	kind, ok := sourceKindNamed(config.Kind)
	if !ok {
		return nil
	}
	old, exists := saved.sourceNamed(input.ID)
	if !exists || old.Kind != config.Kind {
		old = sourceConfig{}
	}
	var changed []string
	// host, port and host_key say where an SFTP source sends its password.
	for _, key := range []string{"endpoint", "ca_file", "host", "port", "host_key"} {
		if fieldText(old.Fields[key]) != fieldText(config.Fields[key]) {
			changed = append(changed, key)
		}
	}
	for _, field := range kind.Fields {
		if !field.Secret {
			continue
		}
		variable := draft.sourceEnv[input.ID+"."+field.Key]
		if variable == "" {
			if len(changed) > 0 && fieldText(old.Fields[field.Key]) != "" && sourceInputIsMask(input, field.Key) {
				return credentialsRequired("Enter the credentials again before changing where they are sent.")
			}
			continue
		}
		if fieldText(config.Fields[field.Key]) == "" {
			continue
		}
		for _, key := range changed {
			if fieldText(config.Fields[key]) != "" && draft.sourceEnv[input.ID+"."+key] == "" {
				return credentialsRequired(fmt.Sprintf("The secret in %s goes only to an address from the environment. Set %s too.", variable, sourceEnvironmentName(input.ID, key)))
			}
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

func credentialsRequired(message string) *scheduleError {
	return newScheduleError(http.StatusConflict, "credentials_required", message)
}
