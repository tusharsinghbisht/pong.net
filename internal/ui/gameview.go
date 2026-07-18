package ui

import (
	"fmt"
	"math"
	"math/rand"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"pong.net/internal/game"
	"pong.net/internal/p2p"
	"pong.net/internal/proto"
)

// Network messages for an active session.
type msgNet struct {
	sess *p2p.Session
	m    proto.Msg
}
type msgSessClosed struct{ sess *p2p.Session }

// waitSessionMsg pumps one message (or the close signal) from a session.
func waitSessionMsg(s *p2p.Session) tea.Cmd {
	return func() tea.Msg {
		select {
		case m := <-s.Inbox():
			return msgNet{sess: s, m: m}
		case <-s.Done():
			return msgSessClosed{sess: s}
		}
	}
}

type chatLine struct {
	who  string
	text string
	mine bool
}

// gameModel holds everything for an active match.
type gameModel struct {
	sess   *p2p.Session
	isHost bool
	state  *game.State
	rng    *rand.Rand

	// Guest-side local paddle prediction (host paddle lives in state).
	selfY float64
	selfV float64

	myName   string
	peerName string

	ping time.Duration

	chat     []chatLine
	chatOpen bool
	chatIn   inputModel

	notice      string
	dead        bool
	rematchMe   bool
	rematchPeer bool
}

func newGameModel(sess *p2p.Session, isHost bool, myName string) *gameModel {
	return &gameModel{
		sess:     sess,
		isHost:   isHost,
		state:    game.New(),
		rng:      rand.New(rand.NewSource(time.Now().UnixNano())),
		selfY:    (game.Height - game.PaddleH) / 2,
		myName:   myName,
		peerName: sess.RemoteName,
		chatIn:   inputModel{placeholder: "say something…", maxLen: 80},
	}
}

// tick advances the match: host simulates and broadcasts, guest predicts
// its paddle and reports its position.
func (g *gameModel) tick() tea.Cmd {
	if g.dead {
		return nil
	}
	if g.isHost {
		g.state.Step(g.rng)
		g.sess.Send(proto.Msg{Type: proto.TypeState, State: g.state})
	} else {
		g.selfY, g.selfV = game.IntegratePaddle(g.selfY, g.selfV)
		g.sess.Send(proto.Msg{Type: proto.TypeInput, Y: g.selfY})
	}
	return nil
}

// onMessage processes one protocol message from the opponent.
func (g *gameModel) onMessage(pm proto.Msg) {
	switch pm.Type {
	case proto.TypeInput:
		if g.isHost {
			g.state.SetPaddleY(game.Right, pm.Y)
		}
	case proto.TypeState:
		if !g.isHost && pm.State != nil {
			wasOver := g.state.Over
			g.state = pm.State
			if !g.state.Over {
				if wasOver {
					// Rematch started: re-center local paddle.
					g.selfY = (game.Height - game.PaddleH) / 2
					g.selfV = 0
				}
				g.rematchMe, g.rematchPeer = false, false
			}
		}
	case proto.TypeChat:
		g.pushChat(chatLine{who: g.peerName, text: pm.Text})
	case proto.TypePing:
		g.sess.Send(proto.Msg{Type: proto.TypePong, TS: pm.TS})
	case proto.TypePong:
		g.ping = time.Since(time.Unix(0, pm.TS))
	case proto.TypeEvent:
		switch pm.Event {
		case proto.EvPause:
			if g.isHost {
				g.state.Paused = !g.state.Paused
			}
		case proto.EvRematch:
			g.rematchPeer = true
			g.maybeRematch()
		case proto.EvQuit:
			g.notice = g.peerName + " left the game"
			g.dead = true
		}
	}
}

