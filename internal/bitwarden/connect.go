package bitwarden

import (
	"errors"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// The connect screen (issue #162): a menu of ways in, chosen with the
// arrows and Enter or a hotkey; a form only when typing; a code step when
// Bitwarden asks for one; a spinner with what is happening; errors with
// what to do. Hotkeys work only in the menu, so letters type in a form.

type connectPhase int

const (
	phaseMenu connectPhase = iota
	phaseForm
	phaseCode
	phaseWorking
)

type connectAction int

const (
	actionStored connectAction = iota
	actionEmail
	actionType
	actionLogout
	actionQuit
)

type connectOption struct {
	action connectAction
	key    string
	label  string
	desc   string
}

type unlockModel struct {
	status  string // "unauthenticated" or "locked"
	account string // the logged-in account's email, when bw knows it
	creds   StoredCredentials

	phase   connectPhase
	options []connectOption
	cursor  int

	email       []rune
	password    []rune
	code        []rune
	activeField int // form: 0 email, 1 password
	working     string
	err         string
	hint        string
}

type spinnerTickMsg struct{}

// loggedOutMsg: the CLI logged out; the screen offers signing in again.
type loggedOutMsg struct{}

var spinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

func spinnerTick() tea.Cmd {
	return tea.Tick(120*time.Millisecond, func(time.Time) tea.Msg { return spinnerTickMsg{} })
}

func (m *tuiModel) initUnlockModel() {
	status, account := m.client.StatusAndAccount()
	if status == "" || status == "unknown" {
		status = "locked"
	}
	u := &unlockModel{status: status, account: account, creds: LoadStoredCredentials()}
	if u.creds.Email != "" {
		u.email = []rune(u.creds.Email)
	} else if account != "" {
		u.email = []rune(account)
	}
	if status == "unauthenticated" {
		if u.creds.CanSignIn() {
			u.options = append(u.options, connectOption{actionStored, "S", "Sign in with stored credentials", "API key + stored master password · no email code"})
		}
		u.options = append(u.options, connectOption{actionEmail, "E", "Sign in with email and password", "Bitwarden may email you a verification code"})
	} else {
		if u.creds.CanUnlock() {
			u.options = append(u.options, connectOption{actionStored, "S", "Unlock with stored password", "the master password from SOPS"})
		}
		u.options = append(u.options, connectOption{actionType, "P", "Type master password", ""})
		u.options = append(u.options, connectOption{actionLogout, "L", "Log out", "then sign in again, e.g. after the master password changed"})
	}
	u.options = append(u.options, connectOption{actionQuit, "Q", "Quit", ""})
	m.unlock = u
}

func (m *tuiModel) handleUnlockKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.unlock == nil {
		m.initUnlockModel()
	}
	u := m.unlock
	if msg.String() == "ctrl+c" {
		return m, tea.Quit
	}
	switch u.phase {
	case phaseWorking:
		return m, nil
	case phaseMenu:
		return m.handleMenuKey(msg)
	case phaseForm:
		return m.handleFormKey(msg)
	case phaseCode:
		return m.handleCodeKey(msg)
	}
	return m, nil
}

func (m *tuiModel) handleMenuKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	u := m.unlock
	switch msg.String() {
	case "esc", "q", "Q":
		return m, tea.Quit
	case "up", "k":
		u.cursor = (u.cursor + len(u.options) - 1) % len(u.options)
	case "down", "j", "tab":
		u.cursor = (u.cursor + 1) % len(u.options)
	case "enter":
		return m.choose(u.options[u.cursor].action)
	default:
		for i, o := range u.options {
			if strings.EqualFold(msg.String(), o.key) {
				u.cursor = i
				return m.choose(o.action)
			}
		}
	}
	return m, nil
}

