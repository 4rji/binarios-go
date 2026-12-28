package main

import (
	"math"
	"testing"
	"time"
)

// fakeMouse simula un cursor limitado a una pantalla de 1000x800.
type fakeMouse struct{ x, y, moves int }

func (f *fakeMouse) nudger(angle float64) *mouseNudger {
	return &mouseNudger{
		location: func() (int, int) { return f.x, f.y },
		move: func(x, y int) {
			f.x, f.y = min(max(x, 0), 999), min(max(y, 0), 799)
			f.moves++
		},
		sleep: func(time.Duration) {},
		angle: func() float64 { return angle },
	}
}

func TestNudgeMovesShortDistanceAndReturns(t *testing.T) {
	for degrees := 0; degrees < 360; degrees += 15 {
		mouse := &fakeMouse{x: 500, y: 400}
		m := mouse.nudger(float64(degrees) * math.Pi / 180)

		m.nudge(20)
		if got := math.Hypot(float64(mouse.x-500), float64(mouse.y-400)); math.Abs(got-20) > 1 {
			t.Errorf("%d°: moved %.2f px, want about 20", degrees, got)
		}
		m.nudge(20)
		if mouse.x != 500 || mouse.y != 400 {
			t.Errorf("%d°: returned to (%d, %d), want (500, 400)", degrees, mouse.x, mouse.y)
		}
	}
}

func TestNudgeRespectsUserMovement(t *testing.T) {
	mouse := &fakeMouse{x: 500, y: 400}
	m := mouse.nudger(0)
	m.nudge(20)
	mouse.x, mouse.y = 100, 100 // el usuario mueve el ratón
	m.nudge(20)
	if mouse.x != 120 || mouse.y != 100 {
		t.Errorf("mouse at (%d, %d), want (120, 100), near the user's position", mouse.x, mouse.y)
	}
}

func TestNudgeAtScreenEdgeMovesInward(t *testing.T) {
	mouse := &fakeMouse{x: 999, y: 400}
	mouse.nudger(0).nudge(20)
	if mouse.x != 979 || mouse.y != 400 {
		t.Errorf("mouse at (%d, %d), want (979, 400)", mouse.x, mouse.y)
	}
}

func TestPixelsPerCmIsPlausible(t *testing.T) {
	if got := pixelsPerCm(); got < 5 || got > 300 {
		t.Errorf("pixelsPerCm() = %v", got)
	}
}
