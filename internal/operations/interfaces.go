package operations

import (
	"context"
	"time"
)

// DeploymentService manages NixOS deployments.
type DeploymentService interface {
	// Deploy triggers a deployment to a specific commit or the latest.
	Deploy(ctx context.Context, opts DeployOpts) (*DeploymentRecord, error)

	// Rollback reverts to a specific or previous NixOS generation.
	Rollback(ctx context.Context, opts RollbackOpts) (*RollbackResult, error)

	// Status returns the current deployment status.
	Status(ctx context.Context) (*DeploymentRecord, error)

	// History returns recent deployment records.
	History(ctx context.Context, limit int) ([]DeploymentRecord, error)

	// AcquireLock attempts to acquire the deployment lock.
	AcquireLock(ctx context.Context) (func(), error)
}

// HealthService provides structured health checks.
type HealthService interface {
	// Check performs a comprehensive health check.
	Check(ctx context.Context) (*OverallHealth, error)

	// CheckComponent checks a specific component by name.
	CheckComponent(ctx context.Context, name string) (*ComponentHealth, error)
}

// DriftService detects configuration drift.
type DriftService interface {
	// Detect checks for drift between desired and actual state.
	Detect(ctx context.Context) (*DriftReport, error)
}

// GenerationService manages NixOS generations.
type GenerationService interface {
	// List returns all available NixOS generations.
	List(ctx context.Context) ([]Generation, error)

	// Current returns the currently active generation.
	Current(ctx context.Context) (*Generation, error)
}

// ServiceManager provides systemd service operations.
type ServiceManager interface {
	// List returns the status of critical services.
	List(ctx context.Context) ([]ServiceStatus, error)

	// Status returns the status of a specific service.
	Status(ctx context.Context, name string) (*ServiceStatus, error)

	// Restart restarts a specific service.
	Restart(ctx context.Context, name string) error
}

// Laptop controls the desktop the API's user is logged in to (issue #154).
type Laptop interface {
	// Lock locks the user's graphical session.
	Lock(ctx context.Context) error
	// Reboot and PowerOff ask systemd; inhibitors are respected.
	Reboot(ctx context.Context) error
	PowerOff(ctx context.Context) error
	// Screenshot captures the screen as a JPEG; a preview is half the
	// size and lower quality, for the phone's live view.
	Screenshot(ctx context.Context, preview bool) ([]byte, error)
}

// Desktop automates the user session (desktop.go, issue #170).
type Desktop interface {
	Apps(ctx context.Context) ([]App, error)
	Launch(ctx context.Context, id string) error
	Windows(ctx context.Context) ([]Window, error)
	// Window focuses or closes one ("focus", "close").
	Window(ctx context.Context, address, action string) error
	Workspace(ctx context.Context, n int) error
	Controls(ctx context.Context) (*Controls, error)
	SetVolume(ctx context.Context, level *float64, mute *bool) error
	SetBrightness(ctx context.Context, pct int) error
	Media(ctx context.Context, action string) error
	Notify(ctx context.Context, title, body string) error
	Open(ctx context.Context, url string) error
	Clipboard(ctx context.Context) (string, error)
	SetClipboard(ctx context.Context, text string) error
	// Command runs a shell command line; line gets each output line.
	Command(ctx context.Context, command string, timeout time.Duration, line func(string)) (*CommandResult, error)
	Routines() []Routine
	Routine(name string) (Routine, bool)
	RunRoutine(ctx context.Context, name string, timeout time.Duration, line func(string)) (*CommandResult, error)
}

// SystemInfoService reads the machine's live state and fastfetch summary.
type SystemInfoService interface {
	Info(ctx context.Context) (*SystemInfo, error)
}

// RepoService reads and updates the repository checkout (repo.go).
type RepoService interface {
	Status(ctx context.Context) (*RepoStatus, error)
	Fetch(ctx context.Context, line func(string)) (*CommandResult, error)
	Pull(ctx context.Context, line func(string)) (*CommandResult, error)
	Checks(ctx context.Context) ([]string, error)
	// RunCheck builds one check; "" runs the whole flake check.
	RunCheck(ctx context.Context, name string, line func(string)) (*CommandResult, error)
}

// AuditLogger records operational actions.
type AuditLogger interface {
	// Log records an audit entry.
	Log(ctx context.Context, entry AuditEntry) error

	// Query returns audit entries matching the given criteria.
	Query(ctx context.Context, limit int, action string) ([]AuditEntry, error)
}

// FocusService switches iPhone-style Focus modes (focus.go).
type FocusService interface {
	Modes() []FocusMode
	Mode(name string) (FocusMode, bool)
	Status(ctx context.Context) (*FocusStatus, error)
	Expire(ctx context.Context)
	On(ctx context.Context, name string, until *time.Time, by, source string) (*FocusStatus, error)
	Off(ctx context.Context, mode string) (*FocusStatus, error)
}
