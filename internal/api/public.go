package api

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Public read-only status (issue #157).
//
// Tailscale Funnel publishes the public socket to the internet for the
// project page. PublicHandler is deliberately not Handler: it has one
// route, GET /status, reads no identity header, and changes nothing. It
// shows what anyone may see — overall state, generation, short commit,
// uptime and each check's name and pass/fail — never a check's message,
// which can carry addresses and paths. A health check runs commands, so
// the answer is cached for publicStatusTTL whatever the number of visitors.

const publicStatusTTL = 30 * time.Second

type publicCheck struct {
	Name    string `json:"name"`
	Healthy bool   `json:"healthy"`
}

type publicStatus struct {
	Status        string        `json:"status"`
	Healthy       bool          `json:"healthy"`
	Generation    int           `json:"generation,omitempty"`
	Commit        string        `json:"commit,omitempty"`
	UptimeSeconds int64         `json:"uptime_seconds,omitempty"`
	CheckedAt     string        `json:"checked_at,omitempty"`
	Checks        []publicCheck `json:"checks"`
}

// publicCache holds the last public status and when it expires.
type publicCache struct {
	mu      sync.Mutex
	body    []byte
	code    int
	expires time.Time
}

// PublicHandler is the handler for the public (Funnel) socket.
func (s *Server) PublicHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		h.Set("Referrer-Policy", "no-referrer")
		if r.URL.Path != "/status" {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			h.Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		code, body := s.publicStatus(r)
		// Public data and no credentials: any page may read it.
		h.Set("Access-Control-Allow-Origin", "*")
		h.Set("Content-Type", "application/json")
		h.Set("Cache-Control", "public, max-age="+strconv.Itoa(int(publicStatusTTL.Seconds())))
		w.WriteHeader(code)
		if r.Method == http.MethodGet {
			_, _ = w.Write(body)
		}
	})
}

// publicStatus returns the cached status, refreshing it when it expired.
func (s *Server) publicStatus(r *http.Request) (int, []byte) {
	c := &s.public
	c.mu.Lock()
	defer c.mu.Unlock()
	now := s.clock()
	if c.body != nil && now.Before(c.expires) {
		return c.code, c.body
	}

	st, code := publicStatus{Status: "unknown", Checks: []publicCheck{}}, http.StatusServiceUnavailable
	health, err := s.health.Check(r.Context())
	if err == nil && health == nil {
		err = errors.New("no health result")
	}
	if err != nil {
		log.Printf("public status: health check: %v", err)
	} else {
		code = http.StatusOK
		st.Status, st.Healthy, st.Generation = health.Status, health.Healthy, health.NixOSGen
		st.Commit = health.GitCommit
		if len(st.Commit) > 7 {
			st.Commit = st.Commit[:7]
		}
		if !health.Timestamp.IsZero() {
			st.CheckedAt = health.Timestamp.UTC().Format(time.RFC3339)
		}
		for name, comp := range health.Components {
			st.Checks = append(st.Checks, publicCheck{Name: name, Healthy: comp.Healthy})
		}
		sort.Slice(st.Checks, func(i, j int) bool { return st.Checks[i].Name < st.Checks[j].Name })
		if s.uptime != nil {
			if up, err := s.uptime(); err == nil {
				st.UptimeSeconds = int64(up.Seconds())
			}
		}
	}
	body, _ := json.Marshal(st)
	c.body, c.code, c.expires = body, code, now.Add(publicStatusTTL)
	return code, body
}

// systemUptime reads the kernel's uptime.
func systemUptime() (time.Duration, error) {
	b, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return 0, err
	}
	f := strings.Fields(string(b))
	if len(f) == 0 {
		return 0, errors.New("empty /proc/uptime")
	}
	secs, err := strconv.ParseFloat(f[0], 64)
	if err != nil {
		return 0, err
	}
	return time.Duration(secs * float64(time.Second)), nil
}
