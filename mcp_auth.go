package main

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Who may use the MCP endpoint, and how much. It has two tokens of its own, one
// to read and one to read and write, apart from the password of the page. The
// settings hold only their SHA-256: a token has 256 random bits, so nothing is
// gained by a slower hash.

const (
	mcpRequestsPerMinute = 120
	mcpOpenRequests      = 32 // several sessions may share a token
	mcpSubscriptions     = 64 // streams of events, which stay open for as long as a session
)

var mcpTokenPrefixes = map[string]string{"read": "nightagent_ro_", "write": "nightagent_rw_"}

var mcpDigest = regexp.MustCompile(`^[0-9a-f]{64}$`)

func mcpTokenSetting(scope string) string { return scope + "_token_sha256" }

func newMCPToken(scope string) (token, digest string, err error) {
	prefix, known := mcpTokenPrefixes[scope]
	if !known {
		return "", "", fmt.Errorf("the scope of a token is read or write, not %q", scope)
	}
	secret := make([]byte, 32)
	if _, err = rand.Read(secret); err != nil {
		return "", "", fmt.Errorf("make a token: %w", err)
	}
	token = prefix + base64.RawURLEncoding.EncodeToString(secret)
	return token, digestOf(token), nil
}

func digestOf(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// mcpCaller is the token that a request came with. Two sessions with the same
// token are the same caller.
type mcpCaller struct{ scope, digest string }

func (c mcpCaller) writes() bool { return c.scope == "write" }

// mcpCallerOf finds the token of a request among those of the settings. Both
// are always compared, so that the time says nothing.
func mcpCallerOf(s *settings, r *http.Request) (caller mcpCaller, sent bool) {
	scheme, token, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	token = strings.TrimSpace(token)
	if !strings.EqualFold(scheme, "bearer") || token == "" {
		return mcpCaller{}, false
	}
	digest := digestOf(token)
	for _, scope := range []string{"read", "write"} {
		stored := s.str("mcp", mcpTokenSetting(scope))
		if subtle.ConstantTimeCompare([]byte(stored), []byte(digest)) == 1 {
			caller = mcpCaller{scope: scope, digest: digest}
		}
	}
	return caller, true
}

// stillValid says whether the settings know the caller now. A stream asks again
// each time it writes, so that a token taken back ends it.
func (c mcpCaller) stillValid(s *settings) bool {
	return s.flag("mcp", "enabled") && c.digest != "" && s.str("mcp", mcpTokenSetting(c.scope)) == c.digest
}

// ownOrigin says whether a request comes from no page or from this server's own.
func ownOrigin(r *http.Request) bool {
	if r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		return false
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	return err == nil && u.Host != "" && strings.EqualFold(u.Host, r.Host)
}

// mcpGate limits the requests of each token.
type mcpGate struct {
	mu   sync.Mutex
	now  func() time.Time
	uses map[string]*mcpUse
}

type mcpUse struct {
	room float64 // requests that may come at once
	at   time.Time
	open int
	held int // subscriptions
}

func newMCPGate() *mcpGate { return &mcpGate{now: time.Now, uses: map[string]*mcpUse{}} }

var (
	errMCPOpen = mcpFail(http.StatusTooManyRequests, mcpExhausted, "This token already has %d open requests. End a wait or a subscription, then try again.", mcpOpenRequests)
	errMCPHeld = mcpFail(http.StatusOK, mcpExhausted, "This token already has %d subscriptions. End one first.", mcpSubscriptions)
	errMCPRate = mcpFail(http.StatusTooManyRequests, mcpExhausted, "More than %d requests a minute came with this token. Use night_wait instead of asking again and again.", mcpRequestsPerMinute)
)

// enter counts a request in until leave is called. When the token may not send
// one now, wait says how long it should hold back.
func (g *mcpGate) enter(digest string) (leave func(), wait time.Duration, err error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := g.now()
	use := g.uses[digest]
	if use == nil {
		for old, u := range g.uses { // Tokens that were replaced are forgotten.
			if u.open == 0 && u.held == 0 && now.Sub(u.at) > time.Hour {
				delete(g.uses, old)
			}
		}
		use = &mcpUse{room: mcpRequestsPerMinute, at: now}
		g.uses[digest] = use
	}
	const perSecond = mcpRequestsPerMinute / 60.0
	use.room = min(use.room+now.Sub(use.at).Seconds()*perSecond, mcpRequestsPerMinute)
	use.at = now
	if use.open >= mcpOpenRequests {
		return nil, 5 * time.Second, errMCPOpen
	}
	if use.room < 1 {
		return nil, time.Duration((1-use.room)/perSecond*float64(time.Second)) + time.Millisecond, errMCPRate
	}
	use.room--
	use.open++
	return sync.OnceFunc(func() {
		g.mu.Lock()
		defer g.mu.Unlock()
		use.open--
	}), 0, nil
}

// hold counts a subscription until release is called.
func (g *mcpGate) hold(digest string) (release func(), err error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	use := g.uses[digest]
	if use == nil || use.held >= mcpSubscriptions {
		return nil, errMCPHeld
	}
	use.held++
	return sync.OnceFunc(func() {
		g.mu.Lock()
		defer g.mu.Unlock()
		use.held--
	}), nil
}

// validateMCP checks the section mcp of the settings.
func validateMCP(s *settings) error {
	for _, scope := range []string{"read", "write"} {
		if digest := s.str("mcp", mcpTokenSetting(scope)); digest != "" && !mcpDigest.MatchString(digest) {
			return fmt.Errorf("mcp.%s must be the SHA-256 of a token as 64 hexadecimal digits. Make the token on Settings, Connect an AI", mcpTokenSetting(scope))
		}
	}
	if s.str("mcp", "read_token_sha256") != "" && s.str("mcp", "read_token_sha256") == s.str("mcp", "write_token_sha256") {
		return errors.New("mcp.write_token_sha256 must be another token than mcp.read_token_sha256")
	}
	return validateHooks(s.hooks())
}
