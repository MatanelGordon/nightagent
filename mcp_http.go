package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// The MCP endpoint, /mcp below server.base_path: who may enter, one message in,
// and its answer as JSON or as an event stream.

const (
	maxMCPBytes     = 4 << 20
	mcpWriteTimeout = 30 * time.Second // a client that reads nothing for this long is gone
	mcpListTTL      = 60_000           // ms a client may keep the lists
)

// mcpHeartbeat is how often a stream with nothing to say shows that it is alive.
// Tests shorten it.
var mcpHeartbeat = 20 * time.Second

// mcpInstructions are what a model reads before it uses the tools.
const mcpInstructions = `NightAgent runs Markdown prompts by itself, mostly at night. Use the night_ tools to see runs, answers and reports, to be told when one finishes, and to add prompts; night_ask takes plain words.
Prompts wait in sources (the inbox is "default"). Adding one copies it into the chain, and from there it starts by itself when its turn comes in the working hours. A run takes what can start; each prompt becomes a step with an answer and, later, a report.
night_wait returns when a step or run finishes. Pass the cursor it returned to go on. It can wait for hours when your client shows progress.
Changes take two calls: night_plan shows what would happen, night_confirm does it. Show the plan to the user before you confirm.`

// mcpServer is what the endpoint keeps between requests.
type mcpServer struct {
	gate  *mcpGate
	plans *planStore
	asks  askGate
}

func newMCPServer() *mcpServer { return &mcpServer{gate: newMCPGate(), plans: newPlanStore()} }

// mcpCall is one request that was let in.
type mcpCall struct {
	e      *engine
	w      http.ResponseWriter
	ctx    context.Context // ends with the client and with the service
	req    *mcpRequest
	caller mcpCaller

	leave   func() // ends the count of this request
	release func() // and of its subscription

	accepts   bool // the client takes an event stream
	streaming bool // one was begun
	notes     int  // progress notes so far
	changed   bool // something was done, so the caller must learn of it
}

func (e *engine) serveMCP(w *answerWriter, r *http.Request, s *settings) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if !s.flag("mcp", "enabled") {
		http.Error(w, "MCP is switched off. Switch it on in NightAgent under Settings, Connect an AI.", http.StatusNotFound)
		return
	}
	if !ownOrigin(r) {
		http.Error(w, "This request comes from another site.", http.StatusForbidden)
		return
	}
	caller, sent := mcpCallerOf(s, r)
	if caller.digest == "" {
		if sent {
			address := remoteHost(r)
			events.emit(loginRefused, where{}, "A wrong access token was sent from "+address, fields{"address": address, "err": "wrong access token"})
		}
		w.Header().Set("WWW-Authenticate", `Bearer realm="NightAgent"`)
		http.Error(w, "Send the access token as Authorization: Bearer. NightAgent makes one under Settings, Connect an AI.", http.StatusUnauthorized)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "This endpoint takes POST only.", http.StatusMethodNotAllowed)
		return
	}
	if kind, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || kind != "application/json" {
		http.Error(w, "application/json required", http.StatusUnsupportedMediaType)
		return
	}
	leave, wait, err := e.mcp.gate.enter(caller.digest)
	if err != nil {
		w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
		writeMCP(w, http.StatusTooManyRequests, (*mcpRequest)(nil).refusal(mcpFail(http.StatusTooManyRequests, mcpExhausted, "%s", err.Error())))
		return
	}
	defer leave()
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxMCPBytes))
	if err != nil {
		issue := mcpFail(http.StatusBadRequest, mcpParseError, "The request could not be read.")
		if tooLarge := new(http.MaxBytesError); errors.As(err, &tooLarge) {
			issue = mcpFail(http.StatusRequestEntityTooLarge, mcpInvalidRequest, "The request is over %d MiB.", maxMCPBytes>>20)
		}
		writeMCP(w, issue.Status, (*mcpRequest)(nil).refusal(issue))
		return
	}
	req, err := parseMCP(body, r.Header)
	if issue := new(mcpError); errors.As(err, &issue) {
		writeMCP(w, issue.Status, req.refusal(issue))
		return
	}
	if req.notification() {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	go func() {
		select {
		case <-e.stop:
			cancel()
		case <-ctx.Done():
		}
	}()
	c := &mcpCall{e: e, w: w, ctx: ctx, req: req, caller: caller, leave: leave, release: func() {}, accepts: strings.Contains(r.Header.Get("Accept"), "text/event-stream")}
	defer func() { c.release() }()
	if !caller.stillValid(c.settings()) { // The body can take its time.
		c.finish(nil, errMCPTokenGone)
		return
	}
	result, err := c.dispatch()
	if err == nil && !c.changed && !c.ended(result) && !caller.stillValid(c.settings()) {
		result, err = nil, errMCPTokenGone
	}
	c.finish(result, err)
}

