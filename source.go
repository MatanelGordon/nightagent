package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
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
	HeldBy  string // who holds it, where the source can tell
	// Copied is the original of a prompt whose copy in the chain runs instead. A
	// start takes it only to remove it, so it is no step of a chain of the source.
	Copied bool
	Files  *filesManifest
}

type sourceStart struct {
	Token    string
	Instance string
	// Committed are the tokens of the runs that took a prompt from this source.
	Committed map[string]bool
	// Took names the prompts that each of these runs took from it, by token. A
	// nil map says that every claim of a committed token counts.
	Took map[string]map[string]bool
	// Texts are the digests of the texts that these runs have of a prompt, by
	// token and by its name in the source. One run can have two: one from the
	// chain and one from the source. A step that does not know its text, of a run
	// from before it was recorded, has an empty digest here.
	Texts map[string]map[string][]string
	// Saved is when the latest run of each of these tokens started, by our own
	// clock. A token without a run has no time here.
	Saved   map[string]time.Time
	Trigger string
}

// ran says whether the run of a claim exists and has its prompt. One start has
// one token for all its claims, also for one that it gave up and could not
// release: the prompt of that claim did not run and must not be removed.
func (s sourceStart) ran(token, name string) bool {
	return s.Committed[token] && (s.Took == nil || s.Took[token][name])
}

// ranText says whether the run of a claim has this text of the prompt. Without
// known that cannot be said: a step of that name did not record its text.
func (s sourceStart) ranText(token, name, digest string) (same, known bool) {
	texts := s.Texts[token][name]
	known = len(texts) > 0 && !slices.Contains(texts, "")
	if digest != "" && slices.Contains(texts, digest) {
		return true, true
	}
	return false, known
}

// textsOf are the digests that the run of a claim has of this prompt: none when
// it did not run, and an empty one for a text that was not recorded.
func (s sourceStart) textsOf(token, name string) []string {
	if !s.ran(token, name) {
		return nil
	}
	if texts := s.Texts[token][name]; len(texts) > 0 {
		return texts
	}
	return []string{""}
}

