package p2p

import (
	"bufio"
	"errors"
	"sync"

	"github.com/libp2p/go-libp2p/core/network"
	"github.com/libp2p/go-libp2p/core/peer"

	"pong.net/internal/proto"
)

// ErrSessionClosed is returned when sending on a closed session.
var ErrSessionClosed = errors.New("p2p: session closed")

// Session is an established game channel with a remote peer. The hello
// handshake has already completed when a Session is handed out.
type Session struct {
	stream     network.Stream
	RemoteID   peer.ID
	RemoteName string

	inbox chan proto.Msg
	done  chan struct{}

	writeMu   sync.Mutex
	closeOnce sync.Once
}

func newSession(st network.Stream, remoteName string) *Session {
	s := &Session{
		stream:     st,
		RemoteID:   st.Conn().RemotePeer(),
		RemoteName: remoteName,
		inbox:      make(chan proto.Msg, 64),
		done:       make(chan struct{}),
	}
	go s.readLoop()
	return s
}

func (s *Session) readLoop() {
	defer s.Close()
	r := bufio.NewReader(s.stream)
	for {
		m, err := proto.Read(r)
		if err != nil {
			return
		}
		select {
		case s.inbox <- m:
		case <-s.done:
			return
		}
	}
}

// Send writes one message to the remote peer.
func (s *Session) Send(m proto.Msg) error {
	select {
	case <-s.done:
		return ErrSessionClosed
	default:
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return proto.Write(s.stream, m)
}

// Inbox delivers decoded messages from the remote peer.
func (s *Session) Inbox() <-chan proto.Msg { return s.inbox }

// Done is closed when the session terminates for any reason.
func (s *Session) Done() <-chan struct{} { return s.done }

// Close tears down the session and its underlying stream.
func (s *Session) Close() error {
	s.closeOnce.Do(func() {
		close(s.done)
		s.stream.Close()
	})
	return nil
}
