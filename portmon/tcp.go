package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const tcpPortCount = 65535

// Una conexión aceptada o rechazada confirma el estado del puerto. Un
// timeout no permite distinguir un filtro de un equipo fuera de servicio.
type tcpSnapshot struct {
	Known       map[string]bool `json:"last_known_open"`
	Unconfirmed []string        `json:"unconfirmed,omitempty"`
}

type tcpMonitor struct {
	ports  []string
	slots  chan struct{}
	dial   func(context.Context, string, string) (net.Conn, error)
	onOpen func(host, port string)
}

func newTCPMonitor(ports []string) *tcpMonitor {
	if len(ports) == 0 {
		ports = make([]string, tcpPortCount)
		for i := range ports {
			ports[i] = strconv.Itoa(i + 1)
		}
	}
	dialer := &net.Dialer{Timeout: time.Second}
	return &tcpMonitor{ports: ports, slots: make(chan struct{}, 5), dial: dialer.DialContext}
}

func (m *tcpMonitor) read(ctx context.Context, host string) (sample, error) {
	// Repartir la carga durante el intervalo habitual de 30 minutos.
	select {
	case m.slots <- struct{}{}:
		defer func() { <-m.slots }()
	case <-ctx.Done():
		return sample{}, ctx.Err()
	}
	const (
		unknown = iota
		open
		closed
	)
	states := make([]byte, len(m.ports))
	var wg sync.WaitGroup
	var first sync.Once
	var firstErr error
	pace := time.NewTicker(25 * time.Millisecond)
	defer pace.Stop()
	for i, port := range m.ports {
		if i > 0 {
			select {
			case <-pace.C:
			case <-ctx.Done():
			}
		}
		if ctx.Err() != nil {
			break
		}
		wg.Go(func() {
			conn, err := m.dial(ctx, "tcp", net.JoinHostPort(host, port))
			switch {
			case err == nil:
				conn.Close()
				states[i] = open
				if m.onOpen != nil && ctx.Err() == nil {
					m.onOpen(host, port)
				}
			case errors.Is(err, syscall.ECONNREFUSED):
				states[i] = closed
			default:
				first.Do(func() { firstErr = err })
			}
		})
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return sample{}, err
	}
	// Mantener el orden numérico aunque las conexiones terminen en otro orden.
	s := &tcpSnapshot{Known: make(map[string]bool)}
	for i, port := range m.ports {
		if states[i] == unknown {
			s.Unconfirmed = append(s.Unconfirmed, port)
		} else {
			s.Known[port] = states[i] == open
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
	return strings.Join(open, ",")
}
