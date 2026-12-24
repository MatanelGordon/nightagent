package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"sync"
	"time"
)

const defaultSourceID = "default"

var (
	errPromptGone        = errors.New("the prompt is no longer in the source")
	errSourceGone        = errors.New("this source is no longer configured")
	errSourceUnavailable = errors.New("this source cannot be reached now")
	sourceUseNow         = time.Now
)

// A source is one place prompts come from and outputs go back to. Values are
// immutable snapshots of one settings version. No method takes engine.mu.
type source interface {
	promptFilesStore
	Config() sourceConfig
	List(context.Context) ([]sourceEntry, error)
	Read(context.Context, sourceEntry) ([]byte, sourceEntry, error)
	Begin(context.Context, sourceStart) (sourceLease, error)
	Claim(context.Context, sourceLease, []sourceEntry) ([]sourceEntry, error)
	Finish(context.Context, sourceLease, bool, []sourceEntry) []sourceLeft
	Put(context.Context, string, []byte, bool) error
	Remove(context.Context, string) error
	Publish(context.Context, outputSet) error
	Check(context.Context) sourceHealth
}

type sourceEntry struct {
	Name    string
	Version string
	Digest  string
	Size    int64
	Changed time.Time
	Held    bool
	Files   *filesManifest
}

type sourceStart struct {
	Token     string
	Instance  string
	Committed map[string]bool
	Trigger   string
}

type sourceLease struct {
	Start sourceStart
	state any
}

type sourceLeft struct {
	Name string
	Why  string
	Err  error
}

type outputSet struct {
	Run, Step string
	Files     []outputFile
	Folder    string
}

type outputFile struct {
	Rel  string
	Path string
}

type sourceHealth struct {
	OK       bool          `json:"ok"`
	Checks   []sourceCheck `json:"checks"`
	Warnings []string      `json:"warnings,omitempty"`
}

type sourceCheck struct {
	Name      string `json:"name"`
	OK        bool   `json:"ok"`
	Detail    string `json:"detail,omitempty"`
	LatencyMS int64  `json:"latency_ms"`
}

type sourceKind struct {
	Name, Label string
	Remote      bool
	Fields      []sourceField
	Check       func(sourceConfig, *settings) error
	Open        func(sourceConfig, sourceEnv) (source, error)
}

type sourceField struct {
	Key      string   `json:"key"`
	Label    string   `json:"label"`
	Help     string   `json:"help"`
	Type     string   `json:"type"`
	Choices  []string `json:"choices,omitempty"`
	Default  any      `json:"default"`
	Secret   bool     `json:"secret,omitempty"`
	Required bool     `json:"required,omitempty"`
}

type sourceEnv struct {
	Settings *settings
	StateDir string
}

var sourceKinds = struct {
	sync.RWMutex
	items map[string]sourceKind
}{items: map[string]sourceKind{}}

func registerSourceKind(kind sourceKind) {
	if kind.Name == "" || kind.Label == "" {
		panic("source kind needs a name and label")
	}
	sourceKinds.Lock()
	defer sourceKinds.Unlock()
	if _, exists := sourceKinds.items[kind.Name]; exists {
		panic("source kind registered twice: " + kind.Name)
	}
	sourceKinds.items[kind.Name] = kind
}

func sourceKindNamed(name string) (sourceKind, bool) {
	sourceKinds.RLock()
	defer sourceKinds.RUnlock()
	kind, ok := sourceKinds.items[name]
	return kind, ok
}

type sourceConfig struct {
	ID, Kind, Name string
	Enabled        bool
	Priority       int
	ScheduleByName bool
	Snapshot       string
	ReadOnly       bool
	Timeout        time.Duration
	Fields         map[string]any
}

type sourceSet struct {
	list []source
	byID map[string]source
}

func (e *engine) currentSources() *sourceSet {
	if current := e.sources.Load(); current != nil {
		return current
	}
	return &sourceSet{byID: map[string]source{}}
}

