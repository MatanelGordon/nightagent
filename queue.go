package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

const defaultQueueMaxEntries = 1000

var queueMaxEntries = defaultQueueMaxEntries

var queueIDPattern = regexp.MustCompile(`^[0-9a-f]{16}$`)

type queueEntry struct {
	ID      string         `json:"id"`
	Name    string         `json:"name"`
	Chain   string         `json:"chain"`
	Title   string         `json:"title,omitempty"`
	After   []string       `json:"after,omitempty"`
	Digest  string         `json:"digest"`
	Bytes   int64          `json:"bytes"`
	Added   time.Time      `json:"added"`
	From    string         `json:"from"`
	Source  string         `json:"source,omitempty"`
	File    string         `json:"file,omitempty"`
	RerunOf *rerunOf       `json:"rerun_of,omitempty"`
	Files   *filesManifest `json:"files,omitempty"`
	// Detached keeps the answers local, because the source was removed.
	Detached bool `json:"detached,omitempty"`
	// AfterSteps are the steps of runs this prompt waits for (queue_links.go).
	AfterSteps []stepRef `json:"after_steps,omitempty"`
	// Number is the number of the first prompt of a line that carries on a
	// line of a run, when it is not 1.
	Number int `json:"number,omitempty"`
	// WentOn is the step that made no attempt before the working hours closed
	// and goes on as this prompt (engine_back.go).
	WentOn *stepRef `json:"went_on,omitempty"`
	// Line is the line of a run that this prompt carries on, which names its
	// {branch} (lines.go). A prompt behind it on its line carries on the same.
	Line *runLine `json:"line,omitempty"`
	// RequiresSuccess says that it runs only if every step it waits for
	// succeeded (requires_success.go). Without it, it also runs after a failure.
	RequiresSuccess bool `json:"requires_success"`
}

type queueState struct {
	Revision string       `json:"revision"`
	Chains   []string     `json:"chains"`
	Entries  []queueEntry `json:"entries"`
}

var (
	queueAdded = define(eventDef{Name: "queue.added", Level: "info",
		Meaning: "A prompt was added to the chain",
		Fields: []fieldDef{
			field("entry", "The stable chain entry ID"), field("file", "The prompt name in the chain"),
			field("chain", "The letter of its line in the chain"), field("after?", "The labels of the entries it waits for"), field("after_steps?", "The steps of runs it waits for, each as run/step"),
			field("from", "upload, source, history, import, upgrade, or run for a step that went on in the chain"),
			field("source?", "The waiting-file source; absent for folders.inbox"), field("join", "Whether the entry waits for several parents"),
			field("requires_success", "Whether it runs only if every step it waits for succeeded"),
		}})
	queueChanged = define(eventDef{Name: "queue.changed", Level: "info",
		Meaning: "The name or copied text of a prompt in the chain changed, or the steps of runs it waits for, or whether it requires their success",
		Fields:  []fieldDef{field("entry", "The chain entry ID"), field("file", "The current prompt name"), field("bytes", "The current prompt size"), field("was?", "The earlier name, when it changed"), field("after_steps?", "How many steps of runs it waits for now, when that changed"), field("requires_success?", "Whether it runs only if every step it waits for succeeded, when that changed")}})
	queueRemoved = define(eventDef{Name: "queue.removed", Level: "info",
		Meaning: "A prompt was removed from the chain and its successor was spliced to its parents",
		Fields:  []fieldDef{field("entry", "The removed chain entry ID"), field("file", "The removed prompt name"), field("spliced", "How many parent links were put on its successor")}})
	queueImported = define(eventDef{Name: "queue.imported", Level: "info",
		Meaning: "Waiting files were added to the chain by an upgrade or an explicit import",
		Fields:  []fieldDef{field("why", "upgrade or api"), field("entries", "How many entries were added"), field("chains", "How many chains were added"), field("left?", "Up to 20 waiting files that stayed waiting, because their chain has an issue or the queue could not take them all")}})
	queueHeld = define(eventDef{Name: "queue.held", Level: "warn",
		Meaning: "A start left a prompt in the chain, because it cannot run. The prompts that wait for it stay too, and the others started. It is tried again when the chain or the settings change",
		Hint:    "Open the prompt on the Prompts page and correct or remove it.",
		Fields:  []fieldDef{field("entry", "The chain entry ID"), field("file", "The prompt name in the chain"), field("behind", "How many prompts stay in the chain because they wait for one that cannot run")}})
	queueSaveFailed = define(eventDef{Name: "queue.save_failed", Level: "error",
		Meaning: "A change of the chain could not be saved",
		Hint:    "Check the permissions and free space of the results folder.",
		Fields:  []fieldDef{field("file", "The queue.json file"), field("action", "add, change, remove, take, or import")}})
	queueStateFailed = define(eventDef{Name: "queue.state_failed", Level: "error",
		Meaning: "The saved chain could not be loaded or was invalid, so no run starts",
		Hint:    "Fix or remove the file and restart NightAgent; until then nothing starts.",
		Fields:  []fieldDef{field("file", "The queue.json file")}})
)

