package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/itsivali/prague-infrastructure/internal/jobs"
	"github.com/itsivali/prague-infrastructure/internal/operations"
)

func finished(kind string, state jobs.State, took time.Duration, params map[string]string) jobs.Job {
	start := time.Date(2026, 12, 31, 20, 0, 0, 0, time.UTC)
	end := start.Add(took)
	return jobs.Job{ID: "20261231T200000Z-0000beef", Kind: kind, State: state, Params: params, Started: &start, Finished: &end}
}

func TestJobPush_WhichJobsArePushed(t *testing.T) {
	out, _ := json.Marshal(operations.CommandResult{Output: "a\nb\nc\nd\nlast line\n"})
	for _, c := range []struct {
		name string
		job  jobs.Job
		push bool
		prio int
	}{
		{"a quick success", finished("fetch", jobs.Succeeded, 2*time.Second, nil), false, 0},
		{"a long success", finished("check", jobs.Succeeded, 5*time.Minute, map[string]string{"check": "all"}), true, 3},
		{"a scheduled success", finished("routine", jobs.Succeeded, time.Second, map[string]string{"routine": "night", "schedule": "aaaaaaaaaaaa"}), true, 3},
		{"a quick failure", finished("shell", jobs.Failed, time.Second, map[string]string{"command": "false"}), true, 4},
		{"interrupted", finished("pull", jobs.Interrupted, time.Second, nil), true, 4},
		{"still running", finished("check", jobs.Running, time.Hour, nil), false, 0},
		{"a deploy (notify.sh alerts it)", finished("deploy", jobs.Failed, time.Minute, nil), false, 0},
		{"a rollback (rollback.sh alerts it)", finished("rollback", jobs.Failed, time.Minute, nil), false, 0},
	} {
		c.job.Result = out
		p, ok := jobPush(c.job, "https://prague.example.ts.net/")
		if ok != c.push {
			t.Errorf("%s: pushed = %v, want %v", c.name, ok, c.push)
			continue
		}
		if !ok {
			continue
		}
		if p.Priority != c.prio || p.Click != "https://prague.example.ts.net/#jobs" || !strings.Contains(p.Message, "last line") || strings.Contains(p.Message, "\na\n") {
			t.Errorf("%s: push = %+v", c.name, p)
		}
	}
	p, _ := jobPush(finished("routine", jobs.Succeeded, time.Second, map[string]string{"routine": "night", "schedule": "x"}), "")
	if !strings.Contains(p.Title, "routine night succeeded") || !strings.Contains(p.Tags, "alarm_clock") {
		t.Errorf("scheduled push = %+v", p)
	}
}

func TestNtfyNotifier_PublishesWithTheToken(t *testing.T) {
	var got *http.Request
	var body string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got, body = r, string(b)
	}))
	defer srv.Close()

	dir := t.TempDir()
	conf, token := filepath.Join(dir, "ntfy"), filepath.Join(dir, "token")
	if err := os.WriteFile(conf, []byte("url="+srv.URL+"/\ntopic=prague\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(token, []byte("tk_secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	n := newNtfyNotifier(conf, token)
	if err := n.Push(context.Background(), Push{Title: "prague · check all failed", Message: "boom", Priority: 4, Tags: "x", Click: "https://a/#jobs"}); err != nil {
		t.Fatal(err)
	}
	if got.URL.Path != "/prague" || got.Header.Get("Authorization") != "Bearer tk_secret" || got.Header.Get("Priority") != "4" ||
		got.Header.Get("Click") != "https://a/#jobs" || got.Header.Get("Title") != "prague · check all failed" || body != "boom" {
		t.Errorf("request = %s %v %q", got.URL, got.Header, body)
	}

	// No token: an error, no request.
	_ = os.Remove(token)
	got = nil
	if err := n.Push(context.Background(), Push{Title: "t", Message: "m"}); err == nil || got != nil {
		t.Errorf("pushed without a token: %v", err)
	}
}

type fakeNotifier struct{ pushes chan Push }

func (f *fakeNotifier) Push(_ context.Context, p Push) error { f.pushes <- p; return nil }

func TestAlertJob_AFailedTaskIsPushed(t *testing.T) {
	s, d, _, _ := newDesktopServer(t)
	n := &fakeNotifier{pushes: make(chan Push, 4)}
	s.notifier = n
	d.err = &operations.ExitError{Code: 1}
	if w := tailnetBody(t, s, v1Prefix+"/shell", `{"command":"false"}`, adminLogin, testPIN); w.Code != http.StatusAccepted {
		t.Fatalf("shell: %d", w.Code)
	}
	s.tasks.Wait()
	select {
	case p := <-n.pushes:
		if !strings.Contains(p.Title, "shell: false failed") || p.Priority != 4 {
			t.Errorf("push = %+v", p)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no push for a failed shell job")
	}
}

func TestAlertJob_OffSwitch(t *testing.T) {
	s, d, _, _ := newDesktopServer(t)
	s.jobsDir = filepath.Join(t.TempDir(), "jobs")
	n := &fakeNotifier{pushes: make(chan Push, 4)}
	s.notifier = n
	if err := os.WriteFile(filepath.Join(filepath.Dir(s.jobsDir), "job-alerts-off"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	d.err = &operations.ExitError{Code: 1}
	if w := tailnetBody(t, s, v1Prefix+"/shell", `{"command":"false"}`, adminLogin, testPIN); w.Code != http.StatusAccepted {
		t.Fatalf("shell: %d", w.Code)
	}
	s.tasks.Wait()
	select {
	case p := <-n.pushes:
		t.Errorf("pushed while alerts are off: %+v", p)
	case <-time.After(200 * time.Millisecond):
	}
}
