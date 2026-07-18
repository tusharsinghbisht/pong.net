package proto

import (
	"bytes"
	"testing"

	"pong.net/internal/game"
)

func TestRoundTrip(t *testing.T) {
	msgs := []Msg{
		{Type: TypeHello, Name: "alice"},
		{Type: TypeInput, Y: 7.5},
		{Type: TypeChat, Text: "gl hf!"},
		{Type: TypeEvent, Event: EvRematch},
		{Type: TypePing, TS: 123456789},
		{Type: TypeState, State: &game.State{
			BallX: 10.5, BallY: 3.25, BallVX: 0.7, BallVY: -0.4,
			LeftY: 2, RightY: 9, ScoreL: 3, ScoreR: 4,
			ServeIn: 12, Paused: true,
		}},
	}
	var buf bytes.Buffer
	for _, m := range msgs {
		if err := Write(&buf, m); err != nil {
			t.Fatalf("Write: %v", err)
		}
	}
	for i, want := range msgs {
		got, err := Read(&buf)
		if err != nil {
			t.Fatalf("Read #%d: %v", i, err)
		}
		if got.Type != want.Type || got.Name != want.Name || got.Y != want.Y ||
			got.Text != want.Text || got.Event != want.Event || got.TS != want.TS {
			t.Fatalf("#%d mismatch: got %+v want %+v", i, got, want)
		}
		if want.State != nil {
			if got.State == nil || *got.State != *want.State {
				t.Fatalf("#%d state mismatch: got %+v want %+v", i, got.State, want.State)
			}
		}
	}
}

func TestRejectsOversized(t *testing.T) {
	var buf bytes.Buffer
	var hdr [4]byte
	hdr[3] = 0x01 // 1 byte? no: big-endian 1
	buf.Write(hdr[:])
	// n = 1, no payload follows → ReadFull fails
	if _, err := Read(&buf); err == nil {
		t.Fatalf("expected error for truncated payload")
	}

	buf.Reset()
	// Big-endian length larger than MaxMsgSize.
	b := []byte{0x00, 0x02, 0x00, 0x01}
	buf.Write(b)
	if _, err := Read(&buf); err != ErrTooLarge {
		t.Fatalf("expected ErrTooLarge, got %v", err)
	}
}