func (e *engine) reopenSources(s *settings) error {
	previous := e.currentSources()
	next := &sourceSet{byID: map[string]source{}}
	for _, config := range s.sourceList() {
		kind, ok := sourceKindNamed(config.Kind)
		if !ok || kind.Open == nil {
			return fmt.Errorf("sources.%s.kind is unavailable: %s", config.ID, config.Kind)
		}
		opened, err := kind.Open(config, sourceEnv{Settings: s, StateDir: filepath.Join(s.folder("results"), ".sources", config.ID)})
		if err != nil {
			return fmt.Errorf("sources.%s: %w", config.ID, err)
		}
		next.list = append(next.list, opened)
		next.byID[config.ID] = opened
	}
	retired := map[string]string{}
	changedConnections := map[string]bool{}
	for id, old := range previous.byID {
		current, exists := next.byID[id]
		switch {
		case !exists:
			retired[id] = errSourceGone.Error()
		default:
			changed, err := sourceConnectionChanged(old.Config(), current.Config())
			if err != nil {
				return fmt.Errorf("compare sources.%s connection: %w", id, err)
			}
			if changed {
				changedConnections[id] = true
				retired[id] = "the source connection changed before its outputs were copied"
			}
		}
	}
	if e.sourceStates == nil {
		e.sourceStates = map[string]sourceState{}
	}
	for id := range next.byID {
		_, existed := previous.byID[id]
		if !existed || changedConnections[id] {
			state := e.sourceStates[id]
			state.LastReadAt = time.Time{}
			state.LastReadMS = 0
			state.LastReadDuration = 0
			state.LastReadFailed = false
			state.LastErrorAt = time.Time{}
			state.LastError = ""
			if !existed {
				state.LastStart = nil
				state.PublishError = ""
				state.PublishAt = time.Time{}
			}
			e.sourceStates[id] = state
		}
	}
	for _, r := range e.runs {
		changed := false
		for _, step := range r.Steps {
			if reason := retired[step.Source]; step.Publish != nil && (step.Publish.State == "queued" || step.Publish.State == "publishing") && reason != "" {
				step.Publish.State = "skipped"
				step.Publish.Next = time.Time{}
				step.Publish.Error = reason
				changed = true
			}
		}
		if changed {
			if err := e.persist(r); err != nil {
				return err
			}
		}
	}
	e.sources.Store(next)
	return nil
}

func sourceConnectionSignature(config sourceConfig) ([sha256.Size]byte, error) {
	value := struct {
		Kind     string
		ReadOnly bool
		Timeout  time.Duration
		Fields   map[string]any
	}{config.Kind, config.ReadOnly, config.Timeout, config.Fields}
	raw, err := json.Marshal(value)
	return sha256.Sum256(raw), err
}

func sourceConnectionChanged(before, after sourceConfig) (bool, error) {
	beforeSignature, err := sourceConnectionSignature(before)
	if err != nil {
		return false, err
	}
	afterSignature, err := sourceConnectionSignature(after)
	return beforeSignature != afterSignature, err
}

type wrappedSource interface {
	underlyingSource() source
}

func baseSource(src source) source {
	for {
		wrapped, ok := src.(wrappedSource)
		if !ok {
			return src
		}
		src = wrapped.underlyingSource()
	}
}

func sameSourceClient(a, b source) bool {
	a, b = baseSource(a), baseSource(b)
	if a == nil || b == nil || reflect.TypeOf(a) != reflect.TypeOf(b) {
		return false
	}
	typeOf := reflect.TypeOf(a)
	if typeOf.Comparable() {
		return a == b
	}
	return false
}

func (e *engine) sourceNamed(id string) (source, bool) {
	if id == "" {
		id = defaultSourceID
	}
	value, ok := e.currentSources().byID[id]
	if !ok || !value.Config().Enabled {
		return nil, false
	}
	return value, true
}

