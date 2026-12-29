package bitwarden

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// Issue #162: bw-tui could not sign in with the stored credentials.
//   - It signed in with email and master password, so Bitwarden sent a
//     new-device code by email that the TUI had no way to take. The API key
//     in SOPS (BW_CLIENTID_FILE / BW_CLIENTSECRET_FILE) needs no code.
//   - Shift+S never worked: Bubble Tea reports it as "S", which was typed
//     into the password field.
//   - The stored email was required for the stored sign-in, and none is set.
// The connect screen is now a menu: sign in with the stored credentials
// (API key, then the stored master password), unlock with the stored
// password, or type them; a verification code step when the server asks.

// fakeBw writes a bw stand-in that logs each call (args and the env vars
// it was given) and answers per the scenario files in dir.
func fakeBw(t *testing.T, status string, loginOut string, loginExit int) (bw, log string) {
	t.Helper()
	dir := t.TempDir()
	log = filepath.Join(dir, "calls")
	script := `#!/bin/sh
{ printf '%s' "$*"; printf ' |id=%s pass=%s' "${BW_CLIENTID:-}" "${BW_PASS:-}"; printf '\n'; } >> ` + log + `
case "$1" in
  status) printf '{"status":"` + status + `"}' ;;
  login)
    if [ "$2" = "--apikey" ]; then exit 0; fi
    printf '%s\n' "` + loginOut + `" >&2
    exit ` + string(rune('0'+loginExit)) + ` ;;
  unlock) printf 'SESSION-TOKEN' ;;
  list) printf '[]' ;;
  logout) printf 'You have logged out.' ;;
esac
`
	bw = filepath.Join(dir, "bw")
	if err := os.WriteFile(bw, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return bw, log
}

func calls(t *testing.T, log string) []string {
	t.Helper()
	b, _ := os.ReadFile(log)
	return strings.Split(strings.TrimSpace(string(b)), "\n")
}

func storedCreds(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	write := func(name, v string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(v+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	t.Setenv("BW_CLIENTID_FILE", write("id", "user.1234"))
	t.Setenv("BW_CLIENTSECRET_FILE", write("secret", "s3cret"))
	t.Setenv("BW_MASTER_PASSWORD_FILE", write("pass", "master-pw"))
	t.Setenv("BW_SOPS_EMAIL_FILE", "")
}

func TestLoadStoredCredentials(t *testing.T) {
	storedCreds(t)
	c := LoadStoredCredentials()
	if c.ClientID != "user.1234" || c.ClientSecret != "s3cret" || c.Password != "master-pw" {
		t.Errorf("got %+v", c)
	}
	if !c.CanSignIn() || !c.CanUnlock() {
		t.Error("API key and password stored, but CanSignIn/CanUnlock false")
	}
	t.Setenv("BW_CLIENTID_FILE", "")
	if LoadStoredCredentials().CanSignIn() {
		t.Error("CanSignIn without an API key")
	}
}

func TestSignInStored_UsesTheAPIKeyNeverTheEmail(t *testing.T) {
	storedCreds(t)
	bw, log := fakeBw(t, "unauthenticated", "", 0)
	c := NewClient(bw, "")
	session, err := c.SignInStored(LoadStoredCredentials())
	if err != nil {
		t.Fatal(err)
	}
	if session != "SESSION-TOKEN" {
		t.Errorf("session %q", session)
	}
	all := strings.Join(calls(t, log), "\n")
	if !strings.Contains(all, "login --apikey |id=user.1234") {
		t.Errorf("did not log in with the API key:\n%s", all)
	}
	if !strings.Contains(all, "unlock --raw --passwordenv BW_PASS |id= pass=master-pw") {
		t.Errorf("did not unlock with the stored password:\n%s", all)
	}
	for _, l := range calls(t, log) {
		if strings.HasPrefix(l, "login ") && !strings.HasPrefix(l, "login --apikey") {
			t.Errorf("signed in with email and password (sends an email code): %s", l)
		}
	}
}

func TestSignInStored_LockedOnlyUnlocks(t *testing.T) {
	storedCreds(t)
	bw, log := fakeBw(t, "locked", "", 0)
	if _, err := NewClient(bw, "").SignInStored(LoadStoredCredentials()); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.Join(calls(t, log), "\n"), "login") {
		t.Error("logged in again although already logged in (locked)")
	}
}

func TestLoginPassword_ServerAsksForACode(t *testing.T) {
	bw, _ := fakeBw(t, "unauthenticated", "New device verification required. Enter OTP sent to login email:", 1)
	_, err := NewClient(bw, "").LoginPassword("me@example.com", "pw", "")
	if !errors.Is(err, ErrVerificationRequired) {
		t.Errorf("err = %v, want ErrVerificationRequired", err)
	}
}

func TestLoginPassword_WithTheCode(t *testing.T) {
	bw, log := fakeBw(t, "unauthenticated", "", 1)
	_, _ = NewClient(bw, "").LoginPassword("me@example.com", "pw", "123456")
	all := strings.Join(calls(t, log), "\n")
	if !strings.Contains(all, "login me@example.com --passwordenv BW_PASS --raw --method 1 --code 123456") {
		t.Errorf("the code was not passed:\n%s", all)
	}
}

// ── The connect screen ────────────────────────────────────────────────

func connectModel(t *testing.T, status string) (*tuiModel, string) {
	t.Helper()
	storedCreds(t)
	bw, log := fakeBw(t, status, "", 0)
	m := NewTUI(&Env{BwPath: bw, SessionFile: filepath.Join(t.TempDir(), "session")}, "")
	m.width, m.height = 100, 40
	m.mode = modeUnlock
	m.initUnlockModel()
	return m, log
}

func key(s string) tea.KeyMsg {
	switch s {
	case "enter":
		return tea.KeyMsg{Type: tea.KeyEnter}
	case "esc":
		return tea.KeyMsg{Type: tea.KeyEsc}
	case "down":
		return tea.KeyMsg{Type: tea.KeyDown}
	}
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)}
}

