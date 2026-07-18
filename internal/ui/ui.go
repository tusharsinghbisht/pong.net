// Package ui implements the terminal interface: menu, lobbies and the game
// screen, built with bubbletea + lipgloss.
package ui

import (
	"context"
	"fmt"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/libp2p/go-libp2p/core/peer"

	"pong.net/internal/game"
	"pong.net/internal/p2p"
	"pong.net/internal/proto"
)

type screenID int

const (
	scrMenu screenID = iota
	scrName
	scrRoom
	scrDirect
	scrLAN
	scrOnline
	scrGame
)

// Async messages pumped into the bubbletea loop.
type msgPeerFound struct{ info peer.AddrInfo }
type msgIncoming struct{ sess *p2p.Session }
type msgOutgoing struct {
	sess *p2p.Session
	err  error
}
type msgRoomEvent struct{ ev p2p.RoomEvent }
type msgRoomClosed struct{}
type msgTick time.Time
type msgSlowTick time.Time

type lanPeer struct {
	info     peer.AddrInfo
	lastSeen time.Time
}

var menuItems = []struct {
	title string
	desc  string
}{
	{"Quick Match", "find a random opponent on the internet"},
	{"Private Room", "meet a friend via a shared room code"},
	{"LAN Lobby", "play someone on your local network"},
	{"Direct Connect", "connect to a peer address directly"},
	{"Change Name", "set your display name"},
	{"Quit", "close the node and exit"},
}

// Model is the root bubbletea model.
type Model struct {
	ctx  context.Context
	host *p2p.Host

	screen screenID
	width  int
	height int

	menuCursor int
	myName     string
	err        string

	input inputModel

	lanPeers  []lanPeer
	lanCursor int

	isQuick      bool
	onlineStatus []string
	roomCh       <-chan p2p.RoomEvent
	roomCancel   context.CancelFunc
	dialing      bool

	game *gameModel
}

// New creates the root model.
func New(ctx context.Context, host *p2p.Host, name string) *Model {
	return &Model{
		ctx:    ctx,
		host:   host,
		screen: scrMenu,
		myName: name,
	}
}

// Init starts the background event pumps and tickers.
func (m *Model) Init() tea.Cmd {
	return tea.Batch(
		waitPeerEvent(m.host.PeerEvents()),
		waitIncoming(m.host.Incoming()),
		tickCmd(),
		slowTickCmd(),
	)
}

func tickCmd() tea.Cmd {
	return tea.Tick(time.Second/game.TPS, func(t time.Time) tea.Msg { return msgTick(t) })
}

func slowTickCmd() tea.Cmd {
	return tea.Tick(2*time.Second, func(t time.Time) tea.Msg { return msgSlowTick(t) })
}

func waitPeerEvent(ch <-chan peer.AddrInfo) tea.Cmd {
	return func() tea.Msg {
		info, ok := <-ch
		if !ok {
			return nil
		}
		return msgPeerFound{info}
	}
}

func waitIncoming(ch <-chan *p2p.Session) tea.Cmd {
	return func() tea.Msg {
		s, ok := <-ch
		if !ok {
			return nil
		}
		return msgIncoming{s}
	}
}

func waitRoomEvent(ch <-chan p2p.RoomEvent) tea.Cmd {
	return func() tea.Msg {
		ev, ok := <-ch
		if !ok {
			return msgRoomClosed{}
		}
		return msgRoomEvent{ev}
	}
}

// Update handles all incoming messages.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		return m, nil

	case tea.KeyMsg:
		if msg.String() == "ctrl+c" {
			return m, tea.Quit
		}
		return m.handleKey(msg)

	case msgTick:
		var cmd tea.Cmd
		if m.screen == scrGame && m.game != nil {
			cmd = m.game.tick()
		}
		return m, tea.Batch(cmd, tickCmd())

	case msgSlowTick:
		if m.screen == scrGame && m.game != nil {
			m.game.sendPing()
		}
		m.sweepLAN()
		return m, slowTickCmd()

	case msgPeerFound:
		m.upsertLANPeer(msg.info)
		return m, waitPeerEvent(m.host.PeerEvents())

	case msgIncoming:
		cmd := m.handleIncoming(msg.sess)
		return m, tea.Batch(cmd, waitIncoming(m.host.Incoming()))

	case msgOutgoing:
		m.dialing = false
		if msg.err != nil {
			m.err = msg.err.Error()
			if m.screen == scrOnline {
				m.onlineStatus = append(m.onlineStatus, stErr.Render("✗ "+msg.err.Error()))
			}
			return m, nil
		}
		return m, m.startGame(msg.sess, true)

	case msgRoomEvent:
		return m.handleRoomEvent(msg.ev)

	case msgRoomClosed:
		return m, nil

	case msgNet:
		if m.game != nil && msg.sess == m.game.sess {
			m.game.onMessage(msg.m)
			return m, waitSessionMsg(msg.sess)
		}
		return m, nil

	case msgSessClosed:
		if m.game != nil && msg.sess == m.game.sess {
			m.game.dead = true
			if m.game.notice == "" {
				m.game.notice = "connection lost"
			}
		}
		return m, nil
	}
	return m, nil
}

