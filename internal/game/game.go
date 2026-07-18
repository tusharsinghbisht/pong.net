// Package game implements the authoritative Pong simulation: field
// dimensions, paddle movement with momentum, ball physics, scoring and
// match lifecycle. It contains no I/O so it can be shared by the host
// (which simulates) and the guest (which renders snapshots).
package game

import (
	"math"
	"math/rand"
)

// Field and timing constants. The field is measured in terminal cells.
const (
	Width   = 72 // interior width in cells
	Height  = 16 // interior height in cells
	PaddleH = 4  // paddle height in cells

	LeftPaddleX  = 2         // column of the left paddle
	RightPaddleX = Width - 3 // column of the right paddle

	TPS      = 30 // simulation ticks per second
	WinScore = 5  // points needed to win a match

	ServeTicks = TPS * 2 // freeze time before a serve
)

// Physics tuning constants.
const (
	ballStartSpeed = 0.65 // cells per tick
	ballMaxSpeed   = 1.9
	ballAccel      = 1.06 // speed multiplier on each paddle hit
	maxBounceAngle = 65 * math.Pi / 180

	// Paddle movement: each key press adds an impulse; velocity decays
	// with friction every tick, giving a smooth glide with key auto-repeat.
	PaddleImpulse  = 0.6
	PaddleFriction = 0.72
	paddleMaxV     = 2.2
)

// Side identifies a player.
type Side string

const (
	Left  Side = "left"
	Right Side = "right"
)

// State is the complete, serializable state of a match. The host owns the
// authoritative instance and broadcasts it to the guest every tick.
type State struct {
	BallX  float64 `json:"bx"`
	BallY  float64 `json:"by"`
	BallVX float64 `json:"bvx"`
	BallVY float64 `json:"bvy"`

	LeftY  float64 `json:"ly"` // top cell of left paddle
	RightY float64 `json:"ry"` // top cell of right paddle
	LeftV  float64 `json:"lv"` // left paddle velocity (host-simulated)
	RightV float64 `json:"rv"` // right paddle velocity (guest-simulated locally)

	ScoreL int `json:"sl"`
	ScoreR int `json:"sr"`

	ServeIn int    `json:"si"` // ticks until the ball starts moving
	Paused  bool   `json:"p"`
	Over    bool   `json:"o"`
	Winner  string `json:"w"` // "left" or "right" when Over
}

// New returns a State positioned for a fresh match.
func New() *State {
	s := &State{}
	s.ResetMatch(rand.New(rand.NewSource(rand.Int63())))
	return s
}

// ResetMatch zeroes the scores and serves a new ball.
func (s *State) ResetMatch(rng *rand.Rand) {
	s.ScoreL, s.ScoreR = 0, 0
	s.Over = false
	s.Paused = false
	s.Winner = ""
	s.serve(rng)
}

// serve places the ball at the center with a pending random trajectory.
func (s *State) serve(rng *rand.Rand) {
	s.BallX = Width / 2
	s.BallY = Height / 2
	s.LeftY = (Height - PaddleH) / 2
	s.RightY = (Height - PaddleH) / 2
	s.LeftV, s.RightV = 0, 0

	angle := (rng.Float64()*2 - 1) * maxBounceAngle * 0.6
	dir := 1.0
	if rng.Intn(2) == 0 {
		dir = -1
	}
	s.BallVX = math.Cos(angle) * ballStartSpeed * dir
	s.BallVY = math.Sin(angle) * ballStartSpeed
	s.ServeIn = ServeTicks
}

// Impulse applies a movement impulse (-1 up, +1 down) to a paddle.
func (s *State) Impulse(side Side, dir float64) {
	if side == Left {
		s.LeftV = ImpulseV(s.LeftV, dir)
	} else {
		s.RightV = ImpulseV(s.RightV, dir)
	}
}

// ImpulseV applies a directional impulse to a paddle velocity. Shared by the
// host simulation and the guest's local paddle prediction so both behave
// identically.
func ImpulseV(v, dir float64) float64 {
	return clamp(v+dir*PaddleImpulse, -paddleMaxV, paddleMaxV)
}

// IntegratePaddle advances a paddle by one tick: position += velocity with
// bounds clamping, then velocity decays by friction.
func IntegratePaddle(y, v float64) (float64, float64) {
	y = clamp(y+v, 0, Height-PaddleH)
	v *= PaddleFriction
	return y, v
}

// SetPaddleY sets an absolute paddle position (used for network input).
func (s *State) SetPaddleY(side Side, y float64) {
	y = clamp(y, 0, Height-PaddleH)
	if side == Left {
		s.LeftY = y
	} else {
		s.RightY = y
	}
}

// Step advances the simulation by one tick. Only the host calls this.
func (s *State) Step(rng *rand.Rand) {
	if s.Over || s.Paused {
		return
	}

	// Integrate paddle momentum.
	s.LeftY, s.LeftV = IntegratePaddle(s.LeftY, s.LeftV)
	s.RightY, s.RightV = IntegratePaddle(s.RightY, s.RightV)

	// Ball is frozen while the serve countdown runs.
	if s.ServeIn > 0 {
		s.ServeIn--
		return
	}

	nx := s.BallX + s.BallVX
	ny := s.BallY + s.BallVY

	// Top / bottom walls.
	if ny < 0 {
		ny = -ny
		s.BallVY = -s.BallVY
	}
	if ny > Height-1 {
		ny = 2*(Height-1) - ny
		s.BallVY = -s.BallVY
	}

	// Paddle crossings.
	if s.BallVX < 0 && s.BallX > LeftPaddleX && nx <= LeftPaddleX {
		if ny >= s.LeftY-0.5 && ny <= s.LeftY+PaddleH-1+0.5 {
			s.bounce(Left, ny)
			nx = LeftPaddleX + s.BallVX
			ny = s.BallY + s.BallVY
		}
	} else if s.BallVX > 0 && s.BallX < RightPaddleX && nx >= RightPaddleX {
		if ny >= s.RightY-0.5 && ny <= s.RightY+PaddleH-1+0.5 {
			s.bounce(Right, ny)
			nx = RightPaddleX + s.BallVX
			ny = s.BallY + s.BallVY
		}
	}

	s.BallX, s.BallY = nx, ny

	// Goals.
	if s.BallX < 0 {
		s.ScoreR++
		s.afterGoal(rng)
	} else if s.BallX > Width-1 {
		s.ScoreL++
		s.afterGoal(rng)
	}
}

// bounce reflects the ball off a paddle, angling by hit position and
// slightly accelerating the ball.
func (s *State) bounce(side Side, hitY float64) {
	var paddleCenter float64
	dir := 1.0
	if side == Left {
		paddleCenter = s.LeftY + (PaddleH-1)/2.0
	} else {
		paddleCenter = s.RightY + (PaddleH-1)/2.0
		dir = -1
	}
	rel := clamp((hitY-paddleCenter)/(PaddleH/2.0+0.5), -1, 1)
	angle := rel * maxBounceAngle
	speed := math.Min(math.Hypot(s.BallVX, s.BallVY)*ballAccel, ballMaxSpeed)
	s.BallVX = math.Cos(angle) * speed * dir
	s.BallVY = math.Sin(angle) * speed
}

func (s *State) afterGoal(rng *rand.Rand) {
	if s.ScoreL >= WinScore {
		s.Over = true
		s.Winner = string(Left)
		return
	}
	if s.ScoreR >= WinScore {
		s.Over = true
		s.Winner = string(Right)
		return
	}
	s.serve(rng)
}

func clamp(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