func queueDir(s *settings) string { return filepath.Join(s.folder("results"), ".queue") }

func cloneQueue(q *queueState) *queueState {
	if q == nil {
		return nil
	}
	next := *q
	next.Chains = slices.Clone(q.Chains)
	next.Entries = slices.Clone(q.Entries)
	for i := range next.Entries {
		next.Entries[i].After = slices.Clone(next.Entries[i].After)
		next.Entries[i].AfterSteps = slices.Clone(next.Entries[i].AfterSteps)
		if next.Entries[i].RerunOf != nil {
			again := *next.Entries[i].RerunOf
			next.Entries[i].RerunOf = &again
		}
		if next.Entries[i].Files != nil {
			manifest := *next.Entries[i].Files
			next.Entries[i].Files = &manifest
		}
	}
	return &next
}

func queueCheck(q *queueState) error {
	if q == nil || !queueIDPattern.MatchString(q.Revision) {
		return errors.New("queue revision must be 16 lower-case hexadecimal characters")
	}
	if len(q.Entries) > queueMaxEntries {
		return fmt.Errorf("queue has %d entries, at most %d are allowed", len(q.Entries), queueMaxEntries)
	}
	chains, ids, names := map[string]bool{}, map[string]int{}, map[string]bool{}
	for _, chain := range q.Chains {
		if chain == "" || chains[chain] {
			return fmt.Errorf("invalid or duplicate queue chain %q", chain)
		}
		chains[chain] = true
	}
	for i, entry := range q.Entries {
		if !queueIDPattern.MatchString(entry.ID) || ids[entry.ID] != 0 {
			return fmt.Errorf("entry %q has an invalid or duplicate id", entry.Name)
		}
		ids[entry.ID] = i + 1
		if !safeName(entry.Name) || !strings.HasSuffix(strings.ToLower(entry.Name), ".md") || len(entry.Name) > 200 || names[foldedName(entry.Name)] {
			return fmt.Errorf("entry id %s has an invalid or duplicate name %q", entry.ID, entry.Name)
		}
		names[foldedName(entry.Name)] = true
		if entry.File != "" && !safeName(entry.File) {
			return fmt.Errorf("entry %s has an invalid source name", entry.ID)
		}
		if m := entry.Files; m != nil {
			if sum, err := hex.DecodeString(m.Digest); err != nil || len(sum) != sha256.Size || m.Count < 1 || m.Count > 10000 || m.Bytes < 0 || m.Bytes > 1024<<20 {
				return fmt.Errorf("entry %s has an invalid files manifest", entry.ID)
			}
		}
		if !chains[entry.Chain] {
			return fmt.Errorf("entry %s has unknown chain %q", entry.ID, entry.Chain)
		}
		for at, ref := range entry.AfterSteps {
			if !safeName(ref.Run) || !safeName(ref.Step) || slices.Index(entry.AfterSteps, ref) != at {
				return fmt.Errorf("entry %s waits for an invalid step of a run", entry.ID)
			}
		}
		if entry.Number < 0 {
			return fmt.Errorf("entry %s has an invalid number", entry.ID)
		}
		if entry.Line != nil && !safeName(entry.Line.Run) {
			return fmt.Errorf("entry %s carries on a line of an invalid run", entry.ID)
		}
	}
	// A chain is one lane: two first entries would both start at once.
	roots := map[string]string{}
	for _, entry := range q.Entries {
		if len(entry.After) > 0 {
			continue
		}
		if other := roots[entry.Chain]; other != "" {
			return fmt.Errorf("entries %s and %s both start chain %q", other, entry.ID, entry.Chain)
		}
		roots[entry.Chain] = entry.ID
	}
	successor := map[string]string{}
	for _, entry := range q.Entries {
		seen := map[string]bool{}
		parentChains := map[string]bool{}
		for _, parent := range entry.After {
			position := ids[parent]
			if position == 0 || parent == entry.ID || seen[parent] {
				return fmt.Errorf("entry %s has an invalid parent %q", entry.ID, parent)
			}
			seen[parent] = true
			if successor[parent] != "" {
				return fmt.Errorf("entries %s and %s both follow %s", successor[parent], entry.ID, parent)
			}
			successor[parent] = entry.ID
			parentChains[q.Entries[position-1].Chain] = true
		}
		if len(entry.After) == 1 && !parentChains[entry.Chain] || len(entry.After) > 1 && !parentChains[entry.Chain] {
			return fmt.Errorf("entry %s is on a chain none of its parents uses", entry.ID)
		}
	}
	visiting, visited := map[string]bool{}, map[string]bool{}
	var visit func(string) error
	visit = func(id string) error {
		if visiting[id] {
			return fmt.Errorf("queue graph has a cycle at %s", id)
		}
		if visited[id] {
			return nil
		}
		visiting[id] = true
		entry := q.Entries[ids[id]-1]
		for _, parent := range entry.After {
			if err := visit(parent); err != nil {
				return err
			}
		}
		delete(visiting, id)
		visited[id] = true
		return nil
	}
	for id := range ids {
		if err := visit(id); err != nil {
			return err
		}
	}
	return nil
}