// handleKey processes game input; returns true when leaving to the menu.
func (g *gameModel) handleKey(k tea.KeyMsg) bool {
	if g.chatOpen {
		submit, cancel := g.chatIn.handleKey(k)
		switch {
		case cancel:
			g.chatOpen = false
		case submit:
			text := strings.TrimSpace(g.chatIn.value)
			g.chatIn.value = ""
			g.chatOpen = false
			if text != "" {
				g.sess.Send(proto.Msg{Type: proto.TypeChat, Text: text})
				g.pushChat(chatLine{who: g.myName, text: text, mine: true})
			}
		}
		return false
	}

	if g.dead {
		return true // any key returns to the menu
	}

	switch k.String() {
	case "up", "k", "w":
		g.impulse(-1)
	case "down", "j", "s":
		g.impulse(1)
	case "tab":
		g.chatOpen = true
	case "p":
		if g.isHost {
			g.state.Paused = !g.state.Paused
		} else {
			g.sess.Send(proto.Msg{Type: proto.TypeEvent, Event: proto.EvPause})
		}
	case "r":
		if g.state.Over && !g.rematchMe {
			g.rematchMe = true
			g.sess.Send(proto.Msg{Type: proto.TypeEvent, Event: proto.EvRematch})
			g.maybeRematch()
		}
	case "q", "esc":
		g.sess.Send(proto.Msg{Type: proto.TypeEvent, Event: proto.EvQuit})
		return true
	}
	return false
}

func (g *gameModel) impulse(dir float64) {
	if g.isHost {
		g.state.Impulse(game.Left, dir)
	} else {
		g.selfV = game.ImpulseV(g.selfV, dir)
	}
}

func (g *gameModel) maybeRematch() {
	if g.isHost && g.state.Over && g.rematchMe && g.rematchPeer {
		g.state.ResetMatch(g.rng)
		g.rematchMe, g.rematchPeer = false, false
	}
}

func (g *gameModel) sendPing() {
	if !g.dead {
		g.sess.Send(proto.Msg{Type: proto.TypePing, TS: time.Now().UnixNano()})
	}
}

func (g *gameModel) pushChat(l chatLine) {
	g.chat = append(g.chat, l)
	if len(g.chat) > 40 {
		g.chat = g.chat[len(g.chat)-40:]
	}
}

// ---------------------------------------------------------------------------
// Rendering
// ---------------------------------------------------------------------------

func (g *gameModel) view(termWidth int) string {
	var b strings.Builder
	b.WriteByte('\n')
	b.WriteString(g.headerView())
	b.WriteByte('\n')
	b.WriteString(stBorder.Render(g.fieldView()))
	b.WriteByte('\n')
	b.WriteString(" " + g.statusView() + "\n")
	b.WriteString(g.chatView())
	b.WriteString(" " + stFaint.Render(g.hintsView()) + "\n")

	out := b.String()
	fieldW := game.Width + 4
	if termWidth > fieldW+8 {
		out = lipgloss.NewStyle().MarginLeft((termWidth - fieldW) / 2).Render(out)
	}
	return out
}

func (g *gameModel) headerView() string {
	leftName, rightName := g.peerName, g.myName
	if g.isHost {
		leftName, rightName = g.myName, g.peerName
	}
	leftTag := stLeftPaddle.Render("█") + " " + trunc(leftName, 14)
	rightTag := trunc(rightName, 14) + " " + stRightPaddle.Render("█")
	if g.isHost {
		leftTag += stDim.Render(" (you)")
	} else {
		rightTag = stDim.Render("(you) ") + rightTag
	}
	score := fmt.Sprintf("  %s : %s  ",
		stAcc.Render(fmt.Sprint(g.state.ScoreL)), stOpp.Render(fmt.Sprint(g.state.ScoreR)))

	ping := stPing.Render(fmt.Sprintf("ping %dms", g.ping.Milliseconds()))

	line := " " + leftTag + score + rightTag
	pad := game.Width + 4 - lipgloss.Width(line) - lipgloss.Width(ping)
	if pad < 1 {
		pad = 1
	}
	return line + strings.Repeat(" ", pad) + ping
}

func (g *gameModel) fieldView() string {
	st := g.state
	ly := int(math.Round(st.LeftY))
	ry := int(math.Round(st.RightY))
	if !g.isHost {
		ry = int(math.Round(g.selfY)) // local prediction for own paddle
	}
	bx := int(math.Round(st.BallX))
	by := int(math.Round(st.BallY))

	rows := make([]string, 0, game.Height)
	for y := 0; y < game.Height; y++ {
		chars := make([]rune, game.Width)
		css := make([]cellStyle, game.Width)
		for x := 0; x < game.Width; x++ {
			chars[x] = ' '
			if x == game.Width/2 {
				chars[x] = '┊'
				css[x] = csCenter
			}
		}
		if y >= ly && y < ly+game.PaddleH {
			chars[game.LeftPaddleX] = '█'
			css[game.LeftPaddleX] = csLeft
		}
		if y >= ry && y < ry+game.PaddleH {
			chars[game.RightPaddleX] = '█'
			css[game.RightPaddleX] = csRight
		}
		if y == by && bx >= 0 && bx < game.Width && st.ServeIn == 0 {
			chars[bx] = '●'
			css[bx] = csBall
		}
		rows = append(rows, renderRow(chars, css))
	}

	if st.Over {
		g.overlay(rows)
	}
	return strings.Join(rows, "\n")
}