// ended says whether a result carries nothing of NightAgent: a refusal, or the
// end of a subscription, which says by itself that the token is gone.
func (c *mcpCall) ended(result map[string]any) bool {
	return result == nil || result["isError"] == true || c.req.Method == "events/stream" || c.req.Method == "subscriptions/listen"
}

func writeMCP(w http.ResponseWriter, status int, message []byte) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(message)
}

// dispatch runs the method of a request. No result and no error means that the
// client went away or that the service stops.
func (c *mcpCall) dispatch() (map[string]any, error) {
	switch method := c.req.Method; {
	case c.req.legacy && method == "initialize":
		return c.initialize()
	case c.req.legacy && method == "ping":
		return map[string]any{}, nil
	case !c.req.legacy && method == "server/discover":
		return map[string]any{"supportedVersions": mcpVersions, "capabilities": mcpCapabilities(false), "instructions": mcpInstructions, "ttlMs": mcpListTTL, "cacheScope": "private"}, nil
	case method == "tools/list":
		return map[string]any{"tools": c.toolList(), "ttlMs": mcpListTTL, "cacheScope": "private"}, nil
	case method == "tools/call":
		return c.callTool()
	case method == "resources/list":
		return map[string]any{"resources": c.e.resourceList(), "ttlMs": 0, "cacheScope": "private"}, nil
	case method == "resources/templates/list":
		return map[string]any{"resourceTemplates": resourceTemplates(), "ttlMs": mcpListTTL, "cacheScope": "private"}, nil
	case method == "resources/read":
		return c.readResource()
	case c.req.legacy:
	case method == "subscriptions/listen":
		return c.listen()
	case method == "events/list":
		return map[string]any{"events": eventTypes()}, nil
	case method == "events/poll":
		return c.eventsPoll()
	case method == "events/stream":
		return c.eventsStream()
	}
	return nil, c.noMethod()
}

func (c *mcpCall) noMethod() error {
	status := http.StatusNotFound
	if c.req.legacy { // A 404 told the clients of earlier versions that their session ended.
		status = http.StatusOK
	}
	return mcpFail(status, mcpNoMethod, "NightAgent does not know the method %q.", c.req.Method)
}

// mcpCapabilities are what the server can do. Subscriptions and events came
// with 2026-07-28.
func mcpCapabilities(legacy bool) map[string]any {
	if legacy {
		return map[string]any{"tools": map[string]any{}, "resources": map[string]any{}}
	}
	return map[string]any{
		"tools": map[string]any{}, "resources": map[string]any{"subscribe": true, "listChanged": true},
		"extensions": map[string]any{mcpEventsExtension: map[string]any{}},
	}
}

// initialize answers the handshake of the versions before 2026-07-28. No
// session is kept, so it only settles the version.
func (c *mcpCall) initialize() (map[string]any, error) {
	var params struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	if err := json.Unmarshal(c.req.Params, &params); err != nil || params.ProtocolVersion == "" {
		return nil, mcpFail(http.StatusBadRequest, mcpInvalidParams, "initialize needs protocolVersion.")
	}
	chosen := mcpVersions[1]
	for _, known := range mcpVersions[1:] {
		if known == params.ProtocolVersion {
			chosen = known
		}
	}
	return map[string]any{"protocolVersion": chosen, "capabilities": mcpCapabilities(true), "serverInfo": mcpServerInfo(), "instructions": mcpInstructions}, nil
}

