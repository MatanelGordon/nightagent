package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

// nightagent mcp: a client that starts its MCP servers as local commands reaches
// a NightAgent elsewhere through it. Each line of standard input is one message
// that goes to /mcp, and each message that comes back is one line of standard
// output. It needs no configuration file and keeps nothing.

const (
	bridgeDial  = 15 * time.Second
	bridgeQuiet = 3 * time.Minute // a connection without a sign of life is dead: the service sends one every 20 seconds
	bridgeEnd   = 2 * time.Second // what is still open when the input ends may finish
	bridgeWait  = time.Second     // before the first new try of a channel; it doubles
	bridgeMost  = time.Minute
	bridgeUsage = "Usage: nightagent mcp --url https://HOST/mcp --token-file PATH [--channel [--events NAME,NAME]]"
)

type mcpBridge struct {
	url, tokenFile string
	client         *http.Client
	channel        []string // the events for a Claude Code channel, or nil
	quiet          time.Duration
	log            io.Writer

	write sync.Mutex
	out   io.Writer

	mu      sync.Mutex
	version string                        // what initialize settled on, for the clients before 2026-07-28
	open    map[string]context.CancelFunc // by the ID of the request
	calls   sync.WaitGroup
}

func runMCPBridge(ctx context.Context, args []string, in io.Reader, out, log io.Writer) error {
	flags := flag.NewFlagSet("mcp", flag.ContinueOnError)
	flags.SetOutput(log)
	address := flags.String("url", "", "address of NightAgent, such as https://night.example.com")
	file := flags.String("token-file", "", "file with the access token from Settings, Connect an AI")
	channel := flags.Bool("channel", false, "also push events into the running Claude Code session (research preview)")
	names := flags.String("events", "step_finished,run_finished,start_failed", "events to push with --channel")
	flags.Usage = func() {
		_, _ = fmt.Fprintln(log, bridgeUsage)
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() > 0 || *address == "" || *file == "" {
		flags.Usage()
		return errors.New("nightagent mcp needs --url and --token-file")
	}
	target, err := bridgeURL(*address)
	if err != nil {
		return err
	}
	b := newMCPBridge(target.String(), *file, out, log)
	if *channel {
		if b.channel, err = channelEvents(*names); err != nil {
			return err
		}
	}
	if _, err = b.token(); err != nil {
		return err
	}
	if target.Scheme == "http" && !loopbackHost(target.Hostname()) {
		_, _ = fmt.Fprintln(log, "nightagent mcp: the address is plain http, so everyone on the way can read the token. Use https or a private network such as a VPN.")
	}
	return b.serve(ctx, in)
}

func newMCPBridge(target, tokenFile string, out, log io.Writer) *mcpBridge {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DialContext = (&net.Dialer{Timeout: bridgeDial, KeepAlive: 30 * time.Second}).DialContext
	return &mcpBridge{
		url: target, tokenFile: tokenFile, out: out, log: log, quiet: bridgeQuiet, open: map[string]context.CancelFunc{},
		// The token goes to the address that was given and to no other.
		client: &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	}
}

// bridgeURL is the address of the endpoint, also when only that of the page is given.
func bridgeURL(text string) (*url.URL, error) {
	target, err := url.Parse(strings.TrimSpace(text))
	if err != nil || target.Host == "" || target.Scheme != "http" && target.Scheme != "https" {
		return nil, errors.New("--url must be an http or https address, such as https://night.example.com/mcp")
	}
	if target.User != nil || target.RawQuery != "" || target.Fragment != "" {
		return nil, errors.New("--url must have no user name, query or fragment; the token belongs in --token-file")
	}
	if target.Path = strings.TrimRight(target.Path, "/"); !strings.HasSuffix(target.Path, "/mcp") {
		target.Path += "/mcp"
	}
	return target, nil
}

func loopbackHost(host string) bool {
	ip := net.ParseIP(host)
	return host == "localhost" || ip != nil && ip.IsLoopback()
}

// token reads the file for every request, so that a new token needs no restart.
func (b *mcpBridge) token() (string, error) {
	raw, err := os.ReadFile(b.tokenFile)
	if err != nil {
		return "", fmt.Errorf("the token file cannot be read: %w", err)
	}
	token := strings.TrimSpace(string(raw))
	if token == "" || strings.ContainsAny(token, " \t\r\n") {
		return "", fmt.Errorf("the token file %s must hold the token and nothing else", b.tokenFile)
	}
	return token, nil
}

// serve carries messages until the input ends or the context does.
func (b *mcpBridge) serve(ctx context.Context, in io.Reader) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	lines, failed := make(chan []byte), make(chan error, 1)
	go func() {
		reader := bufio.NewReaderSize(in, 64<<10)
		for {
			line, err := bridgeLine(reader)
			if len(line) > 0 {
				select {
				case lines <- line:
				case <-ctx.Done():
					return
				}
			}
			if err != nil {
				failed <- err
				return
			}
		}
	}()
	for {
		select {
		case line := <-lines:
			b.take(ctx, line)
		case err := <-failed:
			ended := make(chan struct{})
			go func() { b.calls.Wait(); close(ended) }()
			select {
			case <-ended:
			case <-time.After(bridgeEnd):
			case <-ctx.Done():
			}
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		case <-ctx.Done():
			return nil
		}
	}
}