// queueNumbers counts the prompts of each line. The first one of a line that
// carries on a line of a run starts at its Number.
func queueNumbers(q *queueState) map[string]int {
	numbers, positions := map[string]int{}, map[string]int{}
	for _, entry := range q.Entries {
		positions[entry.Chain]++
		if positions[entry.Chain] == 1 && entry.Number > 1 {
			positions[entry.Chain] = entry.Number
		}
		numbers[entry.ID] = positions[entry.Chain]
	}
	return numbers
}

func queueLabels(q *queueState) map[string]string {
	labels, numbers := map[string]string{}, queueNumbers(q)
	for _, entry := range q.Entries {
		labels[entry.ID] = fmt.Sprintf("%d%s", numbers[entry.ID], entry.Chain)
	}
	return labels
}

func queueLast(q *queueState) map[string]bool {
	last := map[string]bool{}
	for _, entry := range q.Entries {
		last[entry.ID] = true
	}
	for _, entry := range q.Entries {
		for _, parent := range entry.After {
			last[parent] = false
		}
	}
	return last
}

func queueResolve(q *queueState, refs []string) ([]string, error) {
	labels, ids := queueLabels(q), map[string]bool{}
	byLabel := map[string]string{}
	for id, label := range labels {
		ids[id], byLabel[label] = true, id
	}
	result, seen := make([]string, 0, len(refs)), map[string]bool{}
	for i, ref := range refs {
		id := ref
		if !ids[id] {
			id = byLabel[ref]
		}
		if id == "" {
			issue := newScheduleError(http.StatusConflict, "unknown_step", fmt.Sprintf("after[%d] names no step of the chain", i))
			issue.Fields = map[string]string{fmt.Sprintf("after[%d]", i): issue.Message}
			return nil, issue
		}
		if seen[id] {
			return nil, invalidRequest("after names the same step more than once")
		}
		seen[id] = true
		result = append(result, id)
	}
	return result, nil
}

func queueWith(q *queueState, add queueEntry) (*queueState, error) {
	if len(q.Entries) >= queueMaxEntries {
		return nil, newScheduleError(http.StatusConflict, "queue_full", "The chain already has 1000 prompts.")
	}
	last := queueLast(q)
	for _, entry := range q.Entries {
		if foldedName(entry.Name) == foldedName(add.Name) {
			issue := newScheduleError(http.StatusConflict, "name_taken", "Another prompt in the chain has this name.")
			issue.Fields = map[string]string{"name": issue.Message}
			return nil, issue
		}
	}
	for i, parent := range add.After {
		if !last[parent] {
			issue := newScheduleError(http.StatusConflict, "not_last_step", fmt.Sprintf("after[%d] is not a last step", i))
			issue.Fields = map[string]string{fmt.Sprintf("after[%d]", i): issue.Message}
			return nil, issue
		}
	}
	next := cloneQueue(q)
	if !slices.Contains(next.Chains, add.Chain) {
		next.Chains = append(next.Chains, add.Chain)
	}
	next.Entries = append(next.Entries, add)
	next.Revision = newQueueRevision()
	if err := queueCheck(next); err != nil {
		return nil, err
	}
	return next, nil
}

// queueWithout is q without the prompt id. What waited for it waits for what
// it waited for, in the chain and in runs, and the one behind it on its line
// takes its place there.
func queueWithout(q *queueState, id string) *queueState {
	next := cloneQueue(q)
	removed := slices.IndexFunc(next.Entries, func(entry queueEntry) bool { return entry.ID == id })
	if removed < 0 {
		return next
	}
	gone := next.Entries[removed]
	next.Entries = slices.Delete(next.Entries, removed, removed+1)
	for i := range next.Entries {
		entry := &next.Entries[i]
		at := slices.Index(entry.After, id)
		if at < 0 {
			continue
		}
		entry.After = slices.Replace(entry.After, at, at+1, gone.After...)
		for _, ref := range gone.AfterSteps {
			if !slices.Contains(entry.AfterSteps, ref) {
				entry.AfterSteps = append(entry.AfterSteps, ref)
			}
		}
		if entry.Chain == gone.Chain {
			entry.Number = gone.Number
			if entry.Line == nil {
				entry.Line = gone.Line
			}
		}
	}
	queueSettleLines(next)
	next.Revision = newQueueRevision()
	return next
}

