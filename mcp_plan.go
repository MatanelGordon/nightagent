package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"
)

// A change takes two calls. night_plan prepares it, says what would happen and
// keeps it here; night_confirm does exactly that, once. The plan is the only way
// to a change, so whoever wrote it, a person can read it first.

const (
	planLasts     = 15 * time.Minute
	plansOfToken  = 16
	plansBytes    = 32 << 20 // of all plans together: their prompts and files
	confirmWithin = 2 * time.Minute
)

// plannedChange is one prepared change. do carries it out with what the plan
// pinned, and refuses when that is no longer so.
type plannedChange struct {
	id, digest, action string
	made               time.Time
	bytes              int
	steps, warnings    []string
	do                 func(context.Context) (map[string]any, error)

	running chan struct{} // set while it is carried out, closed after it
	spent   bool
	result  map[string]any
	err     error
}

type planStore struct {
	mu    sync.Mutex
	now   func() time.Time
	plans map[string]*plannedChange
}

func newPlanStore() *planStore {
	return &planStore{now: time.Now, plans: map[string]*plannedChange{}}
}

// keep stores a change under a new ID. The oldest plans of the same token make
// room; those of others do not.
func (p *planStore) keep(change *plannedChange) error {
	id := make([]byte, 12)
	if _, err := rand.Read(id); err != nil {
		return err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.now()
	bytes, own := change.bytes, []*plannedChange{}
	for key, old := range p.plans {
		if now.Sub(old.made) >= planLasts && old.running == nil {
			delete(p.plans, key)
			continue
		}
		bytes += old.bytes
		if old.digest == change.digest && old.running == nil && !old.spent { // A spent one holds only its result.
			own = append(own, old)
		}
	}
	slices.SortFunc(own, func(a, b *plannedChange) int { return a.made.Compare(b.made) })
	for _, old := range own {
		if len(own) < plansOfToken && bytes <= plansBytes {
			break
		}
		bytes -= old.bytes
		own = own[1:]
		delete(p.plans, old.id)
	}
	if bytes > plansBytes {
		return toolFail("too_large", "Confirm the other plans first, or send fewer files.", "The open plans hold too much data.")
	}
	change.id, change.made = "plan-"+hex.EncodeToString(id), now
	p.plans[change.id] = change
	return nil
}

var errNoPlan = toolFail("no_plan", "Look with night_look whether the change was made. If not, call night_plan again.", "There is no such plan. A plan lasts 15 minutes and is gone after a restart.")

// claim gives a plan to one caller. When another call carries it out, or did,
// done is what to wait for.
func (p *planStore) claim(id, digest string) (change *plannedChange, done <-chan struct{}, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	change = p.plans[id]
	if change == nil || change.digest != digest || p.now().Sub(change.made) >= planLasts && change.running == nil && !change.spent {
		return nil, nil, errNoPlan
	}
	if change.running != nil {
		return change, change.running, nil
	}
	if change.spent {
		over := make(chan struct{})
		close(over)
		return change, over, nil
	}
	change.running = make(chan struct{})
	return change, nil, nil
}

// settle keeps the outcome. A change that was refused only for a moment can be
// confirmed again.
func (p *planStore) settle(change *plannedChange, result map[string]any, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	var issue *scheduleError
	change.spent = !errors.As(err, &issue) || !issue.Retryable
	change.result, change.err = result, err
	if change.spent {
		change.do, change.bytes = nil, 0 // its prompts and files are not needed any more
	}
	close(change.running)
	change.running = nil
}

func (p *planStore) outcome(change *plannedChange) (map[string]any, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return change.result, change.err
}

// planKinds are the actions with the arguments that fit each.
var planKinds = map[string][]string{
	"add":    {"name", "content", "files", "source", "file", "run", "step", "after", "requires_success"},
	"remove": {"entry"},
	"start":  {},
	"rerun":  {"run", "step"},
	"pause":  {"run"},
	"resume": {"run"},
	"cancel": {"run", "step"},
}

var planActions = []string{"add", "remove", "start", "rerun", "pause", "resume", "cancel"}

type planArgs struct {
	Action  string     `json:"action"`
	Name    string     `json:"name"`
	Content *string    `json:"content"`
	Files   []planFile `json:"files"`
	Source  string     `json:"source"`
	File    string     `json:"file"`
	Run     string     `json:"run"`
	Step    string     `json:"step"`
	Entry   string     `json:"entry"`
	After   []string   `json:"after"`
	// RequiresSuccess is nil when the call leaves it to the prompt.
	RequiresSuccess *bool `json:"requires_success"`
}

type planFile struct {
	Path   string  `json:"path"`
	Text   *string `json:"text"`
	Base64 *string `json:"base64"`
}

const (
	planContentChars = 1_000_000
	planFilesMost    = 50
)

func filesArg() map[string]any {
	return listArg("Files that travel with content", planFilesMost, map[string]any{
		"type": "object", "required": []string{"path"}, "additionalProperties": false,
		"properties": map[string]any{"path": textArg("Relative path"), "text": longTextArg("Text", 3<<20), "base64": longTextArg("Or bytes as base64", 4<<20)},
	})
}

var planTool = &mcpTool{
	name: "night_plan", title: "Plan a change", writes: true, needs: []string{"action"},
	about: `Prepare one change and say what it would do. Changes nothing; night_confirm does it. add: put a prompt in the chain, from name + content (Markdown, with files), source + file, or run + step of a past prompt; after = entries it waits for; it also runs after one of them failed, unless requires_success is true. remove: entry. start: run what can run of the chain now, also outside the working hours. rerun: run a past prompt again at once (run, and step unless all). pause, resume: run. cancel: run + step. An added prompt starts by itself when its turn comes in the working hours; the plan says when.`,
	args: map[string]any{
		"action":  choiceArg("", planActions...),
		"name":    textArg("File name for the prompt, such as fix-login.md"),
		"content": longTextArg("The whole prompt as Markdown", planContentChars),
		"files":   filesArg(),
		"source":  textArg("Source ID of a waiting file"),
		"file":    textArg("Its file name"),
		"run":     textArg(`Run ID, or "latest"`),
		"step":    textArg("Step name of that run"),
		"entry":   textArg("Entry ID or label"),
		"after":   listArg("Entries of the chain (ID or label) that must finish first; several prompts may wait for the same one and then run side by side. Default: none", 26, textArg("")),
		// The words of requires_success are those of docs/MCP.md.
		"requires_success": map[string]any{"type": "boolean", "description": requiresSuccessArg},
	},
	hints: map[string]any{"readOnlyHint": true, "openWorldHint": false},
	run: func(c *mcpCall, raw json.RawMessage) (any, error) {
		args, err := planArgsOf(raw)
		if err != nil {
			return nil, err
		}
		change, err := c.plan(c.ctx, args)
		if err != nil {
			return nil, err
		}
		return change.view(), nil
	},
}

func planArgsOf(raw json.RawMessage) (planArgs, error) {
	var args planArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return args, badArgument("The arguments could not be read.")
	}
	return args, onlyArgs(raw, "action", args.Action, planKinds[args.Action])
}

