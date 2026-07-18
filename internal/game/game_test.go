package game

import (
	"math"
	"math/rand"
	"testing"
)

func testState() (*State, *rand.Rand) {
	rng := rand.New(rand.NewSource(42))
	s := &State{}
	s.ResetMatch(rng)
	return s, rng
}

// skipServe fast-forwards past the serve countdown.
func skipServe(s *State, rng *rand.Rand) {
	for s.ServeIn > 0 {
		s.Step(rng)
	}
}

func TestServeCountdownFreezesBall(t *testing.T) {
	s, rng := testState()
	if s.ServeIn != ServeTicks {
		t.Fatalf("ServeIn = %d, want %d", s.ServeIn, ServeTicks)
	}
	bx, by := s.BallX, s.BallY
	s.Step(rng)
	if s.BallX != bx || s.BallY != by {
		t.Fatalf("ball moved during serve countdown")
	}
	if s.ServeIn != ServeTicks-1 {
		t.Fatalf("ServeIn did not decrement: %d", s.ServeIn)
	}
}

func TestBallMovesAfterServe(t *testing.T) {
	s, rng := testState()
	skipServe(s, rng)
	bx := s.BallX
	s.Step(rng)
	if s.BallX == bx {
		t.Fatalf("ball did not move after serve")
	}
}

func TestWallBounce(t *testing.T) {
	s, rng := testState()
	skipServe(s, rng)
	s.BallX, s.BallY = Width/2, 0.5
	s.BallVX, s.BallVY = 0, -1
	s.Step(rng)
	if s.BallVY <= 0 {
		t.Fatalf("ball should reflect off top wall, VY=%v", s.BallVY)
	}
	s.BallY = Height - 1.5
	s.BallVY = 1
	s.Step(rng)
	if s.BallVY >= 0 {
		t.Fatalf("ball should reflect off bottom wall, VY=%v", s.BallVY)
	}
}

func TestPaddleBounceAccelerates(t *testing.T) {
	s, rng := testState()
	skipServe(s, rng)
	s.LeftY = (Height - PaddleH) / 2
	s.BallX, s.BallY = LeftPaddleX+0.5, s.LeftY+PaddleH/2
	s.BallVX, s.BallVY = -ballStartSpeed, 0
	before := math.Hypot(s.BallVX, s.BallVY)
	s.Step(rng)
	if s.BallVX <= 0 {
		t.Fatalf("ball should move right after left paddle hit, VX=%v", s.BallVX)
	}
	after := math.Hypot(s.BallVX, s.BallVY)
	if after <= before {
		t.Fatalf("ball should accelerate on paddle hit: %v -> %v", before, after)
	}
}

func TestEdgeHitAnglesBall(t *testing.T) {
	s, rng := testState()
	skipServe(s, rng)
	s.LeftY = (Height - PaddleH) / 2
	// Hit the very top edge of the paddle.
	s.BallX, s.BallY = LeftPaddleX+0.5, s.LeftY
	s.BallVX, s.BallVY = -ballStartSpeed, 0
	s.Step(rng)
	if s.BallVY >= 0 {
		t.Fatalf("top-edge hit should send ball upwards, VY=%v", s.BallVY)
	}
}

func TestMissedPaddleScores(t *testing.T) {
	s, rng := testState()
	skipServe(s, rng)
	s.LeftY = 0
	s.BallX, s.BallY = 1, Height-1 // far from paddle
	s.BallVX, s.BallVY = -1, 0
	s.Step(rng)
	s.Step(rng)
	if s.ScoreR != 1 {
		t.Fatalf("right player should score, ScoreR=%d", s.ScoreR)
	}
	if s.ServeIn != ServeTicks {
		t.Fatalf("serve countdown should restart after a goal")
	}
}

func TestMatchEndsAtWinScore(t *testing.T) {
	s, rng := testState()
	s.ScoreL = WinScore - 1
	s.ServeIn = 0
	s.LeftY = 0
	s.BallX, s.BallY = Width-2, Height-1
	s.BallVX, s.BallVY = 1, 0
	s.Step(rng)
	s.Step(rng)
	if !s.Over || s.Winner != string(Left) {
		t.Fatalf("expected left to win: over=%v winner=%q", s.Over, s.Winner)
	}
	// Simulation halts once over.
	bx := s.BallX
	s.Step(rng)
	if s.BallX != bx {
		t.Fatalf("ball moved after game over")
	}
}

func TestPauseFreezesSimulation(t *testing.T) {
	s, rng := testState()
	s.Paused = true
	s.ServeIn = 0
	bx, by := s.BallX, s.BallY
	s.Step(rng)
	if s.BallX != bx || s.BallY != by {
		t.Fatalf("ball moved while paused")
	}
}

func TestPaddleStaysInBounds(t *testing.T) {
	s, rng := testState()
	for i := 0; i < 200; i++ {
		s.Impulse(Left, -1)
		s.Step(rng)
	}
	if s.LeftY < 0 {
		t.Fatalf("paddle escaped top bound: %v", s.LeftY)
	}
	for i := 0; i < 200; i++ {
		s.Impulse(Left, 1)
		s.Step(rng)
	}
	if s.LeftY > Height-PaddleH {
		t.Fatalf("paddle escaped bottom bound: %v", s.LeftY)
	}
}

func TestRematchResetsState(t *testing.T) {
	s, rng := testState()
	s.ScoreL, s.ScoreR = WinScore, 1
	s.Over = true
	s.Winner = string(Left)
	s.ResetMatch(rng)
	if s.Over || s.ScoreL != 0 || s.ScoreR != 0 || s.Winner != "" {
		t.Fatalf("ResetMatch did not reset: %+v", s)
	}
}
