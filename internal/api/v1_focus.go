package api

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/itsivali/prague-infrastructure/internal/operations"
)

// Focus modes (operations/focus.go) from the phone, and from iOS Shortcuts:
// an automation "When Work turns on" posts to /focus/shortcut with the
// Focus token, so the iPhone's Focus switches the laptop's. The token can
// do nothing else; it is stored as its SHA-256 and shown once.

const shortcutTokenHeader = "X-Ivali-Focus-Token" // #nosec G101 -- a header name, not a credential

// maxFocusFor bounds a timed Focus (a week).
const maxFocusFor = 7 * 24 * time.Hour

type shortcutToken struct {
	SHA256  string    `json:"sha256"`
	Created time.Time `json:"created"`
	Actor   string    `json:"actor"`
}

func (s *Server) shortcutTokenPath() string {
	return filepath.Join(filepath.Dir(filepath.Clean(s.jobsDir)), "focus-shortcut.json")
}

func (s *Server) readShortcutToken() (*shortcutToken, error) {
	b, err := os.ReadFile(s.shortcutTokenPath())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var t shortcutToken
	if err := json.Unmarshal(b, &t); err != nil {
		return nil, err
	}
	return &t, nil
}

func (s *Server) focusReady(w http.ResponseWriter, r *http.Request) bool {
	if s.focus == nil {
		s.v1Error(w, r, http.StatusServiceUnavailable, "unavailable", "Focus modes are unavailable")
		return false
	}
	return true
}

type focusResponse struct {
	*operations.FocusStatus
	Shortcut struct {
		Configured bool       `json:"configured"`
		Created    *time.Time `json:"created,omitempty"`
	} `json:"shortcut"`
}

func (s *Server) writeFocus(w http.ResponseWriter, r *http.Request, st *operations.FocusStatus) {
	resp := focusResponse{FocusStatus: st}
	if t, _ := s.readShortcutToken(); t != nil {
		resp.Shortcut.Configured, resp.Shortcut.Created = true, &t.Created
	}
	s.v1Write(w, r, http.StatusOK, resp)
}

// GET /api/v1/focus — the modes and the active Focus.
func (s *Server) v1Focus(w http.ResponseWriter, r *http.Request) {
	if !s.focusReady(w, r) {
		return
	}
	st, err := s.focus.Status(r.Context())
	if err != nil {
		s.v1Internal(w, r, "focus status", err)
		return
	}
	s.writeFocus(w, r, st)
}

// POST /api/v1/focus — {mode, minutes?, until?}: turn a mode on, for
// minutes or until an RFC 3339 time; neither: until turned off.
func (s *Server) v1FocusOn(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Mode    string `json:"mode"`
		Minutes int    `json:"minutes"`
		Until   string `json:"until"`
	}
	if !s.decodeStrict(w, r, &body) || !s.focusReady(w, r) {
		return
	}
	until, ok := s.focusUntil(w, r, body.Minutes, body.Until)
	if !ok {
		return
	}
	s.focusChange(w, r, "focus-on", body.Mode, "app", func() (*operations.FocusStatus, error) {
		return s.focus.On(r.Context(), body.Mode, until, callerOf(r).Name, "app")
	})
}

// DELETE /api/v1/focus — turn the active Focus off.
func (s *Server) v1FocusOff(w http.ResponseWriter, r *http.Request) {
	if !s.focusReady(w, r) {
		return
	}
	s.focusChange(w, r, "focus-off", "", "app", func() (*operations.FocusStatus, error) {
		return s.focus.Off(r.Context(), "")
	})
}

func (s *Server) focusUntil(w http.ResponseWriter, r *http.Request, minutes int, until string) (*time.Time, bool) {
	switch {
	case minutes != 0 && until != "":
		s.v1Error(w, r, http.StatusBadRequest, "invalid", "give minutes or until, not both")
		return nil, false
	case minutes != 0:
		if minutes < 1 || time.Duration(minutes)*time.Minute > maxFocusFor {
			s.v1Error(w, r, http.StatusBadRequest, "invalid", "minutes must be from 1 to 10080 (a week)")
			return nil, false
		}
		t := time.Now().Add(time.Duration(minutes) * time.Minute)
		return &t, true
	case until != "":
		t, err := time.Parse(time.RFC3339, until)
		if err != nil || !t.After(time.Now()) || time.Until(t) > maxFocusFor {
			s.v1Error(w, r, http.StatusBadRequest, "invalid", "until must be an RFC 3339 time within the next week")
			return nil, false
		}
		return &t, true
	}
	return nil, true
}

