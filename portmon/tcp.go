package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	portCount    = 65535
	checkTimeout = time.Second
)

type portState byte

const (
	unknown portState = iota
	open
	closed
)

// El silencio, sobre todo en UDP, no confirma ni la apertura ni el cierre.
type portSnapshot struct {
	Known       map[string]bool `json:"last_known_open"`
	Unconfirmed []string        `json:"unconfirmed,omitempty"`
}

type networkMonitor struct {
	ports   []string
	slots   chan struct{}
	dial    func(context.Context, string, string) (net.Conn, error)
	updates chan<- observation
}

// El inicio de la ronda y sus resultados pasan por el mismo escritor que
// la muestra completa. Ninguna conexión escribe directamente en el historial.
type checkUpdate struct {
	total          int
	protocol, port string
	state          portState
}

func (m *networkMonitor) report(ctx context.Context, host string, step checkUpdate) {
	if m.updates == nil {
		return
	}
	select {
	case m.updates <- observation{host: host, at: time.Now().UTC(), step: &step}:
	case <-ctx.Done():
	}
}

func newNetworkMonitor(ports []string) *networkMonitor {
	if len(ports) == 0 {
		ports = make([]string, portCount)
		for i := range ports {
			ports[i] = strconv.Itoa(i + 1)
		}
	}
	dialer := &net.Dialer{Timeout: checkTimeout}
	return &networkMonitor{ports: ports, slots: make(chan struct{}, 5), dial: dialer.DialContext}
}

func monitorUDP(host string) bool {
	ip, err := netip.ParseAddr(host)
	return err == nil && (ip.IsPrivate() || ip.IsLoopback())
}

func (m *networkMonitor) check(ctx context.Context, network, address string) error {
	conn, err := m.dial(ctx, network, address)
	if err != nil {
		return err
	}
	defer conn.Close()
	if network == "tcp" {
		return nil
	}

	// En UDP, Dial solo fija el destino. Hace falta recibir un datagrama
	// de ese mismo par, aunque su contenido también esté vacío.
	if conn.LocalAddr().String() == conn.RemoteAddr().String() {
		return errors.New("el socket UDP coincide con el destino")
	}
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	if err := conn.SetDeadline(time.Now().Add(checkTimeout)); err != nil {
		return err
	}
	if _, err := conn.Write([]byte{}); err != nil {
		return err
	}
	var b [1]byte
	_, err = conn.Read(b[:])
	return err
}

func (m *networkMonitor) read(ctx context.Context, host string) (sample, error) {
	// Repartir la carga durante el intervalo habitual de 30 minutos.
	select {
	case m.slots <- struct{}{}:
		defer func() { <-m.slots }()
	case <-ctx.Done():
		return sample{}, ctx.Err()
	}
	tcp := make([]portState, len(m.ports))
	var udp []portState
	if monitorUDP(host) {
		udp = make([]portState, len(m.ports))
	}
	m.report(ctx, host, checkUpdate{total: len(tcp) + len(udp)})
	var wg sync.WaitGroup
	var first sync.Once
	var firstErr error
	check := func(network, port string) portState {
		err := m.check(ctx, network, net.JoinHostPort(host, port))
		state := unknown
		switch {
		case err == nil:
			state = open
		case errors.Is(err, syscall.ECONNREFUSED):
			state = closed
		default:
			first.Do(func() { firstErr = err })
		}
		if ctx.Err() == nil {
			m.report(ctx, host, checkUpdate{protocol: strings.ToUpper(network), port: port, state: state})
		}
		return state
	}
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
			tcp[i] = check("tcp", port)
			if udp != nil && ctx.Err() == nil {
				udp[i] = check("udp", port)
			}
		})
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return sample{}, err
	}
	s := sample{TCP: m.snapshot(tcp), UDP: m.snapshot(udp)}
	if len(s.TCP.Known) == 0 && (s.UDP == nil || len(s.UDP.Known) == 0) {
		return sample{}, fmt.Errorf("ningún puerto respondió: %w", firstErr)
	}
	return s, nil
}

// Mantener el orden numérico aunque las conexiones terminen en otro orden.
func (m *networkMonitor) snapshot(states []portState) *portSnapshot {
	if states == nil {
		return nil
	}
	s := &portSnapshot{Known: make(map[string]bool)}
	for i, port := range m.ports {
		if states[i] == unknown {
			s.Unconfirmed = append(s.Unconfirmed, port)
		} else {
			s.Known[port] = states[i] == open
		}
	}
	return s
}

func (m *networkMonitor) summary(s *portSnapshot) string {
	if s == nil {
		return ""
	}
	var open []string
	for _, port := range m.ports {
		if s.Known[port] {
			open = append(open, port)
		}
	}
	return strings.Join(open, ",")
}