// bridgeLine reads one line. Of one that is too long it keeps enough to be
// refused by the service's own limit.
func bridgeLine(reader *bufio.Reader) ([]byte, error) {
	var line []byte
	for {
		part, err := reader.ReadSlice('\n')
		if len(line) <= maxMCPBytes {
			line = append(line, part...)
		}
		if err != bufio.ErrBufferFull {
			return bytes.TrimSpace(line), err
		}
	}
}

// bridgeCall is what the bridge reads of a message; the rest is the service's.
type bridgeCall struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params struct {
		Name      string                     `json:"name"`
		URI       string                     `json:"uri"`
		Meta      map[string]json.RawMessage `json:"_meta"`
		RequestID json.RawMessage            `json:"requestId"`
	} `json:"params"`
}

func (b *mcpBridge) take(ctx context.Context, line []byte) {
	var call bridgeCall
	if err := json.Unmarshal(line, &call); err != nil {
		b.refuse(nil, mcpParseError, "The line is not one JSON-RPC message.")
		return
	}
	switch {
	case call.Method == "notifications/cancelled":
		b.mu.Lock()
		if cancel := b.open[string(call.Params.RequestID)]; cancel != nil {
			cancel()
		}
		b.mu.Unlock()
		return
	case call.Method == "notifications/initialized" && b.channel != nil:
		b.calls.Go(func() { b.push(ctx) })
		return
	case len(call.ID) == 0: // The service does nothing with any other notification.
		return
	case b.channel != nil && call.Method == "server/discover":
		// A channel exists in the handshake before 2026-07-28 only. This answer
		// makes a client fall back to it.
		b.refuse(call.ID, mcpNoMethod, "A channel begins with initialize.")
		return
	}
	ctx, cancel := context.WithCancel(ctx)
	id := string(call.ID)
	b.mu.Lock()
	b.open[id] = cancel
	b.mu.Unlock()
	b.calls.Go(func() {
		defer func() {
			b.mu.Lock()
			delete(b.open, id)
			b.mu.Unlock()
			cancel()
		}()
		answered := false
		err := b.ask(ctx, call, line, func(message []byte) {
			if ctx.Err() != nil {
				return
			}
			var kind bridgeCall
			answer := json.Unmarshal(message, &kind) == nil && kind.Method == ""
			if answer && call.Method == "initialize" {
				message = b.initialized(message)
			}
			answered = answered || answer
			b.say(message)
		})
		if ctx.Err() == nil && !answered {
			if err == nil {
				err = errors.New("the connection to NightAgent ended before its answer. Look at the present state, then call again")
			}
			b.refuse(call.ID, mcpInternal, err.Error())
		}
	})
}

// ask posts one message and gives tell every message that comes back.
func (b *mcpBridge) ask(ctx context.Context, call bridgeCall, body []byte, tell func([]byte)) error {
	token, err := b.token()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, b.url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	h := request.Header
	h.Set("Authorization", "Bearer "+token)
	h.Set("Content-Type", "application/json")
	h.Set("Accept", "application/json, text/event-stream")
	h.Set("User-Agent", "nightagent-mcp/"+version)
	b.describe(h, call)
	alive := time.AfterFunc(b.quiet, cancel)
	defer alive.Stop()
	response, err := b.client.Do(request)
	if err != nil {
		return fmt.Errorf("NightAgent cannot be reached at %s: %w", b.url, bridgeCause(err))
	}
	defer func() { _ = response.Body.Close() }()
	answer := &livingReader{response.Body, func() { alive.Reset(b.quiet) }}
	kind, _, _ := strings.Cut(response.Header.Get("Content-Type"), ";")
	switch strings.TrimSpace(kind) {
	case "text/event-stream":
		return bridgeEvents(answer, tell)
	case "application/json":
		raw, err := io.ReadAll(answer)
		if err != nil {
			return fmt.Errorf("the answer of NightAgent was cut off: %w", bridgeCause(err))
		}
		message, err := compactLine(raw)
		if err == nil {
			// An error from before the message was read names no request.
			if refused := bytes.TrimSpace(raw); bytes.Contains(refused, []byte(`"id":null`)) {
				message = withID(message, call.ID)
			}
			tell(message)
		}
		return err
	}
	text, _ := io.ReadAll(io.LimitReader(answer, 500))
	return fmt.Errorf("NightAgent answered %d: %s", response.StatusCode, strings.TrimSpace(string(text)))
}

