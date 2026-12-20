package main

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func savedHost(t *testing.T, base, host string) *history {
	t.Helper()
	b, err := os.ReadFile(base + ".json")
	if err != nil {
		t.Fatal(err)
	}
	var data map[string]*history
	if err := json.Unmarshal(b, &data); err != nil || !data[host].valid() {
		t.Fatalf("estado guardado inválido para %s: %s (%v)", host, b, err)
	}
	return data[host]
}

func TestProgressKeepsLastCompleteScan(t *testing.T) {
	const host = "10.0.0.1"
	base := filepath.Join(t.TempDir(), "ips-lab_scan")
	db, err := openStore(base)
	if err != nil {
		t.Fatal(err)
	}
	defer db.log.Close()
	last := time.Date(2026, 12, 20, 15, 0, 0, 0, time.UTC)
	previous := sample{
		TCP: &portSnapshot{Known: map[string]bool{"22": true, "80": false, "443": true}},
		UDP: &portSnapshot{Known: map[string]bool{"22": true, "53": true}},
	}
	if _, err := db.record(observation{host: host, at: last, data: previous}); err != nil {
		t.Fatal(err)
	}
	record := func(step checkUpdate) string {
		t.Helper()
		lines, err := db.record(observation{host: host, at: time.Now().UTC(), step: &step})
		if err != nil {
			t.Fatal(err)
		}
		return lines
	}
	record(checkUpdate{total: 8})
	if h := savedHost(t, base, host); h.Partial == nil || h.Partial.Total != 8 || !h.LastOK.Equal(last) {
		t.Fatal(h)
	}
	db.saved = time.Now().Add(-time.Minute)
	if out := record(checkUpdate{protocol: "UDP", port: "53", state: unknown}); out != "" {
		t.Fatal(out)
	}
	if h := savedHost(t, base, host); h.Partial == nil || h.Partial.Checked != 1 || !h.UDP.Known["53"] {
		t.Fatal("no se guardó el avance en un intervalo sin eventos", h)
	}
	if out := record(checkUpdate{protocol: "TCP", port: "22", state: closed}); !strings.Contains(out, "TCP "+host+":22 CLOSED") {
		t.Fatal(out)
	}
	if out := record(checkUpdate{protocol: "TCP", port: "80", state: open}); !strings.Contains(out, "TCP "+host+":80 OPENED") {
		t.Fatal(out)
	}
	h := savedHost(t, base, host)
	if !h.LastOK.Equal(last) || h.Partial == nil || h.Partial.Checked != 3 || h.TCP.Known["22"] ||
		!h.TCP.Known["80"] || !h.TCP.Known["443"] || !h.UDP.Known["22"] || !h.UDP.Known["53"] {
		t.Fatal("la ronda parcial perdió resultados o marcó cierres falsos", h)
	}
}

func TestInterruptBeforeFirstRound(t *testing.T) {
	const host = "127.0.0.1"
	tcp, err := net.Listen("tcp4", host+":0")
	if errors.Is(err, syscall.EPERM) {
		t.Skip("se requiere acceso a loopback")
	}
	if err != nil {
		t.Fatal(err)
	}
	defer tcp.Close()
	// El puerto TCP responde mientras el socket UDP espera en silencio.
	addr := tcp.Addr().String()
	udp, err := net.ListenPacket("udp4", addr)
	if errors.Is(err, syscall.EADDRINUSE) {
		t.Skip("el puerto ya está ocupado en UDP")
	}
	if err != nil {
		t.Fatal(err)
	}
	defer udp.Close()
	dir := t.TempDir()
	list := filepath.Join(dir, "ips-lab")
	base := list + "_scan"
	if err := os.WriteFile(list, []byte(host+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(base+".json", []byte("{}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	_, port, _ := net.SplitHostPort(addr)
	o, err := parseArgs([]string{list, "-p", port, "-d", dir})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- run(ctx, o) }()
	initial := "TCP " + addr + " INITIAL"
	for {
		log, _ := os.ReadFile(base + ".log")
		data, _ := os.ReadFile(base + ".json")
		if strings.Contains(string(log), initial) && strings.Contains(string(data), `"`+port+`": true`) {
			break
		}
		select {
		case err := <-done:
			t.Fatal("terminó sin guardar el puerto", err)
		case <-time.After(5 * time.Millisecond):
		}
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	h := savedHost(t, base, host)
	if h.Partial == nil || !h.LastOK.IsZero() || !h.TCP.Known[port] {
		t.Fatal("se perdió el puerto al interrumpir la primera ronda", h)
	}
	udp.Close()
	o.once = true
	if err := run(t.Context(), o); err != nil {
		t.Fatal(err)
	}
	h = savedHost(t, base, host)
	if h.Partial != nil || h.LastOK.IsZero() || !h.TCP.Known[port] {
		t.Fatal("no se actualizó el estado al completar la ronda", h)
	}
	b, err := os.ReadFile(base + ".log")
	if err != nil || strings.Count(string(b), initial) != 1 ||
		strings.Contains(string(b), "CLOSED") || strings.Contains(string(b), "ERROR") {
		t.Fatal(string(b), err)
	}
}