// handleKey routes key presses per screen.
func (m *Model) handleKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	m.err = ""
	switch m.screen {
	case scrMenu:
		switch k.String() {
		case "up", "k":
			m.menuCursor = (m.menuCursor - 1 + len(menuItems)) % len(menuItems)
		case "down", "j":
			m.menuCursor = (m.menuCursor + 1) % len(menuItems)
		case "enter":
			return m.activateMenu()
		}
	case scrName:
		submit, cancel := m.input.handleKey(k)
		if cancel {
			m.screen = scrMenu
		} else if submit {
			if m.input.value != "" {
				m.myName = m.input.value
				m.host.Name = m.input.value
			}
			m.screen = scrMenu
		}
	case scrRoom:
		submit, cancel := m.input.handleKey(k)
		if cancel {
			m.screen = scrMenu
		} else if submit && m.input.value != "" {
			return m, m.startOnline(m.input.value, false)
		}
	case scrDirect:
		submit, cancel := m.input.handleKey(k)
		if cancel {
			m.screen = scrMenu
		} else if submit && m.input.value != "" {
			addr := m.input.value
			m.dialing = true
			m.err = ""
			return m, m.dialCmd(func(ctx context.Context) (*p2p.Session, error) {
				return m.host.Connect(ctx, addr)
			})
		}
	case scrLAN:
		switch k.String() {
		case "esc":
			m.screen = scrMenu
		case "up", "k":
			if m.lanCursor > 0 {
				m.lanCursor--
			}
		case "down", "j":
			if m.lanCursor < len(m.lanPeers)-1 {
				m.lanCursor++
			}
		case "enter":
			if m.lanCursor < len(m.lanPeers) {
				info := m.lanPeers[m.lanCursor].info
				m.dialing = true
				return m, m.dialCmd(func(ctx context.Context) (*p2p.Session, error) {
					return m.host.ConnectPeer(ctx, info)
				})
			}
		}
	case scrOnline:
		if k.String() == "esc" {
			m.cancelRoom()
			m.screen = scrMenu
		}
	case scrGame:
		if m.game != nil && m.game.handleKey(k) {
			m.leaveGame()
		}
	}
	return m, nil
}

func (m *Model) activateMenu() (tea.Model, tea.Cmd) {
	switch m.menuCursor {
	case 0: // Quick Match
		return m, m.startOnline("", true)
	case 1: // Private Room
		m.input = inputModel{placeholder: "room code, e.g. tiger-42", maxLen: 32}
		m.screen = scrRoom
	case 2: // LAN
		m.screen = scrLAN
		m.lanCursor = 0
	case 3: // Direct Connect
		m.input = inputModel{placeholder: "/ip4/…/tcp/…/p2p/…", maxLen: 256}
		m.screen = scrDirect
	case 4: // Change Name
		m.input = inputModel{value: m.myName, placeholder: "display name", maxLen: 16}
		m.screen = scrName
	case 5: // Quit
		return m, tea.Quit
	}
	return m, nil
}

// handleIncoming decides whether to accept an inbound game request.
func (m *Model) handleIncoming(sess *p2p.Session) tea.Cmd {
	acceptable := m.game == nil && !m.dialing &&
		(m.screen == scrMenu || m.screen == scrLAN || m.screen == scrOnline)
	if !acceptable {
		sess.Send(proto.Msg{Type: proto.TypeEvent, Event: proto.EvBusy})
		sess.Close()
		return nil
	}
	return m.startGame(sess, false)
}

