package ui

import (
	"context"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"pong.net/internal/game"
	"pong.net/internal/p2p"
)

// connectPair creates two p2p nodes and an established session between them.
func connectPair(t *testing.T, ctx context.Context) (a, b *p2p.Host, sessA, sessB *p2p.Session) {
	t.Helper()
	var err error
	a, err = p2p.New(ctx, "alice")
	if err != nil {
		t.Fatalf("node a: %v", err)
	}
	b, err = p2p.New(ctx, "bob")
	if err != nil {
		t.Fatalf("node b: %v", err)
	}
	incoming := make(chan *p2p.Session, 1)
	go func() { incoming <- <-b.Incoming() }()
	for _, addr := range b.Addrs() {
		sessA, err = a.Connect(ctx, addr)
		if err == nil {
			break
		}
	}
	if sessA == nil {
		t.Fatalf("connect: %v", err)
	}
	select {
	case sessB = <-incoming:
	case <-time.After(10 * time.Second):
		t.Fatalf("no inbound session")
	}
	return a, b, sessA, sessB
}

// pump drains network messages from sess into dst, waiting until no message
// has arrived for a short grace period (messages travel over real TCP).
func pump(dst *Model, sess *p2p.Session) {
	for {
		select {
		case m := <-sess.Inbox():
			dst.Update(msgNet{sess, m})
		case <-time.After(100 * time.Millisecond):
			return
		}
	}
}

func tick(m *Model) { m.Update(msgTick(time.Now())) }

func key(m *Model, k tea.KeyMsg) { m.Update(k) }

