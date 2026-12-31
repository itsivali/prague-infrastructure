package commands

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReadPhoneStatus(t *testing.T) {
	dir := t.TempDir()
	jobsDir := filepath.Join(dir, "jobs")
	if err := os.MkdirAll(jobsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	for id, body := range map[string]string{
		"20261231T100000Z-00000001": `{"id":"20261231T100000Z-00000001","kind":"fetch","state":"succeeded","actor":"w","created":"2026-12-31T10:00:00Z"}`,
		"20261231T110000Z-00000002": `{"id":"20261231T110000Z-00000002","kind":"routine","state":"failed","actor":"w","params":{"routine":"night"},"created":"2026-12-31T11:00:00Z"}`,
	} {
		if err := os.WriteFile(filepath.Join(jobsDir, id+".json"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	_ = os.WriteFile(filepath.Join(dir, "schedules.json"), []byte(`[{"id":"a"},{"id":"b"}]`), 0o600)
	_ = os.WriteFile(filepath.Join(dir, jobAlertsOff), nil, 0o600)

	st := readPhoneStatus(dir)
	if st.JobAlerts || st.Schedules != 2 || st.ShortcutConfigured {
		t.Errorf("status = %+v", st)
	}
	if len(st.Jobs) != 2 || st.Jobs[0].Kind != "routine" || st.Jobs[0].Detail != "night" {
		t.Errorf("jobs (newest first) = %+v", st.Jobs)
	}
}