func TestConnect_MenuOffersTheStoredSignInFirst(t *testing.T) {
	m, _ := connectModel(t, "unauthenticated")
	view := m.View()
	for _, want := range []string{"Sign in with stored credentials", "Sign in with email", "API key", "no email code"} {
		if !strings.Contains(view, want) {
			t.Errorf("connect screen lacks %q:\n%s", want, view)
		}
	}
	if m.unlock.phase != phaseMenu || m.unlock.options[m.unlock.cursor].action != actionStored {
		t.Error("the stored sign-in is not the default choice")
	}
}

func TestConnect_EnterSignsInWithStoredCredentials(t *testing.T) {
	m, log := connectModel(t, "unauthenticated")
	_, cmd := m.Update(key("enter"))
	if m.unlock.phase != phaseWorking {
		t.Fatalf("phase %v, want working", m.unlock.phase)
	}
	msg := cmd()
	if _, ok := msg.(unlockSuccessMsg); !ok {
		t.Fatalf("got %#v, want unlockSuccessMsg", msg)
	}
	if !strings.Contains(strings.Join(calls(t, log), "\n"), "login --apikey") {
		t.Error("Enter did not use the API key")
	}
}

func TestConnect_ShiftSIsTheStoredSignInNotALetter(t *testing.T) {
	m, _ := connectModel(t, "locked")
	_, cmd := m.Update(key("S"))
	if cmd == nil || m.unlock.phase != phaseWorking {
		t.Fatalf("Shift+S (\"S\") did not start the stored sign-in; phase %v", m.unlock.phase)
	}
	if len(m.unlock.password) != 0 {
		t.Error("S was typed into the password")
	}
}

func TestConnect_TypingInTheFormTypesLetters(t *testing.T) {
	m, _ := connectModel(t, "unauthenticated")
	m.Update(key("down")) // Sign in with email and password
	m.Update(key("enter"))
	if m.unlock.phase != phaseForm {
		t.Fatalf("phase %v, want form", m.unlock.phase)
	}
	for _, r := range "Sam" {
		m.Update(key(string(r)))
	}
	if string(m.unlock.email) != "Sam" {
		t.Errorf("email %q, want Sam (S must type in a form)", string(m.unlock.email))
	}
	m.Update(key("esc"))
	if m.unlock.phase != phaseMenu {
		t.Error("Esc in the form does not go back to the menu")
	}
}

func TestConnect_AskedForACodeShowsTheCodeStep(t *testing.T) {
	m, _ := connectModel(t, "unauthenticated")
	m.unlock.phase = phaseWorking
	m.Update(unlockErrMsg{err: ErrVerificationRequired})
	if m.unlock.phase != phaseCode {
		t.Fatalf("phase %v, want code", m.unlock.phase)
	}
	if v := m.View(); !strings.Contains(v, "code") || !strings.Contains(v, "itsivali") && !strings.Contains(v, "email") {
		t.Errorf("code step does not say where the code went:\n%s", v)
	}
}

func TestConnect_ErrorsComeWithAHint(t *testing.T) {
	m, _ := connectModel(t, "unauthenticated")
	m.unlock.phase = phaseWorking
	m.Update(unlockErrMsg{err: errors.New("login: Username or password is incorrect. Try again.")})
	if m.unlock.phase != phaseMenu {
		t.Errorf("phase %v, want back to the menu", m.unlock.phase)
	}
	if v := m.View(); !strings.Contains(v, "incorrect") {
		t.Errorf("error not shown:\n%s", v)
	}
}

// New-repo issue #6: after the master password changed on another device,
// the CLI's local vault key was still sealed with the old password, so
// every unlock failed with "The decryption operation failed" and no hint.
// The fix is to log out and sign in again; the screen says so and offers it.
func TestHint_StaleVaultAfterPasswordChange(t *testing.T) {
	err := errors.New("unlock: ERROR bitwarden_crypto::keys::master_key: error=The decryption operation failed")
	h := hintFor(err)
	if !strings.Contains(h, "master password") || !strings.Contains(h, "[L]") {
		t.Errorf("hint %q does not explain the changed password or offer [L]", h)
	}
}

func TestConnect_LockedOffersLogOut(t *testing.T) {
	m, log := connectModel(t, "locked")
	if !strings.Contains(m.View(), "Log out") {
		t.Fatalf("locked screen offers no log out:\n%s", m.View())
	}
	_, cmd := m.Update(key("L"))
	if cmd == nil || m.unlock.phase != phaseWorking {
		t.Fatalf("L did not start a log out; phase %v", m.unlock.phase)
	}
	msg := cmd()
	if _, ok := msg.(loggedOutMsg); !ok {
		t.Fatalf("got %#v, want loggedOutMsg", msg)
	}
	if !strings.Contains(strings.Join(calls(t, log), "\n"), "logout") {
		t.Error("bw logout was not run")
	}
}
