// Package proto defines the wire protocol exchanged between two peers over
// a single libp2p stream: length-prefixed JSON messages.
package proto

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"pong.net/internal/game"
)

// MaxMsgSize bounds a single encoded message.
const MaxMsgSize = 1 << 16

// Message types.
const (
	TypeHello = "hello" // handshake, carries Name
	TypeInput = "input" // guest -> host: absolute paddle Y
	TypeState = "state" // host -> guest: full snapshot
	TypeChat  = "chat"  // either direction: chat line
	TypeEvent = "event" // control events (see Ev* constants)
	TypePing  = "ping"  // latency probe, carries TS (unix nano)
	TypePong  = "pong"  // latency reply, echoes TS
)

// Control events carried in Msg.Event.
const (
	EvBusy    = "busy"    // peer rejected the session (already playing)
	EvPause   = "pause"   // request/toggle pause (host decides)
	EvRematch = "rematch" // player wants a rematch
	EvQuit    = "quit"    // player left the game
)

// ErrTooLarge is returned when a message exceeds MaxMsgSize.
var ErrTooLarge = errors.New("proto: message too large")

// Msg is the single envelope type for all protocol traffic.
type Msg struct {
	Type  string      `json:"t"`
	Name  string      `json:"n,omitempty"`  // hello
	Y     float64     `json:"y,omitempty"`  // input
	State *game.State `json:"s,omitempty"`  // state
	Text  string      `json:"x,omitempty"`  // chat
	Event string      `json:"e,omitempty"`  // event
	TS    int64       `json:"ts,omitempty"` // ping/pong
}

// Write encodes m as a 4-byte big-endian length prefix followed by JSON.
// Callers must serialize concurrent writes (e.g. with a mutex).
func Write(w io.Writer, m Msg) error {
	data, err := json.Marshal(m)
	if err != nil {
		return fmt.Errorf("proto: marshal: %w", err)
	}
	var hdr [4]byte
	binary.BigEndian.PutUint32(hdr[:], uint32(len(data)))
	if _, err := w.Write(hdr[:]); err != nil {
		return err
	}
	if _, err := w.Write(data); err != nil {
		return err
	}
	return nil
}

// Read decodes one message written by Write.
func Read(r io.Reader) (Msg, error) {
	var hdr [4]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return Msg{}, err
	}
	n := binary.BigEndian.Uint32(hdr[:])
	if n == 0 || n > MaxMsgSize {
		return Msg{}, ErrTooLarge
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(r, buf); err != nil {
		return Msg{}, err
	}
	var m Msg
	if err := json.Unmarshal(buf, &m); err != nil {
		return Msg{}, fmt.Errorf("proto: unmarshal: %w", err)
	}
	return m, nil
}
