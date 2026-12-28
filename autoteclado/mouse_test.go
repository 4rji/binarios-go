package main

import (
	"math"
	"testing"
	"time"
)

// fakeMouse simula un cursor limitado a una pantalla de 1000x800 y guarda el
// punto más alejado de (startX, startY) por el que ha pasado.
type fakeMouse struct {
	x, y, startX, startY int
	farX, farY           int
	farthest             float64
}

func newFakeMouse(x, y int) *fakeMouse {
	return &fakeMouse{x: x, y: y, startX: x, startY: y, farX: x, farY: y}
}

func (f *fakeMouse) nudger(angle float64) *mouseNudger {
	return &mouseNudger{
		location: func() (int, int) { return f.x, f.y },
		move: func(x, y int) {
			f.x, f.y = min(max(x, 0), 999), min(max(y, 0), 799)
			if d := math.Hypot(float64(f.x-f.startX), float64(f.y-f.startY)); d > f.farthest {
				f.farthest, f.farX, f.farY = d, f.x, f.y
			}
		},
		sleep: func(time.Duration) {},
		angle: func() float64 { return angle },
	}
}

func TestNudgeMovesShortDistanceAndReturns(t *testing.T) {
	for degrees := 0; degrees < 360; degrees += 15 {
		mouse := newFakeMouse(500, 400)
		mouse.nudger(float64(degrees) * math.Pi / 180).nudge(20)
		if math.Abs(mouse.farthest-20) > 1 {
			t.Errorf("%d°: moved %.2f px, want about 20", degrees, mouse.farthest)
		}
		if mouse.x != 500 || mouse.y != 400 {
			t.Errorf("%d°: returned to (%d, %d), want (500, 400)", degrees, mouse.x, mouse.y)
		}
	}
}

func TestNudgeAtScreenEdgeMovesInwardAndReturns(t *testing.T) {
	mouse := newFakeMouse(999, 400)
	mouse.nudger(0).nudge(20)
	if mouse.farX != 979 || mouse.farY != 400 {
		t.Errorf("mouse reached (%d, %d), want (979, 400)", mouse.farX, mouse.farY)
	}
	if mouse.x != 999 || mouse.y != 400 {
		t.Errorf("mouse returned to (%d, %d), want (999, 400)", mouse.x, mouse.y)
	}
}

func TestPixelsPerCmIsPlausible(t *testing.T) {
	if got := pixelsPerCm(); got < 5 || got > 300 {
		t.Errorf("pixelsPerCm() = %v", got)
	}
}
