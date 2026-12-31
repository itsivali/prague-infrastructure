package api

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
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
	var body struct {
		Focus string `json:"focus"`
		State string `json:"state"`
	}
	if !s.decodeStrict(w, r, &body) || !s.focusReady(w, r) {
		return
	}
	r = withCaller(r, identity{Name: "iphone", Role: RoleOperator})
	switch strings.ToLower(body.State) {
	case "on":
		s.focusChange(w, r, "focus-on", body.Focus, "shortcut", func() (*operations.FocusStatus, error) {
			return s.focus.On(r.Context(), body.Focus, nil, "iphone", "shortcut")
		})
	case "off":
		s.focusChange(w, r, "focus-off", body.Focus, "shortcut", func() (*operations.FocusStatus, error) {
			return s.focus.Off(r.Context(), body.Focus)
		})
	default:
		s.v1Error(w, r, http.StatusBadRequest, "invalid", `state must be "on" or "off"`)
	}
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