// overlay draws the game-over box over the center rows.
func (g *gameModel) overlay(rows []string) {
	winner := g.peerName
	iWon := false
	if (g.state.Winner == string(game.Left)) == g.isHost {
		winner = g.myName
		iWon = true
	}
	var title string
	if iWon {
		title = stAcc.Render("★ ") + stAcc.Bold(true).Render(trunc(winner, 16)) + stAcc.Render(" wins! ★")
	} else {
		title = stOpp.Render(trunc(winner, 16) + " wins")
	}
	var sub string
	switch {
	case g.rematchMe && !g.rematchPeer:
		sub = stWarn.Render("waiting for opponent…")
	case g.rematchPeer && !g.rematchMe:
		sub = stWarn.Render("opponent wants a rematch!")
	default:
		sub = stDim.Render("r rematch · q menu")
	}
	mid := game.Height / 2
	rows[mid-1] = centerPad(title, game.Width)
	rows[mid] = centerPad(sub, game.Width)
	rows[mid-2] = centerPad(stFaint.Render(strings.Repeat("─", 30)), game.Width)
	rows[mid+1] = centerPad(stFaint.Render(strings.Repeat("─", 30)), game.Width)
}

func (g *gameModel) statusView() string {
	st := g.state
	switch {
	case g.notice != "":
		return stWarn.Render(g.notice)
	case st.Paused:
		return stWarn.Render("— paused —  (p to resume)")
	case st.Over:
		return ""
	case st.ServeIn > 0:
		n := st.ServeIn/game.TPS + 1
		return stDim.Render(fmt.Sprintf("get ready… %d", n))
	default:
		return ""
	}
}

func (g *gameModel) chatView() string {
	var b strings.Builder
	start := 0
	if len(g.chat) > 2 {
		start = len(g.chat) - 2
	}
	for _, l := range g.chat[start:] {
		who := stOpp.Render(trunc(l.who, 12))
		if l.mine {
			who = stYou.Render(trunc(l.who, 12))
		}
		b.WriteString(fmt.Sprintf(" %s %s %s\n", who, stFaint.Render("›"), l.text))
	}
	if g.chatOpen {
		b.WriteString(" " + stAcc.Render("chat › ") + g.chatIn.value +
			lipgloss.NewStyle().Reverse(true).Render(" ") + "\n")
	}
	return b.String()
}

func (g *gameModel) hintsView() string {
	if g.state.Over {
		return "r rematch · q back to menu"
	}
	if g.chatOpen {
		return "enter send · esc close chat"
	}
	return "↑/w up · ↓/s down · tab chat · p pause · q quit"
}

// ---------------------------------------------------------------------------
// Field cell rendering
// ---------------------------------------------------------------------------

type cellStyle int

const (
	csEmpty cellStyle = iota
	csCenter
	csLeft
	csRight
	csBall
)

func styleFor(cs cellStyle) lipgloss.Style {
	switch cs {
	case csCenter:
		return stCenterLine
	case csLeft:
		return stLeftPaddle
	case csRight:
		return stRightPaddle
	case csBall:
		return stBall
	}
	return lipgloss.NewStyle()
}

// renderRow emits one field row, batching runs of equal style.
func renderRow(chars []rune, css []cellStyle) string {
	var sb strings.Builder
	x := 0
	for x < len(chars) {
		j := x
		for j < len(chars) && css[j] == css[x] {
			j++
		}
		seg := string(chars[x:j])
		if css[x] == csEmpty {
			sb.WriteString(seg)
		} else {
			sb.WriteString(styleFor(css[x]).Render(seg))
		}
		x = j
	}
	return sb.String()
}

// centerPad pads a styled string with spaces to exactly w visible cells.
func centerPad(s string, w int) string {
	pad := w - lipgloss.Width(s)
	if pad <= 0 {
		return s
	}
	left := pad / 2
	return strings.Repeat(" ", left) + s + strings.Repeat(" ", pad-left)
}