// handleRoomEvent processes DHT rendezvous progress.
func (m *Model) handleRoomEvent(ev p2p.RoomEvent) (tea.Model, tea.Cmd) {
	if m.screen != scrOnline || m.roomCh == nil {
		return m, nil
	}
	if ev.Err != nil {
		m.onlineStatus = append(m.onlineStatus, stErr.Render("✗ "+ev.Err.Error()))
		return m, waitRoomEvent(m.roomCh)
	}
	if ev.Status != "" {
		m.onlineStatus = append(m.onlineStatus, "• "+ev.Status)
	}
	if ev.Peer != nil {
		info := *ev.Peer
		// Deterministic roles: the lexicographically smaller peer ID dials
		// (and becomes the game host); the larger one waits for the stream.
		if m.host.ID().String() < info.ID.String() {
			m.onlineStatus = append(m.onlineStatus, "• connecting to opponent…")
			m.dialing = true
			return m, tea.Batch(m.dialCmdRetry(info), waitRoomEvent(m.roomCh))
		}
		m.onlineStatus = append(m.onlineStatus, "• waiting for opponent to connect…")
	}
	return m, waitRoomEvent(m.roomCh)
}

// startOnline joins a rendezvous room. Empty code joins the quick match lobby.
func (m *Model) startOnline(code string, quick bool) tea.Cmd {
	ctx, cancel := context.WithCancel(m.ctx)
	m.roomCancel = cancel
	m.isQuick = quick
	m.screen = scrOnline
	if quick {
		m.onlineStatus = []string{"joining the quick match lobby…"}
	} else {
		m.onlineStatus = []string{fmt.Sprintf("joining room %q…", code)}
	}
	m.roomCh = m.host.JoinRoom(ctx, code)
	return waitRoomEvent(m.roomCh)
}

func (m *Model) cancelRoom() {
	if m.roomCancel != nil {
		m.roomCancel()
		m.roomCancel = nil
	}
	m.roomCh = nil
}

// dialCmd runs a single connect attempt in the background.
func (m *Model) dialCmd(fn func(ctx context.Context) (*p2p.Session, error)) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(m.ctx, 20*time.Second)
		defer cancel()
		sess, err := fn(ctx)
		return msgOutgoing{sess, err}
	}
}

// dialCmdRetry retries a few times: a peer found via the DHT may need a
// moment before it accepts connections.
func (m *Model) dialCmdRetry(info peer.AddrInfo) tea.Cmd {
	return func() tea.Msg {
		var last error
		for i := 0; i < 6; i++ {
			ctx, cancel := context.WithTimeout(m.ctx, 15*time.Second)
			sess, err := m.host.ConnectPeer(ctx, info)
			cancel()
			if err == nil {
				return msgOutgoing{sess, nil}
			}
			last = err
			select {
			case <-m.ctx.Done():
				return msgOutgoing{nil, last}
			case <-time.After(2 * time.Second):
			}
		}
		return msgOutgoing{nil, last}
	}
}

// startGame enters the game screen with an established session.
func (m *Model) startGame(sess *p2p.Session, isHost bool) tea.Cmd {
	m.game = newGameModel(sess, isHost, m.myName)
	m.screen = scrGame
	m.cancelRoom()
	return waitSessionMsg(sess)
}

func (m *Model) leaveGame() {
	if m.game != nil {
		m.game.sess.Close()
		m.game = nil
	}
	m.screen = scrMenu
}

func (m *Model) upsertLANPeer(info peer.AddrInfo) {
	for i, p := range m.lanPeers {
		if p.info.ID == info.ID {
			m.lanPeers[i] = lanPeer{info: info, lastSeen: time.Now()}
			return
		}
	}
	m.lanPeers = append(m.lanPeers, lanPeer{info: info, lastSeen: time.Now()})
}

func (m *Model) sweepLAN() {
	if len(m.lanPeers) == 0 {
		return
	}
	cutoff := time.Now().Add(-90 * time.Second)
	kept := m.lanPeers[:0]
	for _, p := range m.lanPeers {
		if p.lastSeen.After(cutoff) {
			kept = append(kept, p)
		}
	}
	m.lanPeers = kept
	if m.lanCursor >= len(m.lanPeers) && m.lanCursor > 0 {
		m.lanCursor = len(m.lanPeers) - 1
	}
}

// View renders the current screen.
func (m *Model) View() string {
	if m.width == 0 || m.height == 0 {
		return ""
	}
	switch m.screen {
	case scrMenu:
		return m.viewMenu()
	case scrName:
		return m.viewInput("Change Name", "this is how opponents will see you", "enter save · esc back")
	case scrRoom:
		return m.viewInput("Private Room",
			"pick any secret code — your friend joins the same one",
			"enter join · esc back")
	case scrDirect:
		return m.viewDirect()
	case scrLAN:
		return m.viewLAN()
	case scrOnline:
		return m.viewOnline()
	case scrGame:
		if m.game != nil {
			return m.game.view(m.width)
		}
	}
	return ""
}

