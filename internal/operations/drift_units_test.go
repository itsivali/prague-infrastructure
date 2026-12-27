package operations

import (
	"context"
	"errors"
	"slices"
	"testing"
)

// Issue #142: drift's service check used its own hardcoded list and flagged
// every unit in it that was not active, so grafana-server.service (not
// configured on prague) made overall_drift permanently true. Drift now checks
// the same critical services as health, and only those this host defines
// (systemd LoadState other than not-found: the units come from the NixOS
// configuration).

func driftWith(f fakeRun) *driftService {
	d := NewDriftService()
	d.stateDir = ""
	d.run = f.run
	return d
}

// allDefinedAndActive: every critical service is configured and running.
func allDefinedAndActive() fakeRun {
	f := fakeRun{}
	for _, u := range criticalServices {
		f["systemctl show -p LoadState --value "+u] = struct {
			out string
			err error
		}{out: "loaded"}
		f["systemctl is-active "+u] = struct {
			out string
			err error
		}{out: "active"}
	}
	return f
}

func TestDrift_UnitNotOnThisHostIsNotDrift(t *testing.T) {
	f := allDefinedAndActive()
	for _, u := range []string{"grafana-server.service", "prometheus.service"} {
		f["systemctl show -p LoadState --value "+u] = struct {
			out string
			err error
		}{out: "not-found"}
		delete(f, "systemctl is-active "+u)
	}
	if got := driftWith(f).checkServiceDrift(context.Background()); len(got) != 0 {
		t.Errorf("units this host does not define were reported as drift: %v", got)
	}
}

func TestDrift_DefinedButInactiveUnitIsDrift(t *testing.T) {
	f := allDefinedAndActive()
	f["systemctl is-active sshd.service"] = struct {
		out string
		err error
	}{out: "failed", err: errors.New("exit status 3")}
	got := driftWith(f).checkServiceDrift(context.Background())
	if !slices.Equal(got, []string{"sshd.service"}) {
		t.Errorf("drifted = %v, want [sshd.service]", got)
	}
}

func TestDrift_ChecksHealthsCriticalServices(t *testing.T) {
	f := allDefinedAndActive()
	var asked []string
	d := driftWith(f)
	d.run = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		if name == "systemctl" && len(args) == 2 && args[0] == "is-active" {
			asked = append(asked, args[1])
		}
		return f.run(ctx, name, args...)
	}
	d.checkServiceDrift(context.Background())
	if !slices.Equal(asked, criticalServices) {
		t.Errorf("drift checked %v, want health's critical services %v", asked, criticalServices)
	}
}
