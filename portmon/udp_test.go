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

func TestUDPScope(t *testing.T) {
	for host, want := range map[string]bool{
		"10.0.0.1": true, "172.16.1.2": true, "192.168.1.1": true, "fd00::1": true,
		"127.0.0.1": true, "::1": true, "192.0.2.1": false, "2001:db8::1": false,
	} {
		if monitorUDP(host) != want {
			t.Error(host)
		}
	}
}

func TestUDPLoopback(t *testing.T) {
	server, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if errors.Is(err, syscall.EPERM) {
		t.Skip("se requiere acceso a loopback")
	}
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	host, port, err := net.SplitHostPort(server.LocalAddr().String())
	if err != nil {
		t.Fatal(err)
	}
	m := newNetworkMonitor([]string{port})
	dial := m.dial
	m.dial = func(ctx context.Context, network, address string) (net.Conn, error) {
		// Una respuesta UDP basta incluso cuando TCP no contesta.
		if network == "tcp" {
			return nil, os.ErrDeadlineExceeded
		}
		return dial(ctx, network, address)
	}
	for _, mode := range []string{"response", "empty", "silent", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
			defer cancel()
			done := make(chan observation, 1)
			go func() {
				s, err := m.read(ctx, host)
				done <- observation{data: s, err: err}
			}()
			if err := server.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
				t.Fatal(err)
			}
			var buf [64]byte
			n, peer, err := server.ReadFrom(buf[:])
			if err != nil || n != 0 || peer == nil {
				t.Fatalf("se esperaba un datagrama vacío: n=%d peer=%v err=%v", n, peer, err)
			}
			switch mode {
			case "response":
				_, err = server.WriteTo([]byte("ok"), peer)
			case "empty":
				_, err = server.WriteTo([]byte{}, peer)
			case "cancel":
				cancel()
			}
			if err != nil {
				t.Fatal(err)
			}
			o := <-done
			switch mode {
			case "cancel":
				if !errors.Is(o.err, context.Canceled) {
					t.Fatal(o.err)
				}
			case "silent":
				if o.err == nil || o.data.UDP != nil {
					t.Fatalf("el silencio no es una respuesta: %+v", o)
				}
			default:
				if o.err != nil || m.summary(o.data.UDP) != port || m.summary(o.data.TCP) != "" {
					t.Fatalf("resultado inesperado: %+v", o)
				}
			}
		})
	}
}

func TestUDPHistoryAndResume(t *testing.T) {
	const host = "10.0.0.1"
	const previous = `{"10.0.0.1":{"tcp":{"last_known_open":{"53":true}}}}`
	base := filepath.Join(t.TempDir(), "lab_scan")
	if err := os.WriteFile(base+".json", []byte(previous), 0600); err != nil {
		t.Fatal(err)
	}
	record := func(tcp bool, udp *portSnapshot) (string, *history) {
		t.Helper()
		db, err := openStore(base)
		if err != nil {
			t.Fatal(err)
		}
		defer db.log.Close()
		s := sample{TCP: &portSnapshot{Known: map[string]bool{"53": tcp}}, UDP: udp}
		lines, err := db.record(observation{host: host, at: time.Now(), data: s})
		if err != nil {
			t.Fatal(err)
		}
		return lines, db.hosts[host]
	}
	up := &portSnapshot{Known: map[string]bool{"53": true}}
	lines, _ := record(true, up)
	if !strings.Contains(lines, "UDP 10.0.0.1:53 INITIAL") || strings.Contains(lines, "TCP") || strings.Contains(lines, "BASELINE") {
		t.Fatal(lines)
	}
	silent := &portSnapshot{Known: map[string]bool{}, Unconfirmed: []string{"53"}}
	lines, h := record(false, silent)
	if !strings.Contains(lines, "TCP 10.0.0.1:53 CLOSED") || strings.Contains(lines, "UDP") ||
		!h.UDP.Known["53"] || !slices.Equal(h.UDP.Unconfirmed, []string{"53"}) || silent.Known["53"] {
		t.Fatal(lines, h)
	}
	if lines, _ = record(false, up); lines != "" {
		t.Fatal(lines)
	}
	lines, _ = record(false, &portSnapshot{Known: map[string]bool{"53": false}})
	if !strings.Contains(lines, "UDP 10.0.0.1:53 CLOSED") || strings.Contains(lines, "TCP") {
		t.Fatal(lines)
	}
}

func TestUDPAndTCPOnSamePort(t *testing.T) {
	tcp, err := net.Listen("tcp4", "127.0.0.1:0")
	if errors.Is(err, syscall.EPERM) {
		t.Skip("se requiere acceso a loopback")
	}
	if err != nil {
		t.Fatal(err)
	}
	defer tcp.Close()
	addr := tcp.Addr().String()
	udp, err := net.ListenPacket("udp4", addr)
	if errors.Is(err, syscall.EADDRINUSE) {
		t.Skip("el puerto TCP asignado ya está ocupado en UDP")
	}
	if err != nil {
		t.Fatal(err)
	}
	defer udp.Close()
	host, port, _ := net.SplitHostPort(addr)
	opts, err := parseArgs([]string{host, "-p", port, "-o", "-d", t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if err := udp.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		var b [1]byte
		_, peer, err := udp.ReadFrom(b[:])
		if err == nil {
			_, err = udp.WriteTo([]byte("ok"), peer)
		}
		done <- err
	}()
	if err := run(t.Context(), opts); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	log, err := os.ReadFile(filepath.Join(opts.dir, host+"_scan.log"))
	if err != nil || !strings.Contains(string(log), "TCP "+addr+" INITIAL") || !strings.Contains(string(log), "UDP "+addr+" INITIAL") {
		t.Fatal(string(log), err)
	}
}
