package operations

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
)

// serviceManager implements ServiceManager.
type serviceManager struct {
	// run executes a command and returns its combined output (tests stub it).
	run func(ctx context.Context, name string, args ...string) ([]byte, error)
}

// NewServiceManager creates a service manager.
func NewServiceManager() *serviceManager {
	return &serviceManager{
		run: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			// #nosec G204 -- fixed systemctl path; callers validate the unit name.
			return exec.CommandContext(ctx, name, args...).CombinedOutput()
		},
	}
}

// viewServices are the units the operator's views list (GET
// /api/v1/services). Only those the host defines are listed (#155): a
// not-found unit is not "stopped", it is not there (restic-backup.timer
// until backups are enabled). On NixOS Grafana's unit is grafana.service.
var viewServices = []string{
	"sshd.service",
	"NetworkManager.service",
	"tailscaled.service",
	"nginx.service",
	"prometheus.service",
	"grafana.service",
	"loki.service",
	"alertmanager.service",
	"operations-web-ui.service",
	"deployment-health.timer",
	"gitops-reconciler.timer",
	"restic-backup.timer",
}

func (s *serviceManager) List(ctx context.Context) ([]ServiceStatus, error) {
	var statuses []ServiceStatus
	for _, svc := range viewServices {
		out, err := s.run(ctx, systemctlPath, "show", "-p", "LoadState", "--value", svc)
		if err != nil || strings.TrimSpace(string(out)) == "not-found" {
			continue
		}
		status, err := s.Status(ctx, svc)
		if err != nil {
			continue
		}
		statuses = append(statuses, *status)
	}
	return statuses, nil
}

func (s *serviceManager) Status(ctx context.Context, name string) (*ServiceStatus, error) {
	status := &ServiceStatus{Name: name}

	out, err := s.run(ctx, systemctlPath, "is-active", name)
	active := strings.TrimSpace(string(out))
	status.Active = active
	status.Running = err == nil && active == "active"

	out, err = s.run(ctx, systemctlPath, "is-enabled", name)
	enabled := strings.TrimSpace(string(out))
	status.Enabled = err == nil && enabled == "enabled"

	out, err = s.run(ctx, systemctlPath, "show", name, "--property=SubState")
	if err == nil {
		status.SubState = strings.TrimPrefix(strings.TrimSpace(string(out)), "SubState=")
	}

	if !status.Running {
		out, err = s.run(ctx, systemctlPath, "status", name, "--no-pager")
		if err == nil {
			lines := strings.Split(string(out), "\n")
			if len(lines) > 1 {
				status.Message = strings.TrimSpace(lines[1])
			}
		}
	}

	return status, nil
}

func (s *serviceManager) Restart(ctx context.Context, name string) error {
	// No sudo: the API runs with NoNewPrivileges; a polkit rule lets the
	// operator restart only the allowlisted units (issue #121).
	out, err := s.run(ctx, systemctlPath, "restart", name)
	if err != nil {
		return fmt.Errorf("restart %s: %w: %s", name, err, strings.TrimSpace(string(out)))
	}
	return nil
}