func (m *tuiModel) choose(a connectAction) (tea.Model, tea.Cmd) {
	u := m.unlock
	u.err, u.hint = "", ""
	switch a {
	case actionQuit:
		return m, tea.Quit
	case actionStored:
		u.phase = phaseWorking
		if u.status == "unauthenticated" {
			u.working = "Signing in with the stored API key, then unlocking…"
		} else {
			u.working = "Unlocking with the stored password…"
		}
		creds := u.creds
		return m, func() tea.Msg {
			s, err := m.client.SignInStored(creds)
			if err != nil {
				return unlockErrMsg{err: err}
			}
			return unlockSuccessMsg{session: s}
		}
	case actionLogout:
		u.phase, u.working = phaseWorking, "Logging out…"
		return m, func() tea.Msg {
			if err := m.client.Logout(); err != nil {
				return unlockErrMsg{err: err}
			}
			return loggedOutMsg{}
		}
	case actionEmail, actionType:
		u.phase = phaseForm
		u.password = nil
		u.activeField = 1
		if a == actionEmail && len(u.email) == 0 {
			u.activeField = 0
		}
	}
	return m, nil
}

func (m *tuiModel) handleFormKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	u := m.unlock
	login := u.status == "unauthenticated"
	switch msg.String() {
	case "esc":
		u.phase = phaseMenu
		return m, nil
	case "tab", "shift+tab", "up", "down":
		if login {
			u.activeField = 1 - u.activeField
		}
	case "ctrl+p":
		if u.creds.CanUnlock() {
			u.password = []rune(u.creds.Password)
			u.activeField = 1
		}
	case "backspace":
		f := m.formField()
		if len(*f) > 0 {
			*f = (*f)[:len(*f)-1]
		}
	case "enter":
		if login && len(u.email) == 0 {
			u.err, u.hint = "Enter your Bitwarden email.", ""
			return m, nil
		}
		if len(u.password) == 0 {
			u.err, u.hint = "Enter your master password.", ""
			return m, nil
		}
		return m, m.submit("")
	default:
		if isPrintableKey(msg) {
			f := m.formField()
			*f = append(*f, msg.Runes...)
		}
	}
	return m, nil
}

func (m *tuiModel) formField() *[]rune {
	if m.unlock.status == "unauthenticated" && m.unlock.activeField == 0 {
		return &m.unlock.email
	}
	return &m.unlock.password
}

func (m *tuiModel) handleCodeKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	u := m.unlock
	switch msg.String() {
	case "esc":
		u.phase, u.code = phaseMenu, nil
	case "backspace":
		if len(u.code) > 0 {
			u.code = u.code[:len(u.code)-1]
		}
	case "enter":
		if len(u.code) == 0 {
			u.err = "Enter the code from the email."
			return m, nil
		}
		return m, m.submit(string(u.code))
	default:
		if isPrintableKey(msg) && len(u.code) < 12 {
			u.code = append(u.code, msg.Runes...)
		}
	}
	return m, nil
}

// submit signs in (logged out) or unlocks (locked) with what was typed.
func (m *tuiModel) submit(code string) tea.Cmd {
	u := m.unlock
	u.phase, u.err, u.hint = phaseWorking, "", ""
	email, pass := string(u.email), string(u.password)
	if u.status == "unauthenticated" {
		u.working = "Signing in as " + email + "…"
		return func() tea.Msg {
			s, err := m.client.LoginPassword(email, pass, code)
			if err != nil {
				return unlockErrMsg{err: err}
			}
			return unlockSuccessMsg{session: s}
		}
	}
	u.working = "Unlocking…"
	return func() tea.Msg {
		s, err := m.client.Unlock(pass)
		if err != nil {
			return unlockErrMsg{err: err}
		}
		return unlockSuccessMsg{session: s}
	}
}

// connectFailed handles a failed sign-in or unlock.
func (m *tuiModel) connectFailed(err error) {
	u := m.unlock
	if u == nil {
		return
	}
	if errors.Is(err, ErrVerificationRequired) {
		u.phase, u.code, u.err, u.hint = phaseCode, nil, "", ""
		return
	}
	u.phase = phaseMenu
	u.err = err.Error()
	u.hint = hintFor(err)
}

// ── Rendering ─────────────────────────────────────────────────────────