func (s *Server) focusChange(w http.ResponseWriter, r *http.Request, action, mode, source string, fn func() (*operations.FocusStatus, error)) {
	st, err := fn()
	entry := operations.AuditEntry{
		Timestamp: time.Now(),
		Actor:     callerOf(r).Name,
		Action:    action,
		Target:    strings.TrimSpace(mode + " (" + source + ")"),
		Source:    "api",
		Result:    "success",
	}
	if err != nil {
		entry.Result, entry.Error = "failure", err.Error()
	}
	if s.audit != nil {
		_ = s.audit.Log(r.Context(), entry)
	}
	var inv *operations.InvalidError
	switch {
	case errors.As(err, &inv):
		s.v1Error(w, r, http.StatusBadRequest, "invalid", inv.Error())
	case err != nil:
		s.v1Internal(w, r, action, err)
	default:
		state := map[string]string{"focus-on": "on", "focus-off": "off"}[action]
		if p, ok := focusPush(mode, state, source, st, s.appURL); ok {
			s.push("focus "+mode, p)
		}
		s.writeFocus(w, r, st)
	}
}

// POST /api/v1/focus/shortcut — {focus, state: on|off}, from an iOS
// Shortcuts automation with the Focus token instead of the PIN. On the
// tailnet the caller must also be an operator (Tailscale Serve's identity).
func (s *Server) v1FocusShortcut(w http.ResponseWriter, r *http.Request) {
	if viaTailnet(r) {
		op, ok := s.tailnetOperator(r.Header.Get(tailnetLoginHeader))
		if !ok || op.Role < RoleOperator {
			s.fail(w, r, http.StatusUnauthorized, "unauthorized", "not an operator")
			return
		}
	}
	t, err := s.readShortcutToken()
	given := r.Header.Get(shortcutTokenHeader)
	sum := sha256.Sum256([]byte(given))
	if err != nil || t == nil || given == "" || subtle.ConstantTimeCompare([]byte(hex.EncodeToString(sum[:])), []byte(t.SHA256)) != 1 {
		s.auditAuthFailure(r, "Focus shortcut refused: wrong or missing token")
		s.fail(w, r, http.StatusUnauthorized, "unauthorized", "a valid "+shortcutTokenHeader+" is required")
		return
	}
	focus, state, problem := readShortcutBody(w, r)
	if problem != "" {
		s.v1Error(w, r, http.StatusBadRequest, "invalid", problem)
		return
	}
	if !s.focusReady(w, r) {
		return
	}
	if _, ok := s.focus.Mode(focus); !ok {
		var labels []string
		for _, m := range s.focus.Modes() {
			labels = append(labels, m.Label)
		}
		s.v1Error(w, r, http.StatusBadRequest, "invalid", fmt.Sprintf("no laptop Focus mode %q; known: %s", truncate(focus, 60), strings.Join(labels, ", ")))
		return
	}
	r = withCaller(r, identity{Name: "iphone", Role: RoleOperator})
	if state == "on" {
		s.focusChange(w, r, "focus-on", focus, "shortcut", func() (*operations.FocusStatus, error) {
			return s.focus.On(r.Context(), focus, nil, "iphone", "shortcut")
		})
		return
	}
	s.focusChange(w, r, "focus-off", focus, "shortcut", func() (*operations.FocusStatus, error) {
		return s.focus.Off(r.Context(), focus)
	})
}

