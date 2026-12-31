package commands

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/itsivali/prague-infrastructure/internal/api"
	"github.com/itsivali/prague-infrastructure/internal/app"
)

func CmdAPI(a *app.App) *cobra.Command {
	var addr string
	var insecure bool

	cmd := &cobra.Command{
		Use:   "api",
		Short: "Start the operations API server",
		Long: `Start the internal operations API server providing typed HTTP endpoints
for health, deployments, services, drift detection, and audit.

This server is intended to be run as a systemd service and accessed
via Tailscale Serve.

Authentication is required by default. Every caller is a named operator
with a role (viewer, operator, admin) and its own bearer token, listed in
IVALI_API_OPERATORS_FILE: a JSON array of {"name", "role", "token_file",
"signing_key_file"}
(services/web-ui writes it from ivali.services.webUI.operators; each
token_file is a SOPS secret). Tokens must be at least 32 characters and
distinct. viewer reads state, jobs and events; operator also restarts
allowlisted services and reads the audit log; admin also deploys and rolls
back. A call below its route's role is refused (403) and audited. GET
/api/v1/me returns the caller.

Mutating endpoints additionally require HMAC-SHA256 request signing
(contract v2): sign "<METHOD>\n<path>\n<unix-ts>\n<nonce>\n<hex sha256(body)>"
and send X-Request-Timestamp, X-Request-Nonce and X-Request-Signature. Each
operator signs with its own signing_key_file (operator and admin roles; the
key is never sent): a signature made with any other key, or the bearer
token, is refused. Each nonce is accepted once within the 5-minute window.
The served repository is REPO_DIR (else the detected root) and must contain
flake.nix.

Routes: /api/v1 is the versioned contract (docs/api/openapi.yaml): JSON
envelopes, X-Request-ID on every response, internal errors without detail.
Deploys, rollbacks and service restarts run as durable background jobs
(POST → 202, then GET /api/v1/jobs/{id}); the unversioned /api/* routes
were removed. Privileged steps go through polkit (start the reconciler,
restart allowlisted units) and the gitops-activate boundary, never sudo.
Rollbacks run IVALI_API_ROLLBACK_SCRIPT (services/web-ui sets the packaged
rollback.sh), else the repository's scripts/rollback.sh.

The phone web app (issue #145): IVALI_API_WEB_DIR is served at /, and
IVALI_API_TAILNET_SOCKET is the Unix socket Tailscale Serve proxies to.
There the caller is the operator whose tailscale_login matches Serve's
Tailscale-User-Login, and a mutation carries the operator PIN
(X-Ivali-PIN, checked against the bcrypt hash in IVALI_API_PIN_HASH_FILE)
instead of a signature; 5 wrong PINs lock PIN actions for 15 minutes.
IVALI_API_ALLOWED_ORIGINS lists the browser origins allowed (comma-
separated): the app's own tailnet origin (issue #151).

Laptop actions (issue #154): POST /api/v1/laptop/{lock,reboot,poweroff,
screenshot}. Lock locks the user's graphical session through logind;
reboot and power off go through systemd (polkit allows the API's user) and
wait for a running deploy; IVALI_API_GRIM is the screenshot tool;
IVALI_API_ROUTINES_FILE holds the routines the phone may run (#170).

Public status (issue #157): IVALI_API_PUBLIC_SOCKET is the Unix socket
Tailscale Funnel publishes to the internet. It answers only GET /status:
overall state, generation, short commit, uptime and each check's name and
pass/fail, cached for 30 seconds; no identity, no messages, no actions.

Use --insecure to disable authentication (development only); every caller
is then "insecure" with the admin role.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			repoDir, err := apiRepoDir(a.RootDir, os.Getenv("REPO_DIR"))
			if err != nil {
				return err
			}

			// Operators (issue #123): IVALI_API_OPERATORS_FILE, written by
			// services/web-ui, names each operator, its role and its token's
			// SOPS secret file.
			var operators []api.Operator
			if manifest := os.Getenv("IVALI_API_OPERATORS_FILE"); manifest != "" {
				operators, err = loadOperators(manifest)
				if err != nil {
					return err
				}
			}

			cfg := api.Config{
				Addr:      addr,
				RepoDir:   repoDir,
				Operators: operators,
				Insecure:  insecure,
				// Set by services/web-ui (issue #121): where job records live
				// and which units may be restarted (the polkit rule's list).
				JobsDir:          os.Getenv("IVALI_API_JOBS_DIR"),
				RollbackScript:   os.Getenv("IVALI_API_ROLLBACK_SCRIPT"),
				RestartableUnits: parseUnitList(os.Getenv("IVALI_API_RESTARTABLE_UNITS")),
				// The phone web app (issue #145): its files, the Tailscale
				// Serve socket, and the operator PIN's bcrypt hash.
				WebDir:        os.Getenv("IVALI_API_WEB_DIR"),
				TailnetSocket: os.Getenv("IVALI_API_TAILNET_SOCKET"),
				// The app's own tailnet origin (issue #151): browsers send
				// it on the app's assets and every POST.
				AllowedOrigins: parseUnitList(os.Getenv("IVALI_API_ALLOWED_ORIGINS")),
				// Laptop actions (issue #154): the screenshot tool.
				Grim:           os.Getenv("IVALI_API_GRIM"),
				RoutinesFile:   os.Getenv("IVALI_API_ROUTINES_FILE"),
				NtfyFile:       os.Getenv("IVALI_API_NTFY_FILE"),
				NtfyTokenFile:  os.Getenv("IVALI_API_NTFY_TOKEN_FILE"),
				AppURL:         os.Getenv("IVALI_API_APP_URL"),
				FocusModesFile: os.Getenv("IVALI_API_FOCUS_MODES_FILE"),
				FocusStateFile: os.Getenv("IVALI_API_FOCUS_STATE_FILE"),
				// The public read-only status socket (issue #157).
				PublicSocket: os.Getenv("IVALI_API_PUBLIC_SOCKET"),
			}
			if f := os.Getenv("IVALI_API_PIN_HASH_FILE"); f != "" {
				hash, err := readSecretFile(f)
				if err != nil {
					return fmt.Errorf("operator PIN: %w", err)
				}
				cfg.PINHash = []byte(hash)
			}

			server := api.NewServer(cfg)
			if err := server.Start(); err != nil {
				return fmt.Errorf("api server failed: %w", err)
			}
			return nil
		},
	}

	cmd.Flags().StringVar(&addr, "addr", "127.0.0.1:8080", "Address to listen on")
	cmd.Flags().BoolVar(&insecure, "insecure", false, "Disable authentication (development only)")

	return cmd
}

func init() {
	// Register the api command when the app is created
	// This is called from root.go
}

// apiRepoDir picks the repository the API serves: REPO_DIR (set by the
// web UI service) wins over the detected repository root. Either way it
// must contain flake.nix, so the API never operates on an unrelated
// directory.
func apiRepoDir(rootDir, envDir string) (string, error) {
	dir := envDir
	if dir == "" {
		dir = rootDir
	}
	if dir == "" {
		return "", fmt.Errorf("no repository: set REPO_DIR or run inside the repository")
	}
	if !filepath.IsAbs(dir) {
		return "", fmt.Errorf("REPO_DIR must be an absolute path, got %q", dir)
	}
	dir = filepath.Clean(dir)
	// #nosec G703 -- operator-configured absolute repository path (the web UI
	// unit's REPO_DIR), cleaned above; only its flake.nix is stat'ed.
	if _, err := os.Stat(filepath.Join(dir, "flake.nix")); err != nil {
		return "", fmt.Errorf("REPO_DIR %s does not contain flake.nix", dir)
	}
	return dir, nil
}

// parseUnitList splits a comma-separated unit list, dropping blanks.
func parseUnitList(s string) []string {
	var units []string
	for _, u := range strings.Split(s, ",") {
		if u = strings.TrimSpace(u); u != "" {
			units = append(units, u)
		}
	}
	return units
}

// operatorEntry is one line of the operator manifest.
type operatorEntry struct {
	Name           string `json:"name"`
	Role           string `json:"role"`
	TokenFile      string `json:"token_file"`
	SigningKeyFile string `json:"signing_key_file,omitempty"`
	TailscaleLogin string `json:"tailscale_login,omitempty"`
}

// loadOperators reads the operator manifest and each operator's token file
// (trailing newline removed). Errors name the operator or file, never a
// token. The API validates the set itself when it starts.
func loadOperators(manifest string) ([]api.Operator, error) {
	raw, err := os.ReadFile(manifest) // #nosec G304 G703 -- operator-configured path from the unit environment, not request input
	if err != nil {
		return nil, fmt.Errorf("read operator manifest: %w", err)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var entries []operatorEntry
	if err := dec.Decode(&entries); err != nil {
		return nil, fmt.Errorf("parse operator manifest %s: %w", manifest, err)
	}
	ops := make([]api.Operator, 0, len(entries))
	for _, e := range entries {
		role, err := api.ParseRole(e.Role)
		if err != nil {
			return nil, fmt.Errorf("operator %q: %w", e.Name, err)
		}
		tok, err := os.ReadFile(e.TokenFile) // #nosec G304 G703 -- SOPS secret path from the operator manifest, not request input
		if err != nil {
			return nil, fmt.Errorf("operator %q: read token file: %w", e.Name, err)
		}
		token := strings.TrimRight(string(tok), "\r\n")
		if token == "" {
			return nil, fmt.Errorf("operator %q: token file %s is empty", e.Name, e.TokenFile)
		}
		op := api.Operator{Name: e.Name, Role: role, Token: token, TailscaleLogin: e.TailscaleLogin}
		if e.SigningKeyFile != "" {
			key, err := readSecretFile(e.SigningKeyFile)
			if err != nil {
				return nil, fmt.Errorf("operator %q: signing key: %w", e.Name, err)
			}
			op.SigningKey = key
		}
		ops = append(ops, op)
	}
	return ops, nil
}

// readSecretFile reads a secret file, trailing newline removed; empty is an
// error. Errors name the file, never its content.
func readSecretFile(path string) (string, error) {
	b, err := os.ReadFile(path) // #nosec G304 G703 -- SOPS secret path from the operator manifest, not request input
	if err != nil {
		return "", fmt.Errorf("read %s: %w", path, err)
	}
	v := strings.TrimRight(string(b), "\r\n")
	if v == "" {
		return "", fmt.Errorf("%s is empty", path)
	}
	return v, nil
}
