package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"time"
)

const defaultSourceID = "default"

var (
	errPromptGone        = errors.New("the prompt is no longer in the source")
	errSourceGone        = errors.New("this source is no longer configured")
	errSourceUnavailable = errors.New("this source cannot be reached now")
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
	e.sources.Store(next)
	return nil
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
	src, ok := e.sourceNamed(step.Source)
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
	LastStart    *sourceStartResult `json:"last_start,omitempty"`
	Publishing   int                `json:"publishing"`
	PublishError string             `json:"publish_error,omitempty"`
	PublishAt    time.Time          `json:"publish_error_at,omitempty"`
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
