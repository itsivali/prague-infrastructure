package operations

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// fakeSystemctl answers like systemd on a host where every view unit is
// loaded, sshd is active and the rest inactive. The two tests below used the
// real systemctl at NixOS's path and failed on any other host (GitHub's
// runner, new-repo issue #4); they now test the service manager, not the
// machine.
func fakeSystemctl(_ context.Context, _ string, args ...string) ([]byte, error) {
	unit := args[len(args)-1]
	switch args[0] {
	case "show":
		if len(args) > 1 && args[1] == "-p" {
			return []byte("loaded\n"), nil
		}
		return []byte("SubState=running\n"), nil
	case "is-active":
		if args[1] == "sshd.service" {
			return []byte("active\n"), nil
		}
		return []byte("inactive\n"), errors.New("exit status 3")
	case "is-enabled":
		return []byte("enabled\n"), nil
	case "status":
		return []byte("○ " + unit + "\n     Loaded: loaded\n"), nil
	}
	return nil, errors.New("unexpected systemctl call")
}

func TestServiceManagerList(t *testing.T) {
	manager := &serviceManager{run: fakeSystemctl}

	services, err := manager.List(context.Background())
	if err != nil {
		t.Fatalf("List() error: %v", err)
	}

	// Should return a list of critical services
	if len(services) == 0 {
		t.Error("expected at least one service in list")
	}

	// Verify service names
	expectedServices := map[string]bool{
		"sshd.service":              true,
		"NetworkManager.service":    true,
		"tailscaled.service":        true,
		"nginx.service":             true,
		"prometheus.service":        true,
		"grafana.service":           true,
		"loki.service":              true,
		"alertmanager.service":      true,
		"operations-web-ui.service": true,
		"deployment-health.timer":   true,
		"gitops-reconciler.timer":   true,
		"restic-backup.timer":       true,
	}

	for _, svc := range services {
		if !expectedServices[svc.Name] {
			t.Errorf("unexpected service in list: %q", svc.Name)
		}
		if svc.Active != "active" && svc.Active != "inactive" {
			t.Errorf("%s: Active = %q, want 'active' or 'inactive'", svc.Name, svc.Active)
		}
	}
	if len(services) != len(expectedServices) {
		t.Errorf("listed %d services, want all %d loaded ones", len(services), len(expectedServices))
	}
}

func TestServiceManagerStatus(t *testing.T) {
	manager := &serviceManager{run: fakeSystemctl}

	// Test checking status of a service
	status, err := manager.Status(context.Background(), "sshd.service")
	if err != nil {
		t.Fatalf("Status() error: %v", err)
	}

	if status.Name != "sshd.service" {
		t.Errorf("Name = %q, want %q", status.Name, "sshd.service")
	}

	// Status should have either active or inactive state
	if status.Active != "active" && status.Active != "inactive" {
		t.Errorf("Active = %q, want 'active' or 'inactive'", status.Active)
	}
	if !status.Running || !status.Enabled || status.SubState != "running" {
		t.Errorf("status = %+v, want running, enabled, SubState running", status)
	}

	stopped, _ := manager.Status(context.Background(), "nginx.service")
	if stopped.Running || stopped.Active != "inactive" || stopped.Message == "" {
		t.Errorf("stopped unit = %+v, want inactive, not running, with a status line", stopped)
	}
}

func TestServiceManagerRestart(t *testing.T) {
	manager := NewServiceManager()

	// This will fail without sudo, but we're testing the interface
	err := manager.Restart(context.Background(), "nonexistent.service")
	if err == nil {
		t.Log("Restart() succeeded (unlikely without sudo)")
	} else {
		t.Logf("Restart() expected error: %v", err)
	}
}