// describe sets the headers that repeat a part of the message.
func (b *mcpBridge) describe(h http.Header, call bridgeCall) {
	var asked string
	if json.Unmarshal(call.Params.Meta[mcpMetaVersion], &asked) != nil || asked == "" {
		b.mu.Lock()
		defer b.mu.Unlock()
		if b.version != "" && call.Method != "initialize" {
			h.Set("MCP-Protocol-Version", b.version)
		}
		return
	}
	h.Set("MCP-Protocol-Version", asked)
	h.Set("Mcp-Method", mcpHeaderValue(call.Method))
	switch mcpNamed[call.Method] {
	case "name":
		h.Set("Mcp-Name", mcpHeaderValue(call.Params.Name))
	case "uri":
		h.Set("Mcp-Name", mcpHeaderValue(call.Params.URI))
	}
}

// initialized keeps the version of a handshake, and declares the channel in it.
func (b *mcpBridge) initialized(message []byte) []byte {
	var answer struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Result  map[string]any  `json:"result,omitempty"`
		Error   json.RawMessage `json:"error,omitempty"`
	}
	if err := json.Unmarshal(message, &answer); err != nil || answer.Result == nil {
		return message
	}
	b.mu.Lock()
	b.version, _ = answer.Result["protocolVersion"].(string)
	b.mu.Unlock()
	if b.channel == nil {
		return message
	}
	declareChannel(answer.Result)
	return encodeJSON(answer, false)
}

func (b *mcpBridge) say(message []byte) {
	b.write.Lock()
	defer b.write.Unlock()
	if _, err := b.out.Write(append(message, '\n')); err != nil {
		_, _ = fmt.Fprintln(b.log, "nightagent mcp: the client does not read any more:", err)
	}
}

func (b *mcpBridge) refuse(id json.RawMessage, code int, message string) {
	b.say((&mcpRequest{ID: id}).refusal(&mcpError{Code: code, Message: message}))
}

// livingReader tells of every read that brought something.
type livingReader struct {
	io.Reader
	alive func()
}

func (r *livingReader) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	if n > 0 {
		r.alive()
	}
	return n, err
}

// bridgeCause leaves the address out, which the messages name already.
func bridgeCause(err error) error {
	var wrapped *url.Error
	if errors.As(err, &wrapped) {
		err = wrapped.Err
	}
	if errors.Is(err, context.Canceled) {
		return errors.New("it gave no sign of life")
	}
	return err
}

// bridgeEvents reads an event stream and gives tell the message of each event.
func bridgeEvents(stream io.Reader, tell func([]byte)) error {
	reader := bufio.NewReaderSize(stream, 64<<10)
	var data []byte
	for {
		line, err := reader.ReadBytes('\n')
		line = bytes.TrimRight(line, "\r\n")
		if text, ok := bytes.CutPrefix(line, []byte("data:")); ok {
			data = append(append(data, bytes.TrimPrefix(text, []byte(" "))...), '\n')
		} else if len(line) == 0 && err == nil && len(data) > 0 {
			message, issue := compactLine(data)
			if issue != nil {
				return issue
			}
			tell(message)
			data = nil
		}
		if errors.Is(err, io.EOF) {
			return nil
		} else if err != nil {
			return fmt.Errorf("the connection to NightAgent broke: %w", bridgeCause(err))
		}
	}
}

// compactLine is a JSON value without line breaks.
func compactLine(raw []byte) ([]byte, error) {
	var line bytes.Buffer
	if err := json.Compact(&line, raw); err != nil {
		return nil, errors.New("NightAgent gave an answer that is not JSON. Is this its address?")
	}
	return line.Bytes(), nil
}

func withID(message []byte, id json.RawMessage) []byte {
	fields := map[string]json.RawMessage{}
	if err := json.Unmarshal(message, &fields); err != nil || string(fields["id"]) != "null" {
		return message
	}
	fields["id"] = id
	return encodeJSON(fields, false)
}