func (m *Model) viewMenu() string {
	var b string
	b += stBanner.Render(banner) + "\n"
	b += stDim.Render("        decentralized peer-to-peer pong · no servers, just peers") + "\n\n"
	for i, it := range menuItems {
		if i == m.menuCursor {
			b += stMenuSel.Render("▶ "+it.title) + stDim.Render("  — "+it.desc) + "\n"
		} else {
			b += stMenuItem.Render(it.title) + "\n"
		}
	}
	b += "\n"
	id := m.host.ID().String()
	b += stDim.Render(fmt.Sprintf("  you: %s [%s] · %d listen addrs",
		stAcc.Render(m.myName), shortID(id), len(m.host.H.Addrs()))) + "\n"
	if m.err != "" {
		b += stErr.Render("  ✗ "+m.err) + "\n"
	}
	b += stFaint.Render("  ↑/↓ navigate · enter select · ctrl+c quit") + "\n"
	return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, leftBlock(b))
}

func (m *Model) viewInput(title, hint, footer string) string {
	var b string
	b += stTitle.Render(" "+title) + "\n\n"
	b += stDim.Render(" "+hint) + "\n\n"
	b += indent(m.input.view(), 1) + "\n\n"
	if m.err != "" {
		b += stErr.Render(" ✗ "+m.err) + "\n\n"
	}
	b += stFaint.Render(" "+footer) + "\n"
	return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, leftBlock(b))
}

func (m *Model) viewDirect() string {
	var b string
	b += stTitle.Render(" Direct Connect") + "\n\n"
	b += stDim.Render(" share one of your addresses with your friend:") + "\n"
	addrs := m.host.Addrs()
	shown := 0
	for _, a := range addrs {
		if shown >= 3 {
			b += stFaint.Render(fmt.Sprintf("   … and %d more", len(addrs)-shown)) + "\n"
			break
		}
		b += stAcc.Render("   "+a) + "\n"
		shown++
	}
	b += "\n" + stDim.Render(" paste your friend's address:") + "\n\n"
	b += indent(m.input.view(), 1) + "\n\n"
	if m.dialing {
		b += stWarn.Render(" dialing…") + "\n\n"
	}
	if m.err != "" {
		b += stErr.Render(" ✗ "+m.err) + "\n\n"
	}
	b += stFaint.Render(" enter connect · esc back") + "\n"
	return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, leftBlock(b))
}

func (m *Model) viewLAN() string {
	var b string
	b += stTitle.Render(" LAN Lobby") + "\n\n"
	if len(m.lanPeers) == 0 {
		b += stDim.Render(" searching for players on the local network…") + "\n"
		b += stFaint.Render(" (the other player just needs to run pong.net on the same network)") + "\n"
	} else {
		for i, p := range m.lanPeers {
			addr := ""
			if len(p.info.Addrs) > 0 {
				addr = "  " + p.info.Addrs[0].String()
			}
			line := fmt.Sprintf("peer %s%s", shortID(p.info.ID.String()), addr)
			if i == m.lanCursor {
				b += stMenuSel.Render("▶ "+line) + "\n"
			} else {
				b += stMenuItem.Render(line) + "\n"
			}
		}
	}
	b += "\n"
	if m.dialing {
		b += stWarn.Render(" challenging…") + "\n"
	}
	if m.err != "" {
		b += stErr.Render(" ✗ "+m.err) + "\n"
	}
	b += stFaint.Render(" enter challenge · esc back") + "\n"
	return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, leftBlock(b))
}

func (m *Model) viewOnline() string {
	title := " Quick Match"
	if !m.isQuick {
		title = " Private Room"
	}
	var b string
	b += stTitle.Render(title) + "\n\n"
	for _, line := range m.onlineStatus {
		b += " " + line + "\n"
	}
	b += "\n" + stDim.Render(" both players join the same room; the peer with the") + "\n"
	b += stDim.Render(" smaller ID hosts the game — no server involved.") + "\n\n"
	if m.err != "" {
		b += stErr.Render(" ✗ "+m.err) + "\n\n"
	}
	b += stFaint.Render(" esc cancel") + "\n"
	return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, leftBlock(b))
}
