package bitwarden

import (
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestApplyFilterCategoryAndText(t *testing.T) {
	env := &Env{}
	m := NewTUI(env, "")
	m.list.items = []VaultItem{
		{
			ID:   "1",
			Name: "GitHub",
			Type: 1,
			Login: &Login{
				Username: "octocat",
				Uris:     []URI{{URI: "https://github.com"}},
			},
			Favorite: true,
		},
		{
			ID:   "2",
			Name: "Credit Card",
			Type: 2,
			Card: &Card{
				Brand: "Visa",
			},
		},
		{
			ID:    "3",
			Name:  "Secret Note",
			Type:  4,
			Notes: "top secret instructions",
		},
	}

	// 1. All tab with empty filter
	m.list.activeTab = tabAll
	m.list.filter = nil
	m.applyFilter()
	if len(m.list.filtered) != 3 {
		t.Errorf("expected 3 items in All tab, got %d", len(m.list.filtered))
	}

	// 2. Search for "github"
	m.list.filter = []rune("github")
	m.applyFilter()
	if len(m.list.filtered) != 1 || m.list.filtered[0].Name != "GitHub" {
		t.Errorf("expected GitHub item for 'github' query, got %v", m.list.filtered)
	}

	// 3. Search by notes "top secret"
	m.list.filter = []rune("top secret")
	m.applyFilter()
	if len(m.list.filtered) != 1 || m.list.filtered[0].Name != "Secret Note" {
		t.Errorf("expected Secret Note item for 'top secret' query, got %v", m.list.filtered)
	}

	// 4. Favorites tab
	m.list.filter = nil
	m.list.activeTab = tabFavorites
	m.applyFilter()
	if len(m.list.filtered) != 1 || m.list.filtered[0].Name != "GitHub" {
		t.Errorf("expected 1 favorite item (GitHub), got %d", len(m.list.filtered))
	}
}

func TestVaultItemIconsAndLabels(t *testing.T) {
	loginItem := VaultItem{Type: 1}
	cardItem := VaultItem{Type: 2}
	noteItem := VaultItem{Type: 4}

	if loginItem.Icon() != "🔑" || loginItem.TypeLabel() != "Login" {
		t.Errorf("unexpected login icon/label: %s / %s", loginItem.Icon(), loginItem.TypeLabel())
	}
	if cardItem.Icon() != "💳" || cardItem.TypeLabel() != "Card" {
		t.Errorf("unexpected card icon/label: %s / %s", cardItem.Icon(), cardItem.TypeLabel())
	}
	if noteItem.Icon() != "📝" || noteItem.TypeLabel() != "Note" {
		t.Errorf("unexpected note icon/label: %s / %s", noteItem.Icon(), noteItem.TypeLabel())
	}
}

func keyMsg(key string) tea.KeyMsg {
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(key)}
}

// Ported to the connect screen (issue #162). The old test sent the text
// "shift+s", which no terminal sends: Bubble Tea reports Shift+S as "S".
func TestUnlockSopsKey(t *testing.T) {
	m, _ := connectModel(t, "locked")
	_, cmd := m.handleKey(keyMsg("S"))
	if m.unlock.phase != phaseWorking {
		t.Errorf("Shift+S with a stored password should start the unlock, phase=%v", m.unlock.phase)
	}
	if cmd == nil {
		t.Error("Shift+S with a stored password should return an unlock command")
	}
	if len(m.unlock.password) != 0 {
		t.Errorf("Shift+S should not type into the password field, password=%q", string(m.unlock.password))
	}
}

func TestUnlockShiftSTypesWithoutSopsPass(t *testing.T) {
	m, _ := connectModel(t, "locked")
	t.Setenv("BW_MASTER_PASSWORD_FILE", "")
	m.initUnlockModel() // no stored password: no [S] option

	if _, cmd := m.handleKey(keyMsg("S")); cmd != nil || m.unlock.phase != phaseMenu {
		t.Errorf("Shift+S without a stored password should not unlock, phase=%v", m.unlock.phase)
	}
	m.handleKey(keyMsg("P")) // Type master password
	_, cmd := m.handleKey(keyMsg("S"))
	if cmd != nil {
		t.Error("S in the password form should not return an unlock command")
	}
	if string(m.unlock.password) != "S" {
		t.Errorf("S in the password form should type, password=%q", string(m.unlock.password))
	}
}
