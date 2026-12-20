package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"syscall"
	"time"
)

// Una conexión aceptada o rechazada confirma el estado del puerto. Un
// timeout no permite distinguir un filtro de un equipo fuera de servicio.
type tcpSnapshot struct {
	Known       map[string]bool `json:"last_known_open"`
	Unconfirmed []string        `json:"unconfirmed,omitempty"`
}

type tcpMonitor struct {
	ports []string
	slots chan struct{}
	dial  func(context.Context, string, string) (net.Conn, error)
}

func newTCPMonitor(ports []string) *tcpMonitor {
	if len(ports) == 0 {
		ports = defaultTCPPorts
	}
	dialer := &net.Dialer{Timeout: time.Second}
	return &tcpMonitor{ports: ports, slots: make(chan struct{}, 16), dial: dialer.DialContext}
}

func (m *tcpMonitor) read(ctx context.Context, host string) (sample, error) {
	// Una conexión por equipo a la vez, con un límite común para todo el archivo.
	select {
	case m.slots <- struct{}{}:
		defer func() { <-m.slots }()
	case <-ctx.Done():
		return sample{}, ctx.Err()
	}
	s := &tcpSnapshot{Known: make(map[string]bool)}
	var firstErr error
	for _, port := range m.ports {
		if err := ctx.Err(); err != nil {
			return sample{}, err
		}
		conn, err := m.dial(ctx, "tcp", net.JoinHostPort(host, port))
		switch {
		case err == nil:
			conn.Close()
			s.Known[port] = true
		case errors.Is(err, syscall.ECONNREFUSED):
			s.Known[port] = false
		default:
			if firstErr == nil {
				firstErr = err
			}
			s.Unconfirmed = append(s.Unconfirmed, port)
		}
	}
	if len(s.Known) == 0 {
		return sample{}, fmt.Errorf("ningún puerto TCP respondió: %w", firstErr)
	}
	return sample{TCP: s}, nil
}

func (m *tcpMonitor) summary(s *tcpSnapshot) string {
	var open []string
	for _, port := range m.ports {
		if s.Known[port] {
			open = append(open, port)
		}
	}
	if len(open) == 0 {
		open = []string{"ninguno"}
	}
	msg := "TCP abiertos · " + strings.Join(open, ",")
	if len(s.Unconfirmed) > 0 {
		msg += " · sin confirmar · " + strings.Join(s.Unconfirmed, ",")
	}
	return msg
}
