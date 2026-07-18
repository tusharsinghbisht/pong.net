package ui

import (
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// inputModel is a minimal single-line text input.
type inputModel struct {
	value       string
	placeholder string
	maxLen      int
}

// handleKey updates the input; returns (submitted, canceled).
func (in *inputModel) handleKey(k tea.KeyMsg) (bool, bool) {
	switch k.Type {
	case tea.KeyEnter:
		return true, false
	case tea.KeyEsc:
		return false, true
	case tea.KeyBackspace, tea.KeyDelete:
		r := []rune(in.value)
		if len(r) > 0 {
			in.value = string(r[:len(r)-1])
		}
	case tea.KeyRunes:
		for _, r := range k.Runes {
			if r < 0x20 || r == 0x7f {
				continue
			}
			if in.maxLen > 0 && len([]rune(in.value)) >= in.maxLen {
				break
			}
			in.value += string(r)
		}
	case tea.KeySpace:
		if in.maxLen == 0 || len([]rune(in.value)) < in.maxLen {
			in.value += " "
		}
	}
	return false, false
}

func (in *inputModel) view() string {
	content := in.value
	if content == "" {
		content = stFaint.Render(in.placeholder)
	}
	// Cursor block.
	content += lipgloss.NewStyle().Reverse(true).Render(" ")
	return stInput.Render(content)
}