// onlyArgs refuses the arguments that do not fit what was chosen, since the
// caller would take the answer for something else.
func onlyArgs(raw json.RawMessage, chooser, chosen string, fits []string) error {
	given := map[string]json.RawMessage{}
	if err := json.Unmarshal(raw, &given); err != nil {
		return badArgument("The arguments could not be read.")
	}
	for _, name := range keysOfRaw(given) {
		if name == chooser || slices.Contains(fits, name) {
			continue
		}
		if len(fits) == 0 {
			return badArgument("%s=%s takes no %s.", chooser, chosen, name)
		}
		return badArgument("%s=%s takes no %s. It takes %s.", chooser, chosen, name, strings.Join(fits, ", "))
	}
	return nil
}

// plan prepares a change and keeps it for the token of this call.
func (c *mcpCall) plan(ctx context.Context, args planArgs) (*plannedChange, error) {
	change, err := c.e.prepareChange(ctx, args)
	if err != nil {
		return nil, err
	}
	change.action, change.digest = args.Action, c.caller.digest
	return change, c.e.mcp.plans.keep(change)
}

func (change *plannedChange) view() map[string]any {
	view := map[string]any{"plan": change.id, "expires": change.made.Add(planLasts).UTC().Format(time.RFC3339), "would": change.steps, "next": "Show this to the user. Then night_confirm with this plan does it."}
	if len(change.warnings) > 0 {
		view["warnings"] = change.warnings
	}
	return view
}

var confirmTool = &mcpTool{
	name: "night_confirm", title: "Do a planned change", writes: true, needs: []string{"plan"},
	about: `Do the change that night_plan or night_ask prepared, exactly as shown. Refused when something changed since. Confirming the same plan twice does it once and returns the same result. The returned cursor lets night_wait go on from before the change.`,
	args:  map[string]any{"plan": textArg("The plan ID")},
	hints: map[string]any{"readOnlyHint": false, "destructiveHint": true, "idempotentHint": true, "openWorldHint": false},
	run: func(c *mcpCall, raw json.RawMessage) (any, error) {
		var args struct {
			Plan string `json:"plan"`
		}
		if err := json.Unmarshal(raw, &args); err != nil {
			return nil, badArgument("The arguments could not be read.")
		}
		return c.confirm(args.Plan)
	},
}

func (c *mcpCall) confirm(id string) (any, error) {
	plans := c.e.mcp.plans
	change, done, err := plans.claim(id, c.caller.digest)
	if err != nil {
		return nil, err
	}
	if done != nil {
		select {
		case <-done:
		case <-c.ctx.Done():
			return nil, nil
		}
		result, err := plans.outcome(change)
		if err != nil {
			return nil, err
		}
		again := map[string]any{"repeated": true}
		for key, value := range result {
			again[key] = value
		}
		return again, nil
	}
	// A client that goes away in the middle must not leave half a change.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(c.ctx), confirmWithin)
	defer cancel()
	cursor := events.feed.cursor()
	result, err := map[string]any(nil), error(errMCPRevoked)
	if c.caller.stillValid(c.settings()) { // It may have been taken back while the request was on its way.
		result, err = change.do(ctx)
	}
	if err == nil {
		result["done"], result["cursor"] = change.action, cursor
		data := fields{"action": change.action}
		at := where{}
		if run, ok := result["run"].(string); ok {
			at.Run = run
		}
		if entry, ok := result["entry"].(string); ok {
			data["entry"] = entry
		}
		c.changed = true
		events.emit(mcpConfirmed, at, "A session made a change over MCP: "+change.action, data)
	}
	plans.settle(change, result, err)
	return result, err
}

// errPlanChanged is a confirm that came too late.
func errPlanChanged(what string) *toolError {
	return toolFail("plan_changed", "Call night_plan again and show the user the new plan.", "Nothing was done, because %s since the plan was made.", what)
}
