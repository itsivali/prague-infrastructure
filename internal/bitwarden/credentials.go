package bitwarden

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

// Stored credentials and signing in (issue #162).
//
// The SOPS-decrypted API key (BW_CLIENTID_FILE, BW_CLIENTSECRET_FILE) signs
// in without the new-device code Bitwarden emails for an email+password
// sign-in; the master password (BW_MASTER_PASSWORD_FILE) then unlocks.

// ErrVerificationRequired means the server wants a code (new device or
// two-step login) before an email+password sign-in completes.
var ErrVerificationRequired = errors.New("bitwarden asked for a verification code")

// StoredCredentials are the secrets available without typing.
type StoredCredentials struct {
	Email        string
	Password     string
	ClientID     string
	ClientSecret string
}

// CanSignIn reports whether the stored credentials can log in and unlock.
func (c StoredCredentials) CanSignIn() bool {
	return c.ClientID != "" && c.ClientSecret != "" && c.Password != ""
}

// CanUnlock reports whether a stored master password can unlock.
func (c StoredCredentials) CanUnlock() bool { return c.Password != "" }

// defaultFiles are the sops-nix paths prague declares (ivali.bitwarden.sops),
// used when the variable is unset (a session started before it existed);
// set to "" it means none.
var defaultFiles = map[string]string{
	"BW_MASTER_PASSWORD_FILE": "/run/secrets/bitwarden_password",
	"BW_CLIENTID_FILE":        "/run/secrets/bitwarden_clientid",
	"BW_CLIENTSECRET_FILE":    "/run/secrets/bitwarden_clientsecret",
}

func readEnvFile(name string) string {
	path, set := os.LookupEnv(name)
	if !set {
		path = defaultFiles[name]
	}
	if path == "" {
		return ""
	}
	// #nosec G304 G703 -- operator-configured SOPS secret paths.
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// LoadStoredCredentials reads the stored credentials from the files the
// environment names; missing ones are empty.
func LoadStoredCredentials() StoredCredentials {
	return StoredCredentials{
		Email:        readEnvFile("BW_SOPS_EMAIL_FILE"),
		Password:     readEnvFile("BW_MASTER_PASSWORD_FILE"),
		ClientID:     readEnvFile("BW_CLIENTID_FILE"),
		ClientSecret: readEnvFile("BW_CLIENTSECRET_FILE"),
	}
}

// SignInStored logs in with the stored API key when logged out, then
// unlocks with the stored master password. It never signs in with email
// and password, so no code is emailed.
func (c *Client) SignInStored(creds StoredCredentials) (string, error) {
	status, _ := c.GetVaultStatus()
	if status == "unauthenticated" {
		if creds.ClientID == "" || creds.ClientSecret == "" {
			return "", errors.New("no stored API key (BW_CLIENTID_FILE, BW_CLIENTSECRET_FILE)")
		}
		if err := c.Login(creds.ClientID, creds.ClientSecret); err != nil {
			return "", fmt.Errorf("API key sign-in: %w", err)
		}
	}
	if creds.Password == "" {
		return "", errors.New("no stored master password (BW_MASTER_PASSWORD_FILE)")
	}
	return c.Unlock(creds.Password)
}

// LoginPassword signs in with email and master password, with the emailed
// or two-step code when one is given. It returns the unlocked session, or
// ErrVerificationRequired when the server asks for a code.
func (c *Client) LoginPassword(email, password, code string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	args := []string{"login", email, "--passwordenv", "BW_PASS", "--raw"}
	if code != "" {
		args = append(args, "--method", "1", "--code", code)
	}
	// #nosec G204 -- fixed bw subcommand; email and code are arguments.
	cmd := exec.CommandContext(ctx, c.BwPath, args...)
	cmd.Stdin = nil
	stderr := new(strings.Builder)
	cmd.Stderr = stderr
	env := make([]string, 0, len(os.Environ())+1)
	for _, e := range os.Environ() {
		if !strings.HasPrefix(e, "BW_PASS=") {
			env = append(env, e)
		}
	}
	cmd.Env = append(env, "BW_PASS="+password)
	out, err := cmd.Output()
	if err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return "", errors.New("sign-in: Bitwarden did not answer (timeout)")
		}
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = strings.TrimSpace(string(out))
		}
		if needsCode(msg) {
			return "", fmt.Errorf("%w: %s", ErrVerificationRequired, msg)
		}
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("sign-in: %s", msg)
	}
	session := strings.TrimSpace(string(out))
	if session == "" {
		return "", errors.New("sign-in: no session returned")
	}
	return session, nil
}

func needsCode(msg string) bool {
	m := strings.ToLower(msg)
	for _, s := range []string{"new device", "verification", "two-step", "otp", "code"} {
		if strings.Contains(m, s) {
			return true
		}
	}
	return false
}

// hintFor turns a sign-in error into what to do next.
func hintFor(err error) string {
	m := strings.ToLower(err.Error())
	switch {
	case strings.Contains(m, "invalid_client") || strings.Contains(m, "api key sign-in") || strings.Contains(m, "client_id"):
		return "The stored API key was refused. Create a new one (web vault → Settings → Security → Keys → API key) and update secrets/bitwarden.yaml."
	case strings.Contains(m, "decryption operation failed"):
		return "The vault on this machine is still sealed with an older master password (it was changed elsewhere). Press [L] to log out, then [S] to sign in with the stored credentials."
	case strings.Contains(m, "incorrect") || strings.Contains(m, "invalid master password"):
		return "The master password was refused. If you changed it, update bitwarden_password in secrets/bitwarden.yaml."
	case strings.Contains(m, "timeout") || strings.Contains(m, "network") || strings.Contains(m, "fetch failed"):
		return "Bitwarden did not answer. Check the network and try again."
	case strings.Contains(m, "no stored"):
		return "Stored credentials are missing on this machine; type them instead."
	}
	return ""
}
