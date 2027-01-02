package api

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/itsivali/prague-infrastructure/internal/operations"
)

// Keep-or-revert (scripts/lib/gitops-guardrails.sh): after a deploy that
// changed access settings, the reconciler waits for the operator to keep
// it, else it rolls back. It writes <state>/pending-keep.json; keeping
// writes the commit to <state>/keep. From the app it takes the PIN; from
// the phone push's Keep button, the push's one-time token.

// KeepOutcome is how the last risky deploy ended: kept (by whom) or
// rolled back because nobody kept it.
type KeepOutcome struct {
	Commit  string    `json:"commit"`
	Outcome string    `json:"outcome"` // kept, rolled_back
	At      time.Time `json:"at"`
	By      string    `json:"by,omitempty"`
}

// keepStatus is GET /deployments/pending-keep: what is waiting, and how the
// last one ended (shown for lastKeepShown afterwards).
type keepStatus struct {
	Pending *PendingKeep `json:"pending"`
	Last    *KeepOutcome `json:"last"`
}

// lastKeepShown is how long the app shows a risky deploy's outcome.
const lastKeepShown = time.Hour

// PendingKeep is a deploy waiting to be kept.
type PendingKeep struct {
	Commit   string    `json:"commit"`
	Deadline time.Time `json:"deadline"`
	Files    []string  `json:"files"`
}

type pendingKeepFile struct {
	Commit      string   `json:"commit"`
	TokenSHA256 string   `json:"token_sha256"`
	Deadline    int64    `json:"deadline"`
	Files       []string `json:"files"`
}

func (s *Server) keepStateDir() string {
	if s.keepDir != "" {
		return s.keepDir
	}
	return "/var/lib/deployment"
}

// pendingKeep is the deploy waiting to be kept, or nil.
func (s *Server) pendingKeep() (*pendingKeepFile, error) {
	b, err := os.ReadFile(filepath.Join(s.keepStateDir(), "pending-keep.json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var p pendingKeepFile
	if err := json.Unmarshal(b, &p); err != nil {
		return nil, err
	}
	if p.Commit == "" || time.Now().Unix() >= p.Deadline {
		return nil, nil
	}
	return &p, nil
}

// lastKeep is the last risky deploy's outcome, if it was within
// lastKeepShown.
func (s *Server) lastKeep() *KeepOutcome {
	b, err := os.ReadFile(filepath.Join(s.keepStateDir(), "last-keep.json"))
	if err != nil {
		return nil
	}
	var o KeepOutcome
	if json.Unmarshal(b, &o) != nil || o.Commit == "" || time.Since(o.At) > lastKeepShown {
		return nil
	}
	return &o
}

// GET /api/v1/deployments/pending-keep — {pending, last}: the deploy
// waiting to be kept (or null), and how the last one ended (or null).
func (s *Server) v1PendingKeep(w http.ResponseWriter, r *http.Request) {
	p, err := s.pendingKeep()
	if err != nil {
		s.v1Internal(w, r, "pending keep", err)
		return
	}
	st := keepStatus{Last: s.lastKeep()}
	if p != nil {
		st.Pending = &PendingKeep{Commit: p.Commit, Deadline: time.Unix(p.Deadline, 0), Files: p.Files}
	}
	s.v1Write(w, r, http.StatusOK, st)
}

// POST /api/v1/deployments/keep — keep the waiting deploy (the PIN).
func (s *Server) v1Keep(w http.ResponseWriter, r *http.Request) {
	var body struct{}
	if !s.decodeStrict(w, r, &body) {
		return
	}
	s.keep(w, r, "the app", func(*pendingKeepFile) bool { return true })
}

// POST /api/v1/deployments/keep-token?token=… — the phone push's Keep
// button: no PIN, the push's one-time token instead (it can only keep the
// deploy it was sent for, before its deadline).
func (s *Server) v1KeepToken(w http.ResponseWriter, r *http.Request) {
	token := r.URL.Query().Get("token")
	s.keep(w, r, "the phone notification", func(p *pendingKeepFile) bool {
		sum := sha256.Sum256([]byte(token))
		return token != "" && subtle.ConstantTimeCompare([]byte(hex.EncodeToString(sum[:])), []byte(p.TokenSHA256)) == 1
	})
}

func (s *Server) keep(w http.ResponseWriter, r *http.Request, via string, allowed func(*pendingKeepFile) bool) {
	p, err := s.pendingKeep()
	switch {
	case err != nil:
		s.v1Internal(w, r, "pending keep", err)
		return
	case p == nil:
		s.v1Error(w, r, http.StatusNotFound, "not_found", "no deploy is waiting to be kept")
		return
	case !allowed(p):
		s.auditAuthFailure(r, "keep refused: wrong or missing token")
		s.fail(w, r, http.StatusUnauthorized, "unauthorized", "this Keep link is not valid for the waiting deploy")
		return
	}
	if err := os.WriteFile(filepath.Join(s.keepStateDir(), "keep"), []byte(p.Commit+"\n"), 0o600); err != nil {
		s.v1Internal(w, r, "keep", err)
		return
	}
	if b, err := json.Marshal(KeepOutcome{Commit: p.Commit, Outcome: "kept", At: time.Now(), By: via}); err == nil {
		_ = os.WriteFile(filepath.Join(s.keepStateDir(), "last-keep.json"), b, 0o600)
	}
	actor := callerOf(r).Name
	if actor == "" {
		actor = "phone push"
	}
	if s.audit != nil {
		_ = s.audit.Log(r.Context(), operations.AuditEntry{Timestamp: time.Now(), Actor: actor, Action: "deploy-keep", Target: p.Commit, CommitSHA: p.Commit, Source: "api", Result: "success"})
	}
	s.v1Write(w, r, http.StatusOK, PendingKeep{Commit: p.Commit, Deadline: time.Unix(p.Deadline, 0), Files: p.Files})
}