// queueSettleLines puts every prompt that waits for others on the line of one
// of them, and keeps only the lines in use.
func queueSettleLines(next *queueState) {
	byID := map[string]int{}
	for i, entry := range next.Entries {
		byID[entry.ID] = i
	}
	resolved := map[string]string{}
	var resolveChain func(string) string
	resolveChain = func(id string) string {
		if chain := resolved[id]; chain != "" {
			return chain
		}
		entry := &next.Entries[byID[id]]
		chain := entry.Chain
		if len(entry.After) == 1 {
			chain = resolveChain(entry.After[0])
		} else if len(entry.After) > 1 {
			parentChains := map[string]bool{}
			for _, parent := range entry.After {
				parentChains[resolveChain(parent)] = true
			}
			if !parentChains[chain] {
				chain = resolveChain(entry.After[0])
			}
		}
		resolved[id] = chain
		return chain
	}
	for i := range next.Entries {
		next.Entries[i].Chain = resolveChain(next.Entries[i].ID)
	}
	used := map[string]bool{}
	for _, entry := range next.Entries {
		used[entry.Chain] = true
	}
	next.Chains = slices.DeleteFunc(next.Chains, func(chain string) bool { return !used[chain] })
}

func (q *queueState) holds(source, file, sum string) bool {
	if q == nil {
		return false
	}
	for _, entry := range q.Entries {
		if entry.Source == source && entry.File == file && entry.Digest == sum {
			return true
		}
	}
	return false
}

func queueNewChain(q *queueState) string {
	used := map[string]bool{}
	for _, chain := range q.Chains {
		used[chain] = true
	}
	for n := 1; ; n++ {
		value, name := n, ""
		for value > 0 {
			value--
			name = string(rune('a'+value%26)) + name
			value /= 26
		}
		if !used[name] {
			return name
		}
	}
}

func promptTitle(raw []byte) string { return historyTitle(raw, false) }

func newQueueRevision() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b[:])
}

type queueEntryView struct {
	queueEntry
	Label string            `json:"label"`
	Last  bool              `json:"last"`
	When  queueWhen         `json:"when"`
	Links map[string]string `json:"links"`
}
type queueChainView struct {
	ID      string   `json:"id"`
	Entries []string `json:"entries"`
}
type queueListView struct {
	Revision string           `json:"revision"`
	Chains   []queueChainView `json:"chains"`
	Entries  []queueEntryView `json:"entries"`
	Steps    []queueStepView  `json:"steps"`
	ByName   map[string]any   `json:"by_name"`
	Issue    any              `json:"issue"`
}

// queueEntryViews are the entries of q as the API shows them. It takes e.mu
// for the facts of the chain.
func (e *engine) queueEntryViews(s *settings, q *queueState) []queueEntryView {
	labels, last, facts := queueLabels(q), queueLast(q), e.chainFacts(q, time.Now())
	names := make(map[string]string, len(q.Entries))
	for _, entry := range q.Entries {
		names[entry.ID] = labels[entry.ID] + " " + entry.Name
	}
	base, views := s.str("server", "base_path"), make([]queueEntryView, 0, len(q.Entries))
	for _, entry := range q.Entries {
		views = append(views, queueEntryView{entry, labels[entry.ID], last[entry.ID], facts.when(entry, names), map[string]string{"raw": base + "/api/queue/" + entry.ID + "/raw"}})
	}
	return views
}
func (e *engine) queueEntryViewOf(s *settings, q *queueState, id string) (queueEntryView, bool) {
	for _, view := range e.queueEntryViews(s, q) {
		if view.ID == id {
			return view, true
		}
	}
	return queueEntryView{}, false
}
func (e *engine) queueView(s *settings, q *queueState) queueListView {
	chains := make([]queueChainView, 0, len(q.Chains))
	for _, chain := range q.Chains {
		view := queueChainView{ID: chain, Entries: []string{}}
		for _, entry := range q.Entries {
			if entry.Chain == chain {
				view.Entries = append(view.Entries, entry.ID)
			}
		}
		chains = append(chains, view)
	}
	waiting, runs := byNameCounts(context.Background(), s, q, e.currentSources().byID[defaultSourceID])
	return queueListView{
		Revision: q.Revision, Chains: chains, Entries: e.queueEntryViews(s, q), Steps: e.pickableSteps(q),
		ByName: map[string]any{"source": "", "waiting": waiting, "runs": runs},
	}
}
