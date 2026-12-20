package main

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestTCPByDefault(t *testing.T) {
	for _, input := range []string{"192.0.2.1", "ips-lab -o", "-t 10 ips.txt", "local"} {
		o, err := parseArgs(strings.Fields(input))
		if err != nil || o.useSSH {
			t.Fatalf("%q: %+v %v", input, o, err)
		}
	}
	for _, input := range []string{"-u admin ips.txt", "ips.txt -i key", "-k hosts ips.txt", "ips.txt -p 22"} {
		o, err := parseArgs(strings.Fields(input))
		if err != nil || !o.useSSH {
			t.Fatalf("%q: %+v %v", input, o, err)
		}
	}
	o, err := parseArgs([]string{"-c", "22, 080,80,65535", "ips-lab", "-o"})
	if err != nil || o.useSSH || !slices.Equal(o.tcpPorts, []string{"22", "80", "65535"}) {
		t.Fatal(o, err)
	}
	for _, input := range []string{"ips.txt -c 0", "-c 65536 ips.txt", "ips.txt -c 1,,2", "ips.txt -c a", "-c 80 ips.txt -u admin", "-p 22 ips.txt -c 22"} {
		if _, err := parseArgs(strings.Fields(input)); err == nil {
			t.Errorf("aceptó %q", input)
		}
	}
}

func TestTCPResponses(t *testing.T) {
	m := newTCPMonitor([]string{"22", "80", "443"})
	m.dial = func(ctx context.Context, network, address string) (net.Conn, error) {
		if network != "tcp" {
			t.Fatal(network)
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
			t.Fatal(address)
			return nil, nil
		}
	}
	s, err := m.read(t.Context(), "2001:db8::1")
	if err != nil || len(s.TCP.Known) != 2 || !s.TCP.Known["22"] || s.TCP.Known["80"] ||
		!slices.Equal(s.TCP.Unconfirmed, []string{"443"}) {
		t.Fatal(s.TCP, err)
	}
	if summary := m.summary(s.TCP); !strings.Contains(summary, "22") || strings.Contains(summary, "80") || !strings.Contains(summary, "443") {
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

func TestTCPHistory(t *testing.T) {
	h := history{}
	record := func(s sample, err error) string {
		return h.update(observation{"192.0.2.1", time.Now(), s, err})
	}
	inventory := sample{Boot: bootA, Start: 1, End: 2, Ports: map[string]bool{"UDP 0.0.0.0:53": true}}
	record(inventory, nil)
	ports := sample{TCP: &tcpSnapshot{Known: map[string]bool{"22": true, "80": false}}}
	out := record(ports, nil)
	if !strings.Contains(out, "TCP 192.0.2.1:22 INITIAL") || strings.Contains(out, "uptime") ||
		strings.Contains(out, "REBOOT") || strings.Contains(out, "CLOSED") || h.Boot != "" {
		t.Fatal(out)
	}
	if out = record(ports, nil); out != "" {
		t.Fatal(out)
	}
	partial := sample{TCP: &tcpSnapshot{Known: map[string]bool{"80": true}, Unconfirmed: []string{"22"}}}
	out = record(partial, nil)
	if strings.Contains(out, "CLOSED") || !strings.Contains(out, ":80 OPENED") || !h.TCP.Known["22"] || partial.TCP.Known["22"] {
		t.Fatal(out)
	}
	if out = record(sample{}, os.ErrDeadlineExceeded); !strings.Contains(out, "HOST ERROR") || !h.TCP.Known["22"] {
		t.Fatal(out)
	}
	out = record(sample{TCP: &tcpSnapshot{Known: map[string]bool{"22": false}}}, nil)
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
	o, err := parseArgs([]string{input, "-o", "-d", dir, "-c", port})
	if err != nil {
		t.Fatal(err)
	}
	for i := range 3 {
		if i == 2 {
			listener.Close()
		}
		if err := run(t.Context(), o); err != nil {
			t.Fatal(err)
		}
	}
	b, err := os.ReadFile(input + "_scan.log")
	log := string(b)
	if err != nil || strings.Count(log, ":"+port+" INITIAL") != 1 || strings.Count(log, ":"+port+" CLOSED") != 1 ||
		strings.Contains(log, "uptime") || strings.Contains(log, "ERROR") {
		t.Fatal(log, err)
	}
}
