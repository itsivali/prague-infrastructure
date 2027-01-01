package api

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/itsivali/prague-infrastructure/internal/jobs"
	"github.com/itsivali/prague-infrastructure/internal/operations"
)

// Push is one notification to the operator's phone.
type Push struct {
	Title    string
	Message  string
	Priority int // ntfy: 1 (min) to 5 (max)
	Tags     string
	Click    string // opened when the notification is tapped
}

// Notifier delivers pushes. Replaceable in tests.
type Notifier interface {
	Push(ctx context.Context, p Push) error
}

// ntfyNotifier publishes to the self-hosted ntfy (services/ntfy), as
// scripts/notify.sh does: confFile holds url= and topic=, tokenFile the
// publish token. Both are read on every push, so a rotated token or a
// changed topic needs no restart, and a missing one means no push.
type ntfyNotifier struct {
	confFile, tokenFile string
	client              *http.Client
}

func newNtfyNotifier(confFile, tokenFile string) *ntfyNotifier {
	return &ntfyNotifier{confFile: confFile, tokenFile: tokenFile, client: &http.Client{Timeout: 10 * time.Second}}
}

func (n *ntfyNotifier) Push(ctx context.Context, p Push) error {
	conf, err := readKeyValues(n.confFile)
	if err != nil {
		return err
	}
	if conf["url"] == "" || conf["topic"] == "" {
		return fmt.Errorf("%s: url= and topic= are required", n.confFile)
	}
	token, err := os.ReadFile(n.tokenFile) // #nosec G304 -- operator-configured secret path
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimSuffix(conf["url"], "/")+"/"+conf["topic"], strings.NewReader(p.Message))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(strings.SplitN(string(token), "\n", 2)[0]))
	req.Header.Set("Title", p.Title)
	if p.Priority > 0 {
		req.Header.Set("Priority", fmt.Sprint(p.Priority))
	}
	if p.Tags != "" {
		req.Header.Set("Tags", p.Tags)
	}
	if p.Click != "" {
		req.Header.Set("Click", p.Click)
	}
	resp, err := n.client.Do(req) // #nosec G704 -- URL from the Nix-declared /etc/ivali/ntfy
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("ntfy: %s", resp.Status)
	}
	return nil
}

func readKeyValues(path string) (map[string]string, error) {
	b, err := os.ReadFile(path) // #nosec G304 -- Nix-declared config path
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		if k, v, ok := strings.Cut(strings.TrimSpace(sc.Text()), "="); ok {
			out[k] = v
		}
	}
	return out, sc.Err()
}

// longJob is how long a successful job must run before its success is
// pushed too: nobody waits on the phone for a two-second fetch.
const longJob = time.Minute

// jobPush decides whether a finished job is pushed, and how. Deploys and
// rollbacks are left out: the reconciler and rollback.sh already alert
// through scripts/notify.sh. Failures are always pushed; a success only
// when the job ran a while or was started by a schedule.
func jobPush(j jobs.Job, appURL string) (Push, bool) {
	switch j.Kind {
	case "deploy", "rollback":
		return Push{}, false
	}
	if j.State != jobs.Succeeded && j.State != jobs.Failed && j.State != jobs.Interrupted {
		return Push{}, false
	}
	scheduled := j.Params["schedule"] != ""
	if j.State == jobs.Succeeded && !scheduled && jobDuration(j) < longJob {
		return Push{}, false
	}

	host, _ := os.Hostname()
	p := Push{Title: fmt.Sprintf("%s · %s %s", host, jobSubject(j), j.State), Priority: 3, Tags: "white_check_mark"}
	switch j.State {
	case jobs.Failed:
		p.Priority, p.Tags = 4, "x"
	case jobs.Interrupted:
		p.Priority, p.Tags = 4, "warning"
	}
	if scheduled {
		p.Tags += ",alarm_clock"
	}

	var lines []string
	if d := jobDuration(j); d > 0 {
		lines = append(lines, "took "+d.Round(time.Second).String())
	}
	if j.Error != "" {
		lines = append(lines, truncate(j.Error, 300))
	}
	if tail := resultTail(j.Result, 3); tail != "" {
		lines = append(lines, tail)
	}
	p.Message = strings.Join(lines, "\n")
	if p.Message == "" {
		p.Message = string(j.State)
	}
	if appURL != "" {
		p.Click = strings.TrimSuffix(appURL, "/") + "/#jobs"
	}
	return p, true
}

// jobSubject names a job for a person: the routine, the check, the
// command's first word, else the kind.
func jobSubject(j jobs.Job) string {
	switch {
	case j.Params["routine"] != "":
		return "routine " + j.Params["routine"]
	case j.Kind == "check" && j.Params["check"] != "":
		return "check " + j.Params["check"]
	case j.Kind == "shell" && j.Params["command"] != "":
		return "shell: " + truncate(j.Params["command"], 40)
	}
	return j.Kind
}

func jobDuration(j jobs.Job) time.Duration {
	if j.Started == nil || j.Finished == nil {
		return 0
	}
	return j.Finished.Sub(*j.Started)
}

// resultTail is the last n lines of a session command's output.
func resultTail(raw json.RawMessage, n int) string {
	var res operations.CommandResult
	if len(raw) == 0 || json.Unmarshal(raw, &res) != nil {
		return ""
	}
	lines := strings.Split(strings.TrimRight(res.Output, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return truncate(strings.TrimSpace(strings.Join(lines, "\n")), 400)
}

// alertJob pushes a finished job when jobPush says so. It never blocks the
// job manager: the push runs on its own goroutine with its own deadline.
func (s *Server) alertJob(j jobs.Job) {
	if p, ok := jobPush(j, s.appURL); ok {
		s.push("job "+j.ID, p)
	}
}

// focusPush is the push for a Focus change from the iPhone or a schedule
// that did not fully apply: nobody is looking at the laptop to notice, and
// a Shortcut only sees an error, not warnings. Changes made in the app show
// their warnings there.
func focusPush(mode, state, source string, st *operations.FocusStatus, appURL string) (Push, bool) {
	if st == nil || len(st.Warnings) == 0 || (source != "shortcut" && source != "schedule") {
		return Push{}, false
	}
	label := mode
	for _, m := range st.Modes {
		if strings.EqualFold(m.Name, mode) || strings.EqualFold(m.Label, mode) {
			label = m.Label
		}
	}
	host, _ := os.Hostname()
	by := map[string]string{"shortcut": "from your iPhone", "schedule": "by a schedule"}[source]
	lines := []string{fmt.Sprintf("%s Focus was turned %s %s, but these steps did not apply:", label, state, by)}
	for _, w := range st.Warnings {
		lines = append(lines, "• "+truncate(w, 200))
	}
	p := Push{Title: fmt.Sprintf("%s · %s Focus not fully applied", host, label), Message: strings.Join(lines, "\n"), Priority: 4, Tags: "warning"}
	if appURL != "" {
		p.Click = strings.TrimSuffix(appURL, "/") + "/#focus"
	}
	return p, true
}

// push sends p to the phone on its own goroutine, unless pushes are off
// (`ivali phone alerts off`, Settings -> Phone & control plane).
func (s *Server) push(what string, p Push) {
	if s.notifier == nil {
		return
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(filepath.Clean(s.jobsDir)), "job-alerts-off")); err == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := s.notifier.Push(ctx, p); err != nil {
			log.Printf("%s: push: %v", what, err)
		}
	}()
}