// claimEnd is what becomes of a claimed prompt that now has this text.
func (s sourceStart) claimEnd(token, name string, now claimText) claimEnd {
	if s.Took == nil && s.Committed[token] {
		return claimDelete // without Took, every claim of a committed token counts
	}
	return claimEndOf(s.textsOf(token, name), now)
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
	removed := map[string]bool{}
	changedConnections := map[string]bool{}
	for id, old := range previous.byID {
		current, exists := next.byID[id]
		if !exists {
			removed[id] = true
			continue
		}
		changed, err := sourceConnectionChanged(old.Config(), current.Config())
		if err != nil {
			return fmt.Errorf("compare sources.%s connection: %w", id, err)
		}
		changedConnections[id] = changed
	}
	// Before the swap, so that a source added later with the ID of a removed one
	// never gets its copies.
	if err := e.settleCopies(removed, changedConnections); err != nil {
		return err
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
	// A source whose connection did not change keeps what the one before it
	// has open, so that a save of something else ends no call that runs and
	// forgets no waiting time after a refused sign-in.
	for id, current := range next.byID {
		old, existed := previous.byID[id]
		if keeper, ok := baseSource(current).(sourceKeeper); ok && existed && !changedConnections[id] {
			keeper.keepFrom(baseSource(old))
		}
	}
	e.sources.Store(next)
	// Not under e.mu and not in the way of the save: a server that hangs must
	// hold neither. Every close has a time limit of its own.
	if replaced := replacedSources(previous, next); len(replaced) > 0 {
		// The save is over by then and no log event fits a source that did not
		// close: its sockets are closed at the time limit either way.
		go func() { _ = closeSources(replaced) }()
	}
	return nil
}

// settleCopies marks the unfinished copies (and those that gave up) to removed
// sources as skipped, and makes those due that wait after a failure for a source
// whose connection changed. Every copy of a changed connection, also one that
// gave up, starts a fresh row of tries. It does so in all runs or in none. It writes the runs itself, because
// persist stops the engine at the first error, and an undone change is no reason
// for that.
func (e *engine) settleCopies(removed, changedConnections map[string]bool) error {
	type earlier struct {
		publish *publishState
		state   publishState
	}
	var before []earlier
	var changed []*run
	for _, r := range e.runs {
		found := false
		for _, step := range r.Steps {
			if step.Publish == nil {
				continue
			}
			earlierState := earlier{step.Publish, *step.Publish}
			switch state := step.Publish.State; {
			case removed[step.Source] && (state == "queued" || state == "publishing" || state == "failed"):
				step.Publish.State = "skipped"
				step.Publish.Next = time.Time{}
				step.Publish.Error = errSourceGone.Error()
			case changedConnections[step.Source] && state == "failed":
				// A new connection may work: a fresh row of tries, as after Copy now. The last error stays.
				step.Publish.State, step.Publish.Next = "queued", time.Time{}
				step.Publish.Tries, step.Publish.First = 0, time.Time{}
			case changedConnections[step.Source] && state == "queued" && (!step.Publish.Next.IsZero() || step.Publish.Tries != 0 || !step.Publish.First.IsZero()):
				step.Publish.Next = time.Time{}
				step.Publish.Tries, step.Publish.First = 0, time.Time{}
			case changedConnections[step.Source] && state == "publishing" && (step.Publish.Tries != 0 || !step.Publish.First.IsZero()):
				// The try that runs goes on (its end starts a fresh row in any case),
				// but a stop or a crash in it must not bring the old count back.
				step.Publish.Tries, step.Publish.First = 0, time.Time{}
			default:
				continue
			}
			before = append(before, earlierState)
			found = true
		}
		if found {
			changed = append(changed, r)
		}
	}
	for i, r := range changed {
		err := e.writeRunState(r)
		if err == nil {
			continue
		}
		for _, item := range before {
			*item.publish = item.state
		}
		written := changed[:i]
		if errors.Is(err, errUnsynced) { // The file has the new state all the same.
			written = changed[:i+1]
		}
		for _, r := range written {
			if e.writeRunState(r) != nil {
				_ = e.persist(r) // The disk may differ from the memory now, so the engine stops as after any failed save.
			}
		}
		return fmt.Errorf("the waiting copies of a removed or changed source could not be saved: %w", savedError(e.statePath(r.ID), err))
	}
	return nil
}

func (e *engine) writeRunState(r *run) error {
	raw, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	return atomic(e.statePath(r.ID), raw, 0600)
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
		problem := sourceProblem(err)
		if _, clean := baseSource(src).(sourceCleanErrors); !clean {
			problem = events.scrubber().line(problem)
		}
		state.LastError = oneLine(problem)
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
	status := map[string]any{"health": health, "publishing": state.Publishing, "copies_waiting": 0, "copies_failed": 0}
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
	waitingCopies, failedCopies := 0, 0
	for _, r := range e.runs {
		for _, step := range r.Steps {
			if step.Source != config.ID || step.Publish == nil {
				continue
			}
			switch step.Publish.State {
			case "queued":
				waitingCopies++
			case "failed":
				// Copies that gave up stay counted: removing the source drops them.
				failedCopies++
			}
		}
	}
	status["copies_waiting"] = waitingCopies
	status["copies_failed"] = failedCopies
	if waiting, listedAt, ok := sourceWaitingCacheStatus(e, config.ID); ok {
		status["waiting"] = waiting
		status["listed_at"] = listedAt
	}
	// The state of a pool is counts and short texts that the pool keeps: no
	// request goes to the server for it.
	if pooled, ok := baseSource(e.currentSources().byID[config.ID]).(sourcePooled); ok {
		status["pool"] = pooled.PoolState()
	}
	return status
}

type sourceStartResult struct {
	At      time.Time `json:"at"`
	Trigger string    `json:"trigger"`
	Taken   int       `json:"taken"`
	Held    int       `json:"held"`
	// HeldBy names who holds these prompts, where the source can tell.
	HeldBy  []string `json:"held_by,omitempty"`
	Skipped string   `json:"skipped,omitempty"`
	Error   string   `json:"error,omitempty"`
}

// publishState is the copy of one step's answers. State is queued (due at
// Next), publishing, done, skipped (it will never run) or failed (NightAgent
// gave up after too many failures; only Copy now, a changed connection of the
// source or a restart tries again). First is the time of the first failure in the current row
// of failures: a copy saved before it existed has none until its next failure.
type publishState struct {
	State string    `json:"state"`
	Next  time.Time `json:"next"`
	Tries int       `json:"tries"`
	Error string    `json:"error,omitempty"`
	At    time.Time `json:"at"`
	First time.Time `json:"first_failed,omitzero"`
}
