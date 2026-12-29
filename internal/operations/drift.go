package operations

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/itsivali/prague-infrastructure/internal/nixutil"
)

// driftService implements DriftService.
type driftService struct {
	stateDir string
	// run executes a command and returns its combined output (tests stub it).
	run func(ctx context.Context, name string, args ...string) ([]byte, error)
}

// NewDriftService creates a drift detection service reading the deployment
// domain's published state in /var/lib/deployment.
func NewDriftService() *driftService {
	return &driftService{
		stateDir: "/var/lib/deployment",
		run: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			// #nosec G204 -- fixed systemctl arguments; units from criticalServices.
			return exec.CommandContext(ctx, name, args...).CombinedOutput()
		},
	}
}

func (d *driftService) Detect(ctx context.Context) (*DriftReport, error) {
	report := &DriftReport{
		Timestamp: time.Now(),
	}

	// Desired and deployed commits as the deployment domain publishes them
	// (issue #135): no git, no repository.
	report.GitDesiredCommit = desiredCommit(d.stateDir)
	report.GitDeployedCommit = deployedCommit(d.stateDir)

	// Check git drift
	report.GitDrift = report.GitDesiredCommit != report.GitDeployedCommit &&
		report.GitDesiredCommit != "" && report.GitDeployedCommit != ""

	// Get expected generation from deployment provenance
	report.GenExpected = d.getExpectedGenerationFromProvenance(ctx)

	// Get active generation (current running generation)
	report.GenActive = d.getActiveGeneration(ctx)

	// Check generation drift
	report.GenDrift = report.GenExpected != report.GenActive &&
		report.GenExpected > 0 && report.GenActive > 0

	// Check service drift
	driftedServices := d.checkServiceDrift(ctx)
	report.DriftedServices = driftedServices
	report.ServicesDrift = len(driftedServices) > 0

	// Overall drift
	report.OverallDrift = report.GitDrift || report.GenDrift || report.ServicesDrift

	return report, nil
}

// getExpectedGenerationFromProvenance reads the expected generation from deployment provenance
func (d *driftService) getExpectedGenerationFromProvenance(ctx context.Context) int {
	statePath := filepath.Join(d.stateDir, "last-deploy.json")
	data, err := os.ReadFile(statePath)
	if err != nil {
		// No provenance record, fallback to active generation
		return d.getActiveGeneration(ctx)
	}

	var record DeploymentRecord
	if err := json.Unmarshal(data, &record); err != nil {
		return d.getActiveGeneration(ctx)
	}

	if record.Generation > 0 {
		return record.Generation
	}

	return d.getActiveGeneration(ctx)
}

func (d *driftService) getActiveGeneration(ctx context.Context) int {
	return nixutil.CurrentGeneration()
}

// checkServiceDrift lists the critical services this host defines that are
// not active (#142): a unit the configuration does not define is not drift.
func (d *driftService) checkServiceDrift(ctx context.Context) []string {
	var drifted []string
	for _, svc := range criticalServices {
		if !unitDefined(ctx, d.run, svc) {
			continue
		}
		out, err := d.run(ctx, "systemctl", "is-active", svc)
		if err != nil || strings.TrimSpace(string(out)) != "active" {
			drifted = append(drifted, svc)
		}
	}
	return drifted
}