func TestServiceStatusStructure(t *testing.T) {
	tests := []struct {
		name     string
		status   ServiceStatus
		expected ServiceStatus
	}{
		{
			name: "active service",
			status: ServiceStatus{
				Name:     "sshd.service",
				Active:   "active",
				Running:  true,
				Enabled:  true,
				SubState: "running",
			},
			expected: ServiceStatus{
				Name:     "sshd.service",
				Active:   "active",
				Running:  true,
				Enabled:  true,
				SubState: "running",
			},
		},
		{
			name: "inactive service",
			status: ServiceStatus{
				Name:     "nginx.service",
				Active:   "inactive",
				Running:  false,
				Enabled:  false,
				SubState: "dead",
				Message:  "service not running",
			},
			expected: ServiceStatus{
				Name:     "nginx.service",
				Active:   "inactive",
				Running:  false,
				Enabled:  false,
				SubState: "dead",
				Message:  "service not running",
			},
		},
		{
			name: "failed service",
			status: ServiceStatus{
				Name:     "prometheus.service",
				Active:   "failed",
				Running:  false,
				Enabled:  true,
				SubState: "failed",
				Message:  "Main process exited, code=exited, status=1/FAILURE",
			},
			expected: ServiceStatus{
				Name:     "prometheus.service",
				Active:   "failed",
				Running:  false,
				Enabled:  true,
				SubState: "failed",
				Message:  "Main process exited, code=exited, status=1/FAILURE",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.status.Name != tt.expected.Name {
				t.Errorf("Name = %q, want %q", tt.status.Name, tt.expected.Name)
			}
			if tt.status.Active != tt.expected.Active {
				t.Errorf("Active = %q, want %q", tt.status.Active, tt.expected.Active)
			}
			if tt.status.Running != tt.expected.Running {
				t.Errorf("Running = %v, want %v", tt.status.Running, tt.expected.Running)
			}
			if tt.status.Enabled != tt.expected.Enabled {
				t.Errorf("Enabled = %v, want %v", tt.status.Enabled, tt.expected.Enabled)
			}
		})
	}
}

// Restart runs systemctl without sudo: the API runs with NoNewPrivileges,
// and a polkit rule lets the operator restart only the allowlisted units
// (issue #121).
func TestRestartUsesSystemctlWithoutSudo(t *testing.T) {
	var got string
	m := NewServiceManager()
	m.run = func(_ context.Context, name string, args ...string) ([]byte, error) {
		got = name + " " + strings.Join(args, " ")
		return nil, nil
	}
	if err := m.Restart(context.Background(), "nginx.service"); err != nil {
		t.Fatalf("Restart: %v", err)
	}
	if want := "/run/current-system/sw/bin/systemctl restart nginx.service"; got != want {
		t.Errorf("Restart ran %q, want %q", got, want)
	}
}

func TestRestartReportsSystemctlOutput(t *testing.T) {
	m := NewServiceManager()
	m.run = func(context.Context, string, ...string) ([]byte, error) {
		return []byte("Interactive authentication required."), errors.New("exit status 1")
	}
	err := m.Restart(context.Background(), "nginx.service")
	if err == nil || !strings.Contains(err.Error(), "Interactive authentication required") {
		t.Errorf("err = %v, want systemctl's message", err)
	}
}

// Issue #155: the phone app showed grafana and restic as stopped. On NixOS
// Grafana's unit is grafana.service (not grafana-server.service), and
// prague defines no restic-backup.timer (backups are not enabled yet). The
// list shows the units the host defines, with their real names; a
// not-found unit is not "stopped", it is not there.
func TestServiceManagerList_OnlyTheHostsUnits(t *testing.T) {
	absent := map[string]bool{"restic-backup.timer": true, "nginx.service": true}
	m := &serviceManager{run: func(_ context.Context, _ string, args ...string) ([]byte, error) {
		unit := args[len(args)-1]
		switch {
		case len(args) >= 3 && args[0] == "show" && args[1] == "-p" && args[2] == "LoadState":
			if absent[unit] {
				return []byte("not-found\n"), nil
			}
			return []byte("loaded\n"), nil
		case args[0] == "is-active":
			return []byte("active\n"), nil
		case args[0] == "is-enabled":
			return []byte("enabled\n"), nil
		case args[0] == "show":
			return []byte("SubState=running\n"), nil
		}
		return nil, nil
	}}
	services, err := m.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, s := range services {
		names[s.Name] = true
		if !s.Running {
			t.Errorf("%s is listed as stopped", s.Name)
		}
	}
	if !names["grafana.service"] {
		t.Errorf("grafana.service is missing from %v", names)
	}
	for _, gone := range []string{"grafana-server.service", "restic-backup.timer", "nginx.service"} {
		if names[gone] {
			t.Errorf("%s is listed, but the host does not define it", gone)
		}
	}
}
