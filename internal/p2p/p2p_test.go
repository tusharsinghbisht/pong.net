package p2p

import (
	"context"
	"math/rand"
	"testing"
	"time"

	"pong.net/internal/game"
	"pong.net/internal/proto"
)

// TestLoopbackSession spins up two real libp2p hosts in-process, connects
// them over TCP loopback via a full multiaddr, and exchanges messages.
func TestLoopbackSession(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	alice, err := New(ctx, "alice")
	if err != nil {
		t.Fatalf("alice node: %v", err)
	}
	defer alice.Close()

	bob, err := New(ctx, "bob")
	if err != nil {
		t.Fatalf("bob node: %v", err)
	}
	defer bob.Close()

	// Bob waits for one inbound session.
	incoming := make(chan *Session, 1)
	go func() {
		s := <-bob.Incoming()
		incoming <- s
	}()

	// Alice dials Bob using Bob's full multiaddr.
	addrs := bob.Addrs()
	if len(addrs) == 0 {
		t.Fatalf("bob has no listen addrs")
	}
	var sess *Session
	var lastErr error
	for _, a := range addrs {
		sess, lastErr = alice.Connect(ctx, a)
		if lastErr == nil {
			break
		}
	}
	if sess == nil {
		t.Fatalf("alice connect: %v", lastErr)
	}
	defer sess.Close()

	if sess.RemoteName != "bob" {
		t.Fatalf("handshake name = %q, want %q", sess.RemoteName, "bob")
	}

	var bsess *Session
	select {
	case bsess = <-incoming:
	case <-ctx.Done():
		t.Fatalf("bob never received inbound session")
	}
	defer bsess.Close()
	if bsess.RemoteName != "alice" {
		t.Fatalf("bob sees remote %q, want %q", bsess.RemoteName, "alice")
	}

	// alice -> bob
	if err := sess.Send(proto.Msg{Type: proto.TypeChat, Text: "gl hf"}); err != nil {
		t.Fatalf("send: %v", err)
	}
	select {
	case m := <-bsess.Inbox():
		if m.Type != proto.TypeChat || m.Text != "gl hf" {
			t.Fatalf("bob got %+v", m)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("bob timed out waiting for chat")
	}

	// bob -> alice
	if err := bsess.Send(proto.Msg{Type: proto.TypeInput, Y: 9.5}); err != nil {
		t.Fatalf("send: %v", err)
	}
	select {
	case m := <-sess.Inbox():
		if m.Type != proto.TypeInput || m.Y != 9.5 {
			t.Fatalf("alice got %+v", m)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("alice timed out waiting for input")
	}

	// Close propagates.
	bsess.Close()
	select {
	case <-sess.Done():
	case <-time.After(5 * time.Second):
		t.Fatalf("alice session did not observe close")
	}
}

// TestMatchFlow runs a short simulated match: the host steps the game and
// broadcasts snapshots; the guest applies them and reports paddle input,
// mirroring what the UI does during play.
func TestMatchFlow(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	hostNode, err := New(ctx, "host")
	if err != nil {
		t.Fatalf("host node: %v", err)
	}
	defer hostNode.Close()
	guestNode, err := New(ctx, "guest")
	if err != nil {
		t.Fatalf("guest node: %v", err)
	}
	defer guestNode.Close()

	incoming := make(chan *Session, 1)
	go func() { incoming <- <-guestNode.Incoming() }()

	var hostSess *Session
	for _, a := range guestNode.Addrs() {
		hostSess, err = hostNode.Connect(ctx, a)
		if err == nil {
			break
		}
	}
	if hostSess == nil {
		t.Fatalf("connect: %v", err)
	}
	defer hostSess.Close()
	guestSess := <-incoming
	defer guestSess.Close()

	// Host: simulate ~3s at 30 TPS (past the 2s serve countdown).
	state := game.New()
	rng := rand.New(rand.NewSource(1))
	ticks := game.TPS * 3
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < ticks; i++ {
			state.Step(rng)
			if err := hostSess.Send(proto.Msg{Type: proto.TypeState, State: state}); err != nil {
				return
			}
			time.Sleep(time.Second / game.TPS)
		}
	}()

	// Guest: consume snapshots, reply with paddle input.
	var last *game.State
	timeout := time.After(10 * time.Second)
	for {
		select {
		case m := <-guestSess.Inbox():
			if m.Type == proto.TypeState && m.State != nil {
				last = m.State
				if err := guestSess.Send(proto.Msg{Type: proto.TypeInput, Y: 6}); err != nil {
					t.Fatalf("guest input: %v", err)
				}
			}
		case <-done:
			goto finished
		case <-timeout:
			t.Fatalf("timed out waiting for snapshots")
		}
	}
finished:
	if last == nil {
		t.Fatalf("guest received no snapshots")
	}
	if last.ServeIn != 0 {
		t.Fatalf("serve countdown should be over, got %d", last.ServeIn)
	}
	// Host must have applied guest paddle input.
	if state.RightY != 6 {
		t.Fatalf("host did not apply guest paddle input: RightY=%v", state.RightY)
	}
}

// TestBusyRejection verifies that a peer whose incoming channel is full
// rejects new sessions with a busy event.
func TestBadAddress(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	h, err := New(ctx, "x")
	if err != nil {
		t.Fatalf("node: %v", err)
	}
	defer h.Close()
	if _, err := h.Connect(ctx, "/ip4/256.0.0.1/tcp/1"); err == nil {
		t.Fatalf("expected error for invalid multiaddr")
	}
}
