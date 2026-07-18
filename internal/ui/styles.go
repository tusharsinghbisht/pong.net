package ui

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// Color palette.
var (
	cPrimary = lipgloss.Color("#7D56F4")
	cAccent  = lipgloss.Color("#04B575")
	cCyan    = lipgloss.Color("#00D7FF")
	cPink    = lipgloss.Color("#FF5FA2")
	cYellow  = lipgloss.Color("#FFD75F")
	cDim     = lipgloss.Color("#626262")
	cFaint   = lipgloss.Color("#3C3C3C")
	cRed     = lipgloss.Color("#FF5555")
	cWhite   = lipgloss.Color("#FAFAFA")
)

// Shared styles.
var (
	stTitle = lipgloss.NewStyle().Foreground(cPrimary).Bold(true)
	stDim   = lipgloss.NewStyle().Foreground(cDim)
	stFaint = lipgloss.NewStyle().Foreground(cFaint)
	stAcc   = lipgloss.NewStyle().Foreground(cAccent)
	stWarn  = lipgloss.NewStyle().Foreground(cYellow)
	stErr   = lipgloss.NewStyle().Foreground(cRed)

	stMenuItem = lipgloss.NewStyle().Foreground(cWhite).PaddingLeft(2)
	stMenuSel  = lipgloss.NewStyle().Foreground(cPrimary).Bold(true).PaddingLeft(0)

	stBorder = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(cDim)

	stInput = lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(cPrimary).
		Padding(0, 1).
		Width(46)

	stLeftPaddle  = lipgloss.NewStyle().Foreground(cCyan)
	stRightPaddle = lipgloss.NewStyle().Foreground(cPink)
	stBall        = lipgloss.NewStyle().Foreground(cYellow)
	stCenterLine  = lipgloss.NewStyle().Foreground(cFaint)

	stYou  = lipgloss.NewStyle().Foreground(cAccent).Bold(true)
	stOpp  = lipgloss.NewStyle().Foreground(cPink).Bold(true)
	stPing = lipgloss.NewStyle().Foreground(cDim)
)

const banner = `
 ██████╗  ██████╗ ███╗   ██╗ ██████╗     ███╗   ██╗███████╗████████╗
 ██╔══██╗██╔═══██╗████╗  ██║██╔════╝     ████╗  ██║██╔════╝╚══██╔══╝
 ██████╔╝██║   ██║██╔██╗ ██║██║  ███╗    ██╔██╗ ██║█████╗     ██║
 ██╔═══╝ ██║   ██║██║╚██╗██║██║   ██║    ██║╚██╗██║██╔══╝     ██║
 ██║     ╚██████╔╝██║ ╚████║╚██████╔╝    ██║ ╚████║███████╗   ██║
 ╚═╝      ╚═════╝ ╚═╝  ╚═══╝ ╚═════╝     ╚═╝  ╚═══╝╚══════╝   ╚═╝`

var stBanner = lipgloss.NewStyle().Foreground(cPrimary).Bold(true)

// shortID truncates a peer ID for display: "12D3…x9Yz".
func shortID(id string) string {
	if len(id) <= 12 {
		return id
	}
	return id[:4] + "…" + id[len(id)-4:]
}

// trunc shortens a string to n display cells with an ellipsis.
func trunc(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	if n <= 1 {
		return "…"
	}
	return string(r[:n-1]) + "…"
}

// indent prefixes every line of s with n spaces.
func indent(s string, n int) string {
	pad := strings.Repeat(" ", n)
	lines := strings.Split(s, "\n")
	for i := range lines {
		lines[i] = pad + lines[i]
	}
	return strings.Join(lines, "\n")
}

// leftBlock pads every line of s to the block's widest line so the block
// stays left-aligned when centered with lipgloss.Place.
func leftBlock(s string) string {
	lines := strings.Split(s, "\n")
	max := 0
	for _, l := range lines {
		if w := lipgloss.Width(l); w > max {
			max = w
		}
	}
	for i, l := range lines {
		if pad := max - lipgloss.Width(l); pad > 0 {
			lines[i] = l + strings.Repeat(" ", pad)
		}
	}
	return strings.Join(lines, "\n")
}