// settings are those of now, not of when the request came.
func (c *mcpCall) settings() *settings {
	c.e.mu.Lock()
	defer c.e.mu.Unlock()
	return c.e.s
}

// stream begins an event stream, if the client takes one. From then on the
// answer is its last event.
func (c *mcpCall) stream() bool {
	if c.streaming || !c.accepts {
		return c.streaming
	}
	h := c.w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store, no-transform")
	h.Set("X-Accel-Buffering", "no") // a proxy such as nginx would hold the events back
	c.w.WriteHeader(http.StatusOK)
	c.streaming = true
	return c.flush() == nil
}

// send writes one message to the stream. It fails when the client is gone or
// its token was taken back.
func (c *mcpCall) send(message []byte) error {
	if err := c.ctx.Err(); err != nil {
		return err
	}
	if !c.caller.stillValid(c.settings()) {
		return errMCPRevoked
	}
	return c.write(message)
}

var (
	errMCPRevoked   = errors.New("this access token is no longer valid")
	errMCPTokenGone = mcpFail(http.StatusUnauthorized, mcpForbidden, "This access token was taken back. Ask the user for the new one.")
	errMCPGone      = errors.New("the client went away")
)

// subscribe moves a request from the open ones to the subscriptions.
func (c *mcpCall) subscribe() error {
	release, err := c.e.mcp.gate.hold(c.caller.digest)
	if err != nil {
		return err
	}
	c.release = release
	c.leave()
	return nil
}

func (c *mcpCall) write(message []byte) error {
	// Not every writer has deadlines; the tests' has none.
	_ = http.NewResponseController(c.w).SetWriteDeadline(time.Now().Add(mcpWriteTimeout))
	if _, err := fmt.Fprintf(c.w, "event: message\ndata: %s\n\n", message); err != nil {
		return err
	}
	return c.flush()
}

func (c *mcpCall) flush() error {
	if err := http.NewResponseController(c.w).Flush(); err != nil && !errors.Is(err, http.ErrNotSupported) {
		return err
	}
	return nil
}

// progress tells a client that asked for it that the call goes on. Clients take
// it as a sign of life, so that they do not give a long call up.
func (c *mcpCall) progress(message string) error {
	if !c.streaming {
		return nil
	}
	if len(c.req.progress) == 0 {
		return c.comment()
	}
	c.notes++
	return c.send(mcpNote("notifications/progress", map[string]any{"progressToken": c.req.progress, "progress": c.notes, "message": message}))
}

// comment keeps the connection of a stream open without saying anything.
func (c *mcpCall) comment() error {
	if err := c.ctx.Err(); err != nil {
		return err
	}
	if !c.caller.stillValid(c.settings()) {
		return errMCPRevoked
	}
	_ = http.NewResponseController(c.w).SetWriteDeadline(time.Now().Add(mcpWriteTimeout))
	if _, err := io.WriteString(c.w, ": still here\n\n"); err != nil {
		return err
	}
	return c.flush()
}

// finish sends the answer of a call: a JSON body, or the last event of its stream.
func (c *mcpCall) finish(result map[string]any, err error) {
	if result == nil && err == nil { // Written all the same: when the service stops, the client is still there.
		err = mcpFail(http.StatusServiceUnavailable, mcpInternal, "The request ended before NightAgent was done with it.")
	}
	status, message := http.StatusOK, []byte(nil)
	if err == nil {
		message = c.req.answer(result)
	} else {
		issue := new(mcpError)
		if !errors.As(err, &issue) {
			events.emit(requestFailed, where{}, "An MCP request failed: "+err.Error(), fields{"method": c.req.Method, "path": "/mcp", "status": http.StatusInternalServerError, "err": err})
			issue = mcpFail(http.StatusInternalServerError, mcpInternal, "NightAgent could not do this. Its Activity page has the details.")
		}
		status, message = issue.Status, c.req.refusal(issue)
	}
	if !c.streaming {
		writeMCP(c.w, status, message)
		return
	}
	_ = c.write(message)
	_ = http.NewResponseController(c.w).SetWriteDeadline(time.Time{}) // The connection may carry other requests.
}
