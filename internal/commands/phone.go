package commands

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/itsivali/prague-infrastructure/internal/app"
	"github.com/itsivali/prague-infrastructure/internal/jobs"
)

const (
	apiStateDir = "/var/lib/ivali-api"
	// jobAlertsOff, in the API's state directory, stops job pushes to the
	// phone (internal/api/notify.go) while it exists.
	jobAlertsOff = "job-alerts-off"
	phoneConf    = "/etc/ivali/phone.json"
)

type phoneStatus struct {
	API                string     `json:"api"`
	AppURL             string     `json:"app_url,omitempty"`
	JobAlerts          bool       `json:"job_alerts"`
	PushTopic          string     `json:"push_topic,omitempty"`
	ShortcutConfigured bool       `json:"shortcut_configured"`
	Schedules          int        `json:"schedules"`
	Jobs               []phoneJob `json:"jobs"`
}

type phoneJob struct {
	Kind    string    `json:"kind"`
	State   string    `json:"state"`
	Actor   string    `json:"actor"`
	Detail  string    `json:"detail,omitempty"`
	Created time.Time `json:"created"`
}

// CmdPhone is the prague phone app from the laptop: whether its API is up,
// recent jobs, and job pushes on or off. The Caelestia Settings app's
// "Phone & control plane" page runs it.
func CmdPhone(a *app.App) *cobra.Command {
	dir := func() string { return envOr("IVALI_API_STATE_DIR", apiStateDir) }
	show := func() error {
		st := readPhoneStatus(dir())
		if a.JSONOutput {
			b, err := json.MarshalIndent(st, "", "  ")
			if err != nil {
				return err
			}
			fmt.Println(string(b))
			return nil
		}
		fmt.Printf("API        %s\n", st.API)
		if st.AppURL != "" {
			fmt.Printf("App        %s\n", st.AppURL)
		}
		fmt.Printf("Job pushes %s\n", map[bool]string{true: "on", false: "off"}[st.JobAlerts])
		fmt.Printf("iPhone     %s\n", map[bool]string{true: "Focus sync set up", false: "Focus sync not set up"}[st.ShortcutConfigured])
		fmt.Printf("Schedules  %d\n", st.Schedules)
		for _, j := range st.Jobs {
			fmt.Printf("  %-9s %-11s %s %s\n", j.Kind, j.State, j.Created.Local().Format("Jan 2 15:04"), j.Detail)
		}
		return nil
	}

	cmd := &cobra.Command{
		Use:   "phone",
		Short: "The phone app's control plane from the laptop",
		Long: `Show the prague phone app's side of the laptop: whether the API is
running, its address, recent jobs, schedules, iPhone Focus sync, and
whether finished jobs are pushed to the phone.

  ivali phone                 status
  ivali phone alerts off      stop job pushes (alerts from notify.sh stay)
  ivali phone alerts on`,
		Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error { return show() },
	}
	alerts := &cobra.Command{
		Use:       "alerts on|off",
		Short:     "Turn job pushes to the phone on or off",
		Args:      cobra.ExactArgs(1),
		ValidArgs: []string{"on", "off"},
		RunE: func(_ *cobra.Command, args []string) error {
			flag := filepath.Join(dir(), jobAlertsOff)
			switch args[0] {
			case "on":
				if err := os.Remove(flag); err != nil && !os.IsNotExist(err) {
					return err
				}
			case "off":
				if err := os.WriteFile(flag, []byte(time.Now().Format(time.RFC3339)+"\n"), 0o600); err != nil {
					return err
				}
			default:
				return fmt.Errorf("alerts: on or off")
			}
			return show()
		},
	}
	cmd.AddCommand(alerts)
	return cmd
}

func readPhoneStatus(dir string) phoneStatus {
	st := phoneStatus{API: "unknown", Jobs: []phoneJob{}}
	if out, err := exec.Command("systemctl", "is-active", "operations-web-ui.service").Output(); err == nil || len(out) > 0 {
		st.API = strings.TrimSpace(string(out))
	}
	if b, err := os.ReadFile(phoneConf); err == nil {
		var c struct {
			AppURL    string `json:"app_url"`
			PushTopic string `json:"push_topic"`
		}
		if json.Unmarshal(b, &c) == nil {
			st.AppURL, st.PushTopic = c.AppURL, c.PushTopic
		}
	}
	st.JobAlerts = !fileExists(filepath.Join(dir, jobAlertsOff))
	st.ShortcutConfigured = fileExists(filepath.Join(dir, "focus-shortcut.json"))
	if b, err := os.ReadFile(filepath.Join(dir, "schedules.json")); err == nil { // #nosec G304 -- the API's state file
		var all []json.RawMessage
		if json.Unmarshal(b, &all) == nil {
			st.Schedules = len(all)
		}
	}
	st.Jobs = recentJobs(filepath.Join(dir, "jobs"), 5)
	return st
}

// recentJobs reads the newest job records without opening the job store
// (jobs.New would mark the API's running jobs interrupted).
func recentJobs(dir string, n int) []phoneJob {
	out := []phoneJob{}
	paths, _ := filepath.Glob(filepath.Join(dir, "*.json"))
	sort.Sort(sort.Reverse(sort.StringSlice(paths))) // IDs start with the time
	for _, p := range paths {
		if len(out) == n {
			break
		}
		b, err := os.ReadFile(p) // #nosec G304 -- the API's job records
		if err != nil {
			continue
		}
		var j jobs.Job
		if json.Unmarshal(b, &j) != nil || j.ID == "" {
			continue
		}
		detail := j.Params["routine"] + j.Params["command"] + j.Params["check"] + j.Params["unit"]
		out = append(out, phoneJob{Kind: j.Kind, State: string(j.State), Actor: j.Actor, Detail: detail, Created: j.Created})
	}
	return out
}
