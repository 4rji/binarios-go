package main

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/synctest"
	"time"
)

func TestTCPByDefault(t *testing.T) {
	for _, input := range []string{"192.0.2.1", "ips-lab -o", "-t 10 ips.txt", "local"} {
		o, err := parseArgs(strings.Fields(input))
		if err != nil || o.useSSH {
			t.Fatalf("%q: %+v %v", input, o, err)
		}
	}
	for _, input := range []string{"-u admin ips.txt", "ips.txt -i key", "-k hosts ips.txt", "ips.txt -u admin -p 2222"} {
		o, err := parseArgs(strings.Fields(input))
		if err != nil || !o.useSSH || len(o.ports) != 0 {
			t.Fatalf("%q: %+v %v", input, o, err)
		}
	}
	for _, flag := range []string{"-p", "-c"} {
		o, err := parseArgs([]string{flag, "65535, 080,80,22", "ips-lab", "-o"})
		if err != nil || o.useSSH || !slices.Equal(o.ports, []string{"22", "80", "65535"}) {
			t.Fatal(o, err)
		}
	}
	if o, err := parseArgs([]string{"ips.txt", "-p", "22"}); err != nil || o.useSSH || !slices.Equal(o.ports, []string{"22"}) {
		t.Fatal(o, err)
	}
	for _, input := range []string{"ips.txt -p 0", "-p 65536 ips.txt", "ips.txt -p 1,,2", "ips.txt -p a", "-c 80 ips.txt -u admin", "-p 22 ips.txt -c 22", "ips.txt -u admin -p 22,80"} {
		if _, err := parseArgs(strings.Fields(input)); err == nil {
			t.Errorf("aceptó %q", input)
		}
	}
}

func TestAllNetworkPorts(t *testing.T) {
	// Reloj virtual y conexiones simuladas, sin tráfico de red.
	synctest.Test(t, func(t *testing.T) {
		opts, err := parseArgs([]string{"ips-lab", "-o"})
		if err != nil {
			t.Fatal(err)
		}
		m := newNetworkMonitor(opts.ports)
		seenTCP := make([]atomic.Uint32, 65536)
		seenUDP := make([]atomic.Uint32, 65536)
		m.dial = func(ctx context.Context, network, address string) (net.Conn, error) {
			port, err := strconv.ParseUint(strings.TrimPrefix(address, "10.0.0.1:"), 10, 16)
			if err != nil || port == 0 || (network != "tcp" && network != "udp") {
				t.Errorf("destino inválido: %s %s", network, address)
				return nil, syscall.ECONNREFUSED
			}
			if network == "udp" {
				seenUDP[port].Add(1)
				time.Sleep(time.Second)
				return nil, os.ErrDeadlineExceeded
			}
			seenTCP[port].Add(1)
			switch port {
			case 1, 10000, 65535:
				conn, peer := net.Pipe()
				peer.Close()
				return conn, nil
			case 22:
				return nil, syscall.ECONNREFUSED
			}
			time.Sleep(time.Second)
			return nil, os.ErrDeadlineExceeded
		}
		start := time.Now()
		s, err := m.read(t.Context(), "10.0.0.1")
		if err != nil || time.Since(start) >= opts.interval {
			t.Fatal(err, time.Since(start))
		}
		for port := 1; port <= 65535; port++ {
			if seenTCP[port].Load() != 1 || seenUDP[port].Load() != 1 {
				t.Fatalf("puerto %d TCP=%d UDP=%d", port, seenTCP[port].Load(), seenUDP[port].Load())
			}
		}
		if got := m.summary(s.TCP); got != "1,10000,65535" {
			t.Fatal(got)
		}
		if m.summary(s.UDP) != "" || len(s.UDP.Unconfirmed) != 65535 {
			t.Fatal("UDP sin respuesta debe quedar sin confirmar")
		}
	})
}