func check(ok bool) string {
	if ok {
		return lipgloss.NewStyle().Foreground(clrGreen).Render("✓")
	}
	return lipgloss.NewStyle().Foreground(clrRed).Render("✗")
}

func (m *tuiModel) renderUnlock() string {
	if m.unlock == nil {
		m.initUnlockModel()
	}
	u := m.unlock
	w := min(72, m.width-4)

	state := "Locked"
	if u.status == "unauthenticated" {
		state = "Logged out"
	}
	title := styleTitleBar.Render(" 🔐 Bitwarden — " + state + " ")

	var card strings.Builder
	label := lipgloss.NewStyle().Foreground(clrDim).Width(10)
	fmt.Fprintf(&card, "%s %s\n", label.Render("Vault"), state)
	if u.account != "" {
		fmt.Fprintf(&card, "%s %s\n", label.Render("Account"), u.account)
	}
	fmt.Fprintf(&card, "%s API key %s   master password %s",
		label.Render("Stored"), check(u.creds.ClientID != "" && u.creds.ClientSecret != ""), check(u.creds.CanUnlock()))

	var body strings.Builder
	switch u.phase {
	case phaseMenu:
		for i, o := range u.options {
			line := fmt.Sprintf("%s  %s", styleKey.Render("["+o.key+"]"), o.label)
			if i == u.cursor {
				line = lipgloss.NewStyle().Foreground(clrText).Background(clrSurface).Bold(true).Width(w - 6).Render("› " + fmt.Sprintf("[%s]  %s", o.key, o.label))
			} else {
				line = "  " + line
			}
			body.WriteString(line + "\n")
			if o.desc != "" {
				body.WriteString(lipgloss.NewStyle().Foreground(clrDim).PaddingLeft(9).Render(o.desc) + "\n")
			}
		}
		body.WriteString("\n" + styleDim.UnsetPadding().Render("↑↓ choose · Enter select · letter = shortcut · Esc quit"))
	case phaseForm:
		field := func(name, value string, active bool) string {
			cursor, mark := "", "  "
			if active {
				cursor, mark = "█", styleKey.Render("› ")
			}
			return fmt.Sprintf("%s%-16s %s%s\n", mark, name, value, cursor)
		}
		if u.status == "unauthenticated" {
			body.WriteString(field("Email", string(u.email), u.activeField == 0))
		}
		body.WriteString(field("Master password", strings.Repeat("•", len(u.password)), u.activeField == 1 || u.status != "unauthenticated"))
		help := "Enter submit · Esc back"
		if u.status == "unauthenticated" {
			help = "Tab switch field · " + help
		}
		if u.creds.CanUnlock() {
			help = "Ctrl+P use stored password · " + help
		}
		body.WriteString("\n" + styleDim.UnsetPadding().Render(help))
	case phaseCode:
		body.WriteString("Bitwarden sent a verification code to your account email.\n\n")
		fmt.Fprintf(&body, "%s %s█\n\n", styleKey.Render("Code"), string(u.code))
		body.WriteString(styleDim.UnsetPadding().Render("Enter submit · Esc back  —  tip: [S] Sign in with stored credentials needs no code"))
	case phaseWorking:
		frame := spinnerFrames[int(time.Now().UnixMilli()/120)%len(spinnerFrames)]
		body.WriteString(lipgloss.NewStyle().Foreground(clrMauve).Render(frame) + " " + u.working)
	}

	if u.err != "" {
		errBox := lipgloss.NewStyle().Foreground(clrRed).Render("✗ " + u.err)
		if u.hint != "" {
			errBox += "\n" + lipgloss.NewStyle().Foreground(clrYellow).Render("→ "+u.hint)
		}
		body.WriteString("\n\n" + lipgloss.NewStyle().Width(w-6).Render(errBox))
	}

	box := styleBox.Width(w).Render(card.String() + "\n\n" + body.String())
	return lipgloss.NewStyle().Width(m.width).Render(title + "\n\n" + box + "\n")
}