// readShortcutBody reads {focus, state} as iOS Shortcuts sends it, which
// varies with how the shortcut was built: a JSON object (keys in any case,
// values as text, booleans or numbers, extra keys ignored), a form body, or
// URL query parameters. state "on"/"off" also comes as true/false, 1/0,
// yes/no, enabled/disabled or "turning on". problem says what is wrong,
// quoting what arrived, so the phone's error points at the cause.
func readShortcutBody(w http.ResponseWriter, r *http.Request) (focus, state, problem string) {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 8<<10))
	if err != nil {
		return "", "", "request body too large or unreadable"
	}
	fields := map[string]string{}
	for k, v := range r.URL.Query() {
		if len(v) > 0 {
			fields[strings.ToLower(k)] = v[0]
		}
	}
	trimmed := bytes.TrimSpace(raw)
	switch {
	case len(trimmed) == 0:
	case trimmed[0] == '{':
		var obj map[string]json.RawMessage
		if err := json.Unmarshal(trimmed, &obj); err != nil {
			return "", "", "the body is not valid JSON: " + err.Error()
		}
		for k, v := range obj {
			fields[strings.ToLower(strings.TrimSpace(k))] = shortcutText(v)
		}
	default:
		vals, err := url.ParseQuery(string(trimmed))
		if err != nil {
			return "", "", fmt.Sprintf("expected a JSON body like {\"focus\":\"Work\",\"state\":\"on\"}, got %q", truncate(string(trimmed), 80))
		}
		for k, v := range vals {
			if len(v) > 0 {
				fields[strings.ToLower(k)] = v[0]
			}
		}
	}

	focus = strings.TrimSpace(fields["focus"])
	rawState, hasState := fields["state"]
	switch {
	case focus == "":
		return "", "", fmt.Sprintf("focus is missing or empty; send the Focus name as text, e.g. \"Work\" (got keys: %s)", keyList(fields))
	case strings.HasPrefix(focus, "{") || strings.HasPrefix(focus, "["):
		return "", "", fmt.Sprintf("focus should be text like \"Work\", got %s: use Get Dictionary Value for the key", truncate(focus, 80))
	case !hasState || strings.TrimSpace(rawState) == "":
		return "", "", "state is missing or empty; send \"on\" or \"off\" as text"
	}
	switch strings.Join(strings.Fields(strings.ToLower(rawState)), " ") {
	case "on", "true", "1", "yes", "enabled", "enable", "start", "started", "turning on", "turned on", "turn on":
		state = "on"
	case "off", "false", "0", "no", "disabled", "disable", "stop", "stopped", "turning off", "turned off", "turn off":
		state = "off"
	default:
		return "", "", fmt.Sprintf("state was %q; use \"on\" or \"off\"", truncate(rawState, 80))
	}
	return focus, state, ""
}

// shortcutText is a JSON value as text: strings as they are, booleans as
// on/off, numbers as written, anything else as its JSON.
func shortcutText(v json.RawMessage) string {
	var str string
	if json.Unmarshal(v, &str) == nil {
		return str
	}
	var b bool
	if json.Unmarshal(v, &b) == nil {
		return map[bool]string{true: "on", false: "off"}[b]
	}
	return string(bytes.TrimSpace(v))
}

func keyList(m map[string]string) string {
	if len(m) == 0 {
		return "none"
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return strings.Join(keys, ", ")
}

// POST /api/v1/focus/shortcut-token — a new Focus token, shown once; the
// old one stops working.
func (s *Server) v1FocusTokenCreate(w http.ResponseWriter, r *http.Request) {
	var body struct{}
	if !s.decodeStrict(w, r, &body) {
		return
	}
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		s.v1Internal(w, r, "focus token", err)
		return
	}
	token := "ift_" + hex.EncodeToString(raw[:])
	sum := sha256.Sum256([]byte(token))
	rec := shortcutToken{SHA256: hex.EncodeToString(sum[:]), Created: time.Now(), Actor: callerOf(r).Name}
	b, _ := json.Marshal(rec)
	tmp := s.shortcutTokenPath() + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		s.v1Internal(w, r, "focus token", err)
		return
	}
	if err := os.Rename(tmp, s.shortcutTokenPath()); err != nil {
		s.v1Internal(w, r, "focus token", err)
		return
	}
	if s.audit != nil {
		_ = s.audit.Log(r.Context(), operations.AuditEntry{Timestamp: rec.Created, Actor: rec.Actor, Action: "focus-token-create", Source: "api", Result: "success"})
	}
	w.Header().Set("Cache-Control", "no-store")
	s.v1Write(w, r, http.StatusCreated, map[string]any{"token": token, "header": shortcutTokenHeader, "created": rec.Created})
}

// DELETE /api/v1/focus/shortcut-token — revoke the Focus token.
func (s *Server) v1FocusTokenDelete(w http.ResponseWriter, r *http.Request) {
	err := os.Remove(s.shortcutTokenPath())
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		s.v1Internal(w, r, "focus token", err)
		return
	}
	if s.audit != nil {
		_ = s.audit.Log(r.Context(), operations.AuditEntry{Timestamp: time.Now(), Actor: callerOf(r).Name, Action: "focus-token-revoke", Source: "api", Result: "success"})
	}
	w.WriteHeader(http.StatusNoContent)
}
