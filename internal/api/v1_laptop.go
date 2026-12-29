package api

import (
	"context"
	"errors"
	"net/http"
	"os"
	"syscall"
	"time"

	"github.com/itsivali/prague-infrastructure/internal/operations"
)

// Laptop actions (issue #154): lock the desktop session, reboot, power off
// and take a screenshot, from the phone. Roles in v1Routes; on the tailnet
// each is confirmed with the PIN like every mutation.

const (
	laptopTimeout   = 30 * time.Second
	screenshotLimit = 20 * time.Second
	// deployLockPath is the lock the GitOps reconciler, ci-deploy and
	// rebuild.sh hold while they build and switch.
	deployLockPath = "/run/deploy.lock"
)

// lockHeld reports whether another process holds an flock on path. A
// missing or unreadable lock file counts as free.
func lockHeld(path string) bool {
	f, err := os.Open(path) // #nosec G304 -- a fixed path
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return errors.Is(err, syscall.EWOULDBLOCK)
	}
	_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	return false
}

// laptopJob runs one laptop action as a background job.
func (s *Server) laptopJob(w http.ResponseWriter, r *http.Request, kind string, power bool, fn func(context.Context) error) {
	var body struct{}
	if !s.decodeStrict(w, r, &body) {
		return
	}
	if s.laptop == nil {
		s.v1Error(w, r, http.StatusServiceUnavailable, "unavailable", "laptop actions are unavailable")
		return
	}
	// Rebooting mid-switch could leave a half-activated system.
	if power && s.deployBusy != nil && s.deployBusy() {
		s.v1Error(w, r, http.StatusConflict, "conflict", "a deploy is running; try again when it has finished")
		return
	}
	s.submit(w, r, kind, nil, laptopTimeout, func(ctx context.Context) (any, error) {
		return map[string]string{"action": kind}, fn(ctx)
	})
}

// POST /api/v1/laptop/lock
func (s *Server) v1LaptopLock(w http.ResponseWriter, r *http.Request) {
	s.laptopJob(w, r, "lock", false, func(ctx context.Context) error { return s.laptop.Lock(ctx) })
}

// POST /api/v1/laptop/reboot
func (s *Server) v1LaptopReboot(w http.ResponseWriter, r *http.Request) {
	s.laptopJob(w, r, "reboot", true, func(ctx context.Context) error { return s.laptop.Reboot(ctx) })
}

// POST /api/v1/laptop/poweroff
func (s *Server) v1LaptopPowerOff(w http.ResponseWriter, r *http.Request) {
	s.laptopJob(w, r, "poweroff", true, func(ctx context.Context) error { return s.laptop.PowerOff(ctx) })
}

// POST /api/v1/laptop/screenshot — the screen as a JPEG, straight back to
// the caller: never written anywhere, never cached, always audited.
func (s *Server) v1LaptopScreenshot(w http.ResponseWriter, r *http.Request) {
	var body struct{}
	if !s.decodeStrict(w, r, &body) {
		return
	}
	if s.laptop == nil {
		s.v1Error(w, r, http.StatusServiceUnavailable, "unavailable", "laptop actions are unavailable")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), screenshotLimit)
	defer cancel()
	img, err := s.laptop.Screenshot(ctx)

	entry := operations.AuditEntry{
		Timestamp: time.Now(),
		Actor:     callerOf(r).Name,
		Action:    "screenshot",
		Target:    "request " + requestID(r),
		Source:    "api",
		Result:    "success",
	}
	if err != nil {
		entry.Result, entry.Error = "failure", err.Error()
	}
	if s.audit != nil {
		_ = s.audit.Log(r.Context(), entry)
	}

	switch {
	case errors.Is(err, operations.ErrNoGraphicalSession):
		s.v1Error(w, r, http.StatusServiceUnavailable, "unavailable", "no graphical session is running on the laptop")
		return
	case err != nil:
		s.v1Internal(w, r, "screenshot", err)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Request-ID", requestID(r))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(img)
}
