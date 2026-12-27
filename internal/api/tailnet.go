package api

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"
)

// Tailnet identity and the operator PIN (issue #145).
//
// The phone web app reaches the API through Tailscale Serve on a Unix
// socket that only tailscaled (root) and the API's user can open. Serve
// sets Tailscale-User-Login to the tailnet user making the request, and
// strips any value the client sent; TailnetHandler trusts it there and
// nowhere else, so a local process sending the header to the loopback port
// gains nothing. The caller is the operator whose declared TailscaleLogin
// matches.
//
// A browser cannot keep a signing key, so on the tailnet socket a mutation
// carries the operator PIN (X-Ivali-PIN), checked against its bcrypt hash,
// instead of a signature. The header also makes every such request
// cross-origin "non-simple": another site cannot send it without a CORS
// preflight, which only the app's own origin passes. After pinMaxFailures
// wrong PINs in a row, PIN actions are refused for pinLockout; a right PIN
// resets the count. Every failure is audited.

const (
	tailnetLoginHeader = "Tailscale-User-Login"
	pinHeader          = "X-Ivali-PIN"

	pinMaxFailures = 5
	pinLockout     = 15 * time.Minute
)

type viaTailnetKey struct{}

// TailnetHandler is the handler for the Tailscale Serve socket: the same
// routes as Handler, with the caller taken from Serve's identity header.
func (s *Server) TailnetHandler() http.Handler {
	h := s.Handler()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), viaTailnetKey{}, true)))
	})
}

func viaTailnet(r *http.Request) bool {
	v, _ := r.Context().Value(viaTailnetKey{}).(bool)
	return v
}

// tailnetOperator is the operator declared with this Tailscale login.
func (s *Server) tailnetOperator(login string) (Operator, bool) {
	login = strings.TrimSpace(login)
	if login == "" {
		return Operator{}, false
	}
	for _, op := range s.operators {
		if op.TailscaleLogin != "" && strings.EqualFold(op.TailscaleLogin, login) {
			return op, true
		}
	}
	return Operator{}, false
}

// authenticateTailnet is requireAuth on the tailnet socket.
func (s *Server) authenticateTailnet(w http.ResponseWriter, r *http.Request, next http.HandlerFunc) {
	login := r.Header.Get(tailnetLoginHeader)
	op, ok := s.tailnetOperator(login)
	if !ok {
		s.auditAuthFailure(r, fmt.Sprintf("no operator for tailnet login %q", login))
		s.fail(w, r, http.StatusUnauthorized, "unauthorized", "this tailnet user is not an operator")
		return
	}
	next(w, withCaller(r, identity{Name: op.Name, Role: op.Role, signingKey: op.SigningKey}))
}

// pinGuard tracks wrong PINs for the lockout.
type pinGuard struct {
	mu          sync.Mutex
	failures    int
	lockedUntil time.Time
}

func (s *Server) clock() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

// checkPIN is requireSignature on the tailnet socket. It writes the
// refusal and returns false when the request may not proceed.
func (s *Server) checkPIN(w http.ResponseWriter, r *http.Request) bool {
	c := callerOf(r)
	now := s.clock()

	s.pin.mu.Lock()
	locked := now.Before(s.pin.lockedUntil)
	s.pin.mu.Unlock()
	if locked {
		s.auditAuthFailure(r, fmt.Sprintf("PIN locked after %d wrong attempts (%s)", pinMaxFailures, c.Name))
		s.fail(w, r, http.StatusTooManyRequests, "pin_locked", "too many wrong PINs; try again later")
		return false
	}
	if len(s.pinHash) == 0 {
		s.auditAuthFailure(r, fmt.Sprintf("PIN action by %s refused: no PIN configured", c.Name))
		s.fail(w, r, http.StatusUnauthorized, "unauthorized", "no PIN is configured")
		return false
	}

	pin := r.Header.Get(pinHeader)
	if pin == "" || bcrypt.CompareHashAndPassword(s.pinHash, []byte(pin)) != nil {
		s.pin.mu.Lock()
		s.pin.failures++
		if s.pin.failures >= pinMaxFailures {
			s.pin.failures = 0
			s.pin.lockedUntil = now.Add(pinLockout)
		}
		s.pin.mu.Unlock()
		reason := "wrong PIN"
		if pin == "" {
			reason = "missing PIN"
		}
		s.auditAuthFailure(r, fmt.Sprintf("%s from %s", reason, c.Name))
		s.fail(w, r, http.StatusUnauthorized, "unauthorized", "PIN required")
		return false
	}

	s.pin.mu.Lock()
	s.pin.failures = 0
	s.pin.mu.Unlock()
	return true
}

// listenTailnet opens the Tailscale Serve socket: a stale one from a
// previous run is removed, and only the API's user (and root, so
// tailscaled) can connect.
func listenTailnet(path string) (net.Listener, error) {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("remove stale socket: %w", err)
	}
	l, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		_ = l.Close()
		return nil, fmt.Errorf("restrict socket: %w", err)
	}
	return l, nil
}
