package main

import (
	"math"
	"math/rand"
	"time"

	"github.com/go-vgo/robotgo"
)

const (
	defaultMouseSeconds = 60  // segundos entre movimientos del ratón
	defaultMouseCm      = 0.5 // distancia de cada movimiento en centímetros
	maxMouseCm          = 50.0

	// fallbackPixelsPerCm equivale a 96 ppp; se usa si no se conoce el tamaño
	// físico de la pantalla.
	fallbackPixelsPerCm = 96 / 2.54
	mouseStepPause      = 10 * time.Millisecond
)

// mouseNudger mueve el ratón una distancia corta en una dirección aleatoria y
// lo devuelve inmediatamente a su sitio.
// Las funciones se inyectan para poder probarlo sin mover el ratón real.
type mouseNudger struct {
	location func() (int, int)
	move     func(x, y int)
	sleep    func(time.Duration)
	angle    func() float64
}

func newMouseNudger() *mouseNudger {
	return &mouseNudger{
		location: robotgo.Location,
		move:     func(x, y int) { robotgo.Move(x, y) },
		sleep:    time.Sleep,
		angle:    func() float64 { return rand.Float64() * 2 * math.Pi },
	}
}

// run mueve el ratón cada interval, indefinidamente.
func (m *mouseNudger) run(interval time.Duration, cm float64) {
	for {
		m.sleep(interval)
		m.nudge(cm * pixelsPerCm()) // se recalcula por si cambia la pantalla
	}
}

// nudge desplaza el ratón distance píxeles y lo devuelve enseguida a su sitio.
func (m *mouseNudger) nudge(distance float64) {
	x, y := m.location()
	angle := m.angle()
	dx := int(math.Round(distance * math.Cos(angle)))
	dy := int(math.Round(distance * math.Sin(angle)))
	m.glide(x, y, x+dx, y+dy)
	awayX, awayY := m.location()
	if awayX == x && awayY == y {
		// Está pegado a un borde de la pantalla: prueba en sentido contrario.
		m.glide(x, y, x-dx, y-dy)
		awayX, awayY = m.location()
	}
	m.glide(awayX, awayY, x, y)
}

// glide recorre el trayecto en línea recta, de píxel en píxel.
func (m *mouseNudger) glide(fromX, fromY, toX, toY int) {
	dx, dy := float64(toX-fromX), float64(toY-fromY)
	steps := int(math.Max(math.Abs(dx), math.Abs(dy)))
	for i := 1; i <= steps; i++ {
		t := float64(i) / float64(steps)
		m.move(fromX+int(math.Round(dx*t)), fromY+int(math.Round(dy*t)))
		m.sleep(mouseStepPause)
	}
}