// queuePublish marks a step for a later copy when its non-default source keeps
// outputs. Phase 1 has no dispatcher, so this changes no files or run flow.
func (e *engine) queuePublish(step *step) {
	if step.Detached {
		return
	}
	if step.Source == "" || step.Source == defaultSourceID {
		return
	}
	src, ok := e.currentSources().byID[step.Source]
	if !ok {
		return
	}
	outputs, _ := src.Config().Fields["outputs"].(string)
	if outputs == "" {
		return
	}
	step.Publish = &publishState{State: "queued", Next: time.Now()}
}

type sourceState struct {
	LastStart        *sourceStartResult `json:"last_start,omitempty"`
	Publishing       int                `json:"publishing"`
	PublishError     string             `json:"publish_error,omitempty"`
	PublishAt        time.Time          `json:"publish_error_at,omitempty"`
	LastReadAt       time.Time          `json:"last_read_at,omitempty"`
	LastReadMS       int64              `json:"last_read_ms,omitempty"`
	LastErrorAt      time.Time          `json:"last_error_at,omitempty"`
	LastError        string             `json:"last_error,omitempty"`
	LastReadDuration time.Duration      `json:"-"`
	LastReadFailed   bool               `json:"-"`
}

func (e *engine) recordSourceUse(src source, started time.Time, err error) {
	ended := sourceUseNow()
	e.mu.Lock()
	defer e.mu.Unlock()
	e.recordSourceUseLocked(src, started, ended, err)
}

func (e *engine) recordSourceUseLocked(src source, started, ended time.Time, err error) {
	current, ok := e.currentSources().byID[src.Config().ID]
	if !ok || !sameSourceClient(current, src) {
		return
	}
	duration := ended.Sub(started)
	if duration < 0 {
		duration = 0
	}
	state := e.sourceStates[src.Config().ID]
	state.LastReadAt = ended
	state.LastReadMS = duration.Milliseconds()
	state.LastReadDuration = duration
	state.LastReadFailed = err != nil
	if err != nil {
		state.LastErrorAt = ended
		state.LastError = oneLine(events.scrubber().line(err.Error()))
	}
	e.sourceStates[src.Config().ID] = state
}

func (e *engine) sourceStatusLocked(config sourceConfig) map[string]any {
	state := e.sourceStates[config.ID]
	health := "unknown"
	switch {
	case !config.Enabled:
		health = "off"
	case state.LastReadAt.IsZero():
	case state.LastReadFailed:
		health = "down"
	case state.LastReadDuration > config.Timeout/2:
		health = "slow"
	default:
		health = "ok"
	}
	status := map[string]any{"health": health, "publishing": state.Publishing, "copies_waiting": 0}
	if !state.LastReadAt.IsZero() {
		status["last_read_at"] = state.LastReadAt
		status["last_read_ms"] = state.LastReadMS
	}
	if !state.LastErrorAt.IsZero() {
		status["last_error_at"] = state.LastErrorAt
		status["last_error"] = state.LastError
	}
	if state.LastStart != nil {
		status["last_start"] = state.LastStart
	}
	if state.PublishError != "" {
		status["publish_error"] = state.PublishError
		status["publish_error_at"] = state.PublishAt
	}
	waitingCopies := 0
	for _, r := range e.runs {
		for _, step := range r.Steps {
			if step.Source == config.ID && step.Publish != nil && step.Publish.State == "queued" {
				waitingCopies++
			}
		}
	}
	status["copies_waiting"] = waitingCopies
	if waiting, listedAt, ok := sourceWaitingCacheStatus(e, config.ID); ok {
		status["waiting"] = waiting
		status["listed_at"] = listedAt
	}
	return status
}

type sourceStartResult struct {
	At      time.Time `json:"at"`
	Trigger string    `json:"trigger"`
	Taken   int       `json:"taken"`
	Held    int       `json:"held"`
	Skipped string    `json:"skipped,omitempty"`
	Error   string    `json:"error,omitempty"`
}

type publishState struct {
	State string    `json:"state"`
	Next  time.Time `json:"next"`
	Tries int       `json:"tries"`
	Error string    `json:"error,omitempty"`
	At    time.Time `json:"at"`
}
