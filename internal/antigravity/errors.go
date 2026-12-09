package antigravity

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

// Kind is what an error agy answered a request with comes to, for what the bridge does and says about it.
type Kind int

const (
	// KindOther is any error the bridge has no word for.
	KindOther Kind = iota
	// KindTransient is agy's NOT_FOUND (code 404) with an Error ID: its service lost the request, the next one goes.
	KindTransient
	// KindQuota is the account's quota or rate limit.
	KindQuota
	// KindAuth is an agy that is not logged in on this machine (ACP's auth_required).
	KindAuth
	// KindNoSession is a session id agy does not have (resume or load of a session it never had or dropped).
	KindNoSession
)

// RPCError is one JSON-RPC error agy sent.
type RPCError struct {
	Method  string          `json:"-"`
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
	Kind    Kind            `json:"-"`
	// ID is the Error ID agy names in the error, empty when it names none.
	ID string `json:"-"`
}

// ACP's own codes.
const (
	codeAuthRequired    = -32000
	codeSessionNotFound = -32002
	codeMethodNotFound  = -32601
)

var errorID = regexp.MustCompile(`(?i)error[ _-]?id["']?\s*[:=]?\s*["']?([A-Za-z0-9][A-Za-z0-9_-]{3,})`)

// ParseError reads the error agy answered method with and says what it comes to.
func ParseError(method string, raw json.RawMessage) *RPCError {
	e := &RPCError{Method: method}
	if err := json.Unmarshal(raw, e); err != nil || e.Message == "" && e.Code == 0 {
		e.Message = string(raw)
	}

	text := strings.ToLower(e.Message + " " + string(e.Data))
	if m := errorID.FindStringSubmatch(e.Message + " " + string(e.Data)); m != nil {
		e.ID = m[1]
	}

	switch {
	case e.Code == codeAuthRequired || containsAny(text, "auth_required", "authentication required", "unauthenticated",
		"not logged in", "not authenticated", "login required"):
		e.Kind = KindAuth
	case e.Code == codeSessionNotFound || strings.Contains(text, "session not found"):
		e.Kind = KindNoSession
	case e.Code == 429 || containsAny(text, "resource_exhausted", "quota", "rate limit", "rate-limit", "ratelimit",
		"too many requests"):
		e.Kind = KindQuota
	case e.Code == 404 || containsAny(text, "not_found", "code 404", `"code":404`):
		e.Kind = KindTransient
	}

	return e
}

func containsAny(s string, subs ...string) bool {
	for _, sub := range subs {
		if strings.Contains(s, sub) {
			return true
		}
	}

	return false
}

func (e *RPCError) Error() string {
	msg := fmt.Sprintf("agy %s: %s", e.Method, e.Message)
	if e.Code != 0 {
		msg = fmt.Sprintf("agy %s: %s (code %d)", e.Method, e.Message, e.Code)
	}

	if hint := e.Hint(); hint != "" {
		msg += "; " + hint
	}

	return msg
}

// Hint is what the owner can do about the error, empty when there is nothing to say.
func (e *RPCError) Hint() string {
	switch e.Kind {
	case KindTransient:
		return "agy's service lost the request (a transient NOT_FOUND); the next line tries again"
	case KindQuota:
		return "the account's Antigravity quota or rate limit is reached; agy usage says when it resets"
	case KindAuth:
		return "agy is not logged in on this machine: run agy once in a terminal and log in, then start the role again"
	case KindNoSession:
		return "agy has no such session: start the role fresh (zmina restart without --continue)"
	}

	return ""
}
