package api

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writePending(t *testing.T, dir, commit, token string, deadline time.Time) {
	t.Helper()
	sum := sha256.Sum256([]byte(token))
	body := fmt.Sprintf(`{"commit":%q,"token_sha256":%q,"deadline":%d,"files":["ssh/daemon.nix"]}`, commit, hex.EncodeToString(sum[:]), deadline.Unix())
	if err := os.WriteFile(filepath.Join(dir, "pending-keep.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func keepToken(t *testing.T, s *Server, token string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, v1Prefix+"/deployments/keep-token?token="+token, nil)
	req.RemoteAddr = "@"
	req.Header.Set("Tailscale-User-Login", adminLogin)
	w := httptest.NewRecorder()
	s.TailnetHandler().ServeHTTP(w, req)
	return w
}

func TestKeep_PendingAndKeepWithThePIN(t *testing.T) {
	s, _ := newTailnetServer(t)
	s.keepDir = t.TempDir()

	if w := tailnet(t, s, http.MethodGet, v1Prefix+"/deployments/pending-keep", viewerLogin, ""); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"data":{"pending":null,"last":null}`) {
		t.Fatalf("nothing pending: %d %s", w.Code, w.Body.String())
	}
	if w := tailnetBody(t, s, v1Prefix+"/deployments/keep", `{}`, adminLogin, testPIN); w.Code != http.StatusNotFound {
		t.Errorf("keep with nothing pending: %d", w.Code)
	}

	writePending(t, s.keepDir, "abc1234", "secret", time.Now().Add(5*time.Minute))
	if w := tailnet(t, s, http.MethodGet, v1Prefix+"/deployments/pending-keep", viewerLogin, ""); !strings.Contains(w.Body.String(), `"commit":"abc1234"`) || strings.Contains(w.Body.String(), "token") {
		t.Errorf("pending: %s", w.Body.String())
	}
	if w := tailnetBody(t, s, v1Prefix+"/deployments/keep", `{}`, adminLogin, ""); w.Code == http.StatusOK {
		t.Errorf("kept without the PIN")
	}
	if w := tailnetBody(t, s, v1Prefix+"/deployments/keep", `{}`, adminLogin, testPIN); w.Code != http.StatusOK {
		t.Fatalf("keep: %d %s", w.Code, w.Body.String())
	}
	if b, _ := os.ReadFile(filepath.Join(s.keepDir, "keep")); string(b) != "abc1234\n" {
		t.Errorf("keep file = %q", b)
	}
	// The app is told how it ended, and by what.
	_ = os.Remove(filepath.Join(s.keepDir, "pending-keep.json"))
	w := tailnet(t, s, http.MethodGet, v1Prefix+"/deployments/pending-keep", viewerLogin, "")
	if !strings.Contains(w.Body.String(), `"pending":null`) || !strings.Contains(w.Body.String(), `"outcome":"kept"`) || !strings.Contains(w.Body.String(), `"by":"the app"`) {
		t.Errorf("after keeping: %s", w.Body.String())
	}
}

func TestKeep_OldOutcomesAreNotShown(t *testing.T) {
	s, _ := newTailnetServer(t)
	s.keepDir = t.TempDir()
	old := fmt.Sprintf(`{"commit":"abc1234","outcome":"rolled_back","at":%q}`, time.Now().Add(-2*time.Hour).Format(time.RFC3339))
	if err := os.WriteFile(filepath.Join(s.keepDir, "last-keep.json"), []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	if w := tailnet(t, s, http.MethodGet, v1Prefix+"/deployments/pending-keep", viewerLogin, ""); !strings.Contains(w.Body.String(), `"last":null`) {
		t.Errorf("a two-hour-old outcome is shown: %s", w.Body.String())
	}
}

func TestKeep_TheButtonsTokenOnly(t *testing.T) {
	s, _ := newTailnetServer(t)
	s.keepDir = t.TempDir()
	writePending(t, s.keepDir, "abc1234", "secret", time.Now().Add(5*time.Minute))

	for _, tok := range []string{"", "wrong"} {
		if w := keepToken(t, s, tok); w.Code != http.StatusUnauthorized {
			t.Errorf("token %q: %d", tok, w.Code)
		}
	}
	if _, err := os.Stat(filepath.Join(s.keepDir, "keep")); err == nil {
		t.Fatalf("kept with a bad token")
	}
	if w := keepToken(t, s, "secret"); w.Code != http.StatusOK {
		t.Fatalf("keep-token: %d %s", w.Code, w.Body.String())
	}
	if b, _ := os.ReadFile(filepath.Join(s.keepDir, "last-keep.json")); !strings.Contains(string(b), `"by":"the phone notification"`) {
		t.Errorf("last-keep = %s", b)
	}

	// Past its deadline nothing is waiting, whatever the token.
	writePending(t, s.keepDir, "def5678", "secret", time.Now().Add(-time.Second))
	if w := keepToken(t, s, "secret"); w.Code != http.StatusNotFound {
		t.Errorf("expired: %d", w.Code)
	}
}