func runeKey(m *Model, r rune) {
	key(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
}

// TestMatchEndToEnd drives both players' UIs over a real libp2p session:
// state sync, paddle input, chat, rematch and quit.
func TestMatchEndToEnd(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	hostA, hostB, sessA, sessB := connectPair(t, ctx)
	defer hostA.Close()
	defer hostB.Close()
	defer sessA.Close()

	mA := New(ctx, hostA, "alice")
	mB := New(ctx, hostB, "bob")
	for _, m := range []*Model{mA, mB} {
		m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	}

	// A dials (becomes game host), B accepts (becomes guest).
	mA.Update(msgOutgoing{sess: sessA})
	mB.Update(msgIncoming{sess: sessB})
	if mA.screen != scrGame || mB.screen != scrGame {
		t.Fatalf("both players should be in game: A=%v B=%v", mA.screen, mB.screen)
	}
	if !mA.game.isHost || mB.game.isHost {
		t.Fatalf("roles wrong: A host=%v B host=%v", mA.game.isHost, mB.game.isHost)
	}

	// Run a few ticks; host state must reach the guest.
	for i := 0; i < 5; i++ {
		tick(mA)
		time.Sleep(5 * time.Millisecond)
		pump(mB, sessB)
		tick(mB)
		time.Sleep(5 * time.Millisecond)
		pump(mA, sessA)
	}
	if mB.game.state.ServeIn >= game.ServeTicks {
		t.Fatalf("guest state not syncing: ServeIn=%d", mB.game.state.ServeIn)
	}

	// Guest moves paddle down; host must apply it.
	before := mA.game.state.RightY
	for i := 0; i < 4; i++ {
		runeKey(mB, 's')
		tick(mB)
		time.Sleep(5 * time.Millisecond)
		pump(mA, sessA)
		tick(mA)
	}
	if mA.game.state.RightY <= before {
		t.Fatalf("guest input not applied on host: %v -> %v", before, mA.game.state.RightY)
	}

	// Both screens render without panic.
	for name, m := range map[string]*Model{"A": mA, "B": mB} {
		v := m.View()
		if !strings.Contains(v, "█") || !strings.Contains(v, "ping") {
			t.Fatalf("player %s view looks wrong:\n%s", name, v)
		}
	}

	// Chat: B sends "hi", A receives it.
	key(mB, tea.KeyMsg{Type: tea.KeyTab})
	runeKey(mB, 'h')
	runeKey(mB, 'i')
	key(mB, tea.KeyMsg{Type: tea.KeyEnter})
	pump(mA, sessA)
	found := false
	for _, l := range mA.game.chat {
		if l.text == "hi" && l.who == "bob" {
			found = true
		}
	}
	if !found {
		t.Fatalf("chat not delivered: %+v", mA.game.chat)
	}

	// Pause via guest request.
	runeKey(mB, 'p')
	pump(mA, sessA)
	if !mA.game.state.Paused {
		t.Fatalf("guest pause request not honored")
	}
	runeKey(mB, 'p')
	pump(mA, sessA)
	if mA.game.state.Paused {
		t.Fatalf("pause toggle failed")
	}

	// Force game over; sync it to the guest via a tick (as happens live).
	mA.game.state.Over = true
	mA.game.state.Winner = string(game.Left)
	tick(mA)
	pump(mB, sessB)
	if !mB.game.state.Over {
		t.Fatalf("guest did not receive game-over state")
	}
	runeKey(mA, 'r')
	pump(mB, sessB)
	runeKey(mB, 'r')
	pump(mA, sessA)
	if mA.game.state.Over {
		t.Fatalf("host did not reset match after both players pressed r")
	}
	tick(mA)
	pump(mB, sessB)
	if mB.game.state.Over {
		t.Fatalf("guest still sees game-over after rematch")
	}

	// Guest quits; host is notified.
	runeKey(mB, 'q')
	pump(mA, sessA)
	if mB.screen != scrMenu {
		t.Fatalf("quitting player should return to menu, got %v", mB.screen)
	}
	if !mA.game.dead || !strings.Contains(mA.game.notice, "left") {
		t.Fatalf("host not notified of quit: dead=%v notice=%q", mA.game.dead, mA.game.notice)
	}
}

// TestMenuAndNameFlow covers menu navigation and the name editor.
func TestMenuAndNameFlow(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	h, err := p2p.New(ctx, "x")
	if err != nil {
		t.Fatalf("node: %v", err)
	}
	defer h.Close()

	m := New(ctx, h, "x")
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})

	if v := m.View(); !strings.Contains(v, "Quick Match") {
		t.Fatalf("menu missing items:\n%s", v)
	}

	// Navigate to "Change Name" (index 4).
	for i := 0; i < 4; i++ {
		key(m, tea.KeyMsg{Type: tea.KeyDown})
	}
	if m.menuCursor != 4 {
		t.Fatalf("cursor = %d, want 4", m.menuCursor)
	}
	key(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.screen != scrName {
		t.Fatalf("expected name screen, got %v", m.screen)
	}
	m.input.value = ""
	for _, r := range "neo" {
		runeKey(m, r)
	}
	key(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.myName != "neo" || h.Name != "neo" {
		t.Fatalf("name not set: ui=%q host=%q", m.myName, h.Name)
	}
	if m.screen != scrMenu {
		t.Fatalf("expected return to menu")
	}
}

// TestBusyRejection verifies an incoming session is rejected while playing.
func TestBusyRejection(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	hostA, hostB, sessA, sessB := connectPair(t, ctx)
	defer hostA.Close()
	defer hostB.Close()
	defer sessA.Close()
	defer sessB.Close()

	mA := New(ctx, hostA, "alice")
	mA.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	mA.Update(msgOutgoing{sess: sessA})
	if mA.screen != scrGame {
		t.Fatalf("A should be in game")
	}

	// A second inbound session while in a game must be rejected + closed.
	mA.Update(msgIncoming{sess: sessB})
	select {
	case <-sessB.Done():
	case <-time.After(3 * time.Second):
		t.Fatalf("busy session was not closed")
	}
	if mA.game == nil || mA.game.sess != sessA {
		t.Fatalf("existing game must be untouched")
	}
}