func TestTCPResponses(t *testing.T) {
	m := newNetworkMonitor([]string{"22", "80", "443"})
	m.dial = func(ctx context.Context, network, address string) (net.Conn, error) {
		if network != "tcp" {
			t.Error(network)
		}
		switch address {
		case "[2001:db8::1]:22":
			conn, peer := net.Pipe()
			peer.Close()
			return conn, nil
		case "[2001:db8::1]:80":
			return nil, &net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}
		case "[2001:db8::1]:443":
			return nil, os.ErrDeadlineExceeded
		default:
			t.Error(address)
			return nil, nil
		}
	}
	s, err := m.read(t.Context(), "2001:db8::1")
	if err != nil || len(s.TCP.Known) != 2 || !s.TCP.Known["22"] || s.TCP.Known["80"] ||
		!slices.Equal(s.TCP.Unconfirmed, []string{"443"}) {
		t.Fatal(s.TCP, err)
	}
	if summary := m.summary(s.TCP); summary != "22" {
		t.Fatal(summary)
	}
	m.ports = []string{"443"}
	if _, err := m.read(t.Context(), "2001:db8::1"); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := m.read(ctx, "2001:db8::1"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestNetworkDisplay(t *testing.T) {
	plain := colors(false).networkLine("192.0.2.1", "22,443", "")
	colored := colors(true).networkLine("192.0.2.1", "22,443", "")
	if plain != "192.0.2.1 · TCP abiertos · 22,443" || !strings.Contains(colored, "\x1b[32m22,443\x1b[0m") {
		t.Fatal(plain, colored)
	}
	if both := colors(false).networkLine("10.0.0.1", "53,443", "53"); both != "10.0.0.1 · TCP abiertos · 53,443 · UDP abiertos · 53" {
		t.Fatal(both)
	}
	if udp := colors(false).networkLine("10.0.0.1", "", "53"); udp != "10.0.0.1 · UDP abiertos · 53" {
		t.Fatal(udp)
	}
	if empty := colors(false).networkLine("192.0.2.1", "", ""); !strings.Contains(empty, "ninguno confirmado") {
		t.Fatal(empty)
	}
	t.Setenv("NO_COLOR", "1")
	if useColor(os.Stdout) {
		t.Fatal("NO_COLOR ignorado")
	}
}

func TestTCPHistory(t *testing.T) {
	h := history{}
	record := func(s sample, err error) string {
		return h.update(observation{host: "192.0.2.1", at: time.Now(), data: s, err: err})
	}
	inventory := sample{Boot: bootA, Start: 1, End: 2, Ports: map[string]bool{"UDP 0.0.0.0:53": true}}
	record(inventory, nil)
	ports := sample{TCP: &portSnapshot{Known: map[string]bool{"22": true, "80": false}}}
	out := record(ports, nil)
	if !strings.Contains(out, "TCP 192.0.2.1:22 INITIAL") || strings.Contains(out, "uptime") ||
		strings.Contains(out, "REBOOT") || strings.Contains(out, "CLOSED") || h.Boot != "" {
		t.Fatal(out)
	}
	if out = record(ports, nil); out != "" {
		t.Fatal(out)
	}
	partial := sample{TCP: &portSnapshot{Known: map[string]bool{"80": true}, Unconfirmed: []string{"22"}}}
	out = record(partial, nil)
	if strings.Contains(out, "CLOSED") || !strings.Contains(out, ":80 OPENED") || !h.TCP.Known["22"] || partial.TCP.Known["22"] {
		t.Fatal(out)
	}
	if out = record(sample{}, os.ErrDeadlineExceeded); !strings.Contains(out, "HOST ERROR") || !h.TCP.Known["22"] {
		t.Fatal(out)
	}
	out = record(sample{TCP: &portSnapshot{Known: map[string]bool{"22": false}}}, nil)
	if !strings.Contains(out, "RECOVERED") || !strings.Contains(out, ":22 CLOSED") || strings.Contains(out, ":80 CLOSED") {
		t.Fatal(out)
	}
	if out = record(inventory, nil); !strings.Contains(out, "BASELINE") || strings.Contains(out, "REBOOT") || h.TCP != nil {
		t.Fatal(out)
	}
}

func TestTCPFileLoopback(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if errors.Is(err, syscall.EPERM) {
		t.Skip("se requiere acceso a loopback")
	}
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	dir := t.TempDir()
	input := filepath.Join(dir, "ips-lab")
	if err := os.WriteFile(input, []byte("salida de prueba\nip=127.0.0.1:443, 127.0.0.1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	const previous = `{"127.0.0.1":{"boot_id":"","opening_windows":null,"error":"knownhosts: key mismatch","error_since_utc":"2026-12-20T21:11:19Z"}}`
	if err := os.WriteFile(input+"_scan.json", []byte(previous), 0600); err != nil {
		t.Fatal(err)
	}
	_, port, _ := net.SplitHostPort(listener.Addr().String())
	// Reservar otro puerto sin escuchar para que la conexión sea rechazada.
	other, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, refused, _ := net.SplitHostPort(other.Addr().String())
	other.Close()
	o, err := parseArgs([]string{input, "-o", "-d", dir, "-p", port + "," + refused})
	if err != nil {
		t.Fatal(err)
	}
	out, err := os.CreateTemp(dir, "stdout")
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	original := os.Stdout
	os.Stdout = out
	defer func() { os.Stdout = original }()
	for i := range 3 {
		if i == 2 {
			listener.Close()
		}
		if err := run(t.Context(), o); err != nil {
			t.Fatal(err)
		}
	}
	display, err := os.ReadFile(out.Name())
	want := strings.Repeat("127.0.0.1 · TCP abiertos · "+port+"\n", 2) + "127.0.0.1 · abiertos · ninguno confirmado\n"
	if err != nil || string(display) != want {
		t.Fatalf("salida inesperada: %q %v", display, err)
	}
	b, err := os.ReadFile(input + "_scan.log")
	log := string(b)
	if err != nil || strings.Count(log, ":"+port+" INITIAL") != 1 || strings.Count(log, ":"+port+" CLOSED") != 1 ||
		strings.Contains(log, "uptime") || strings.Contains(log, "ERROR") {
		t.Fatal(log, err)
	}
}
