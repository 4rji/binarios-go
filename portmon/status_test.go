package main

import (
	"os"
	"strings"
	"testing"
	"time"
)

func TestStatusDuringNetworkChecks(t *testing.T) {
	var out strings.Builder
	d := scanDisplay{out: &out, hosts: 3, interval: 30 * time.Minute, active: make(map[string]*scanProgress)}
	start := time.Date(2026, 12, 20, 23, 0, 0, 0, time.UTC)
	var h history
	h.update(observation{at: start, step: &checkUpdate{total: 4}})
	d.begin("10.0.0.2", h.Partial)
	p := &scanProgress{Started: start, Updated: start, Total: 2}
	d.begin("192.0.2.1", p)
	snapshot := func(after time.Duration, keys string) string {
		out.Reset()
		d.update(start.Add(after), []byte(keys))
		return out.String()
	}

	if got := snapshot(29*time.Second, "x"); got != "" {
		t.Fatal(got)
	}
	// Un resultado sin confirmar cuenta incluso si el log sigue en silencio.
	p.Checked, p.Updated = 2, start.Add(30*time.Second)
	h.update(observation{at: p.Updated, step: &checkUpdate{protocol: "UDP", port: "53", state: unknown}})
	got := snapshot(30*time.Second, "")
	if !strings.Contains(got, "23:00:30 UTC · Escaneando · 2/3 equipos activos · 3/6 (50.0%)") ||
		strings.Contains(got, "10.0.0.2") {
		t.Fatal(got)
	}
	delete(d.active, "192.0.2.1")
	got = snapshot(31*time.Second, "d")
	if !strings.Contains(got, "10.0.0.2 · 1/4 (25.0%) · lleva 31s · restante ~1m33s") ||
		strings.Contains(got, "192.0.2.1") || d.verbose {
		t.Fatal(got)
	}
	if got = snapshot(32*time.Second, " "); !strings.Contains(got, "1/4 (25.0%)") || strings.Contains(got, "lleva") {
		t.Fatal(got)
	}
	if got = snapshot(35*time.Second, "d"); !strings.Contains(got, "sin avance desde hace 5s") || strings.Contains(got, "restante") {
		t.Fatal(got)
	}
}

func TestStatusToggleAndWait(t *testing.T) {
	var out strings.Builder
	d := scanDisplay{out: &out, hosts: 1, interval: 30 * time.Minute, active: make(map[string]*scanProgress)}
	start := time.Now()
	p := &scanProgress{Started: start, Updated: start, Total: 100}
	d.begin("192.0.2.1", p)
	d.update(start, []byte("v"))
	if !d.verbose || !strings.Contains(out.String(), "0/100 (0.0%)") || strings.Contains(out.String(), "restante") {
		t.Fatal(out.String())
	}
	out.Reset()
	d.update(start.Add(9*time.Second), nil)
	if out.Len() != 0 {
		t.Fatal(out.String())
	}
	p.Checked, p.Updated = 20, start.Add(10*time.Second)
	d.update(p.Updated, nil)
	if !strings.Contains(out.String(), "192.0.2.1 · 20/100") {
		t.Fatal(out.String())
	}
	d.update(p.Updated, []byte("v"))
	if d.verbose || !strings.Contains(out.String(), "desactivado") {
		t.Fatal(out.String())
	}
	out.Reset()
	delete(d.active, "192.0.2.1")
	d.update(start.Add(20*time.Second), nil)
	if out.Len() != 0 {
		t.Fatal(out.String())
	}
	d.update(start.Add(40*time.Second), nil)
	d.update(start.Add(70*time.Second), nil)
	if strings.Count(out.String(), "En espera") != 1 || strings.Contains(out.String(), "Escaneando") {
		t.Fatal(out.String())
	}
	out.Reset()
	p = &scanProgress{Started: start.Add(time.Minute * 30), Total: 100}
	d.begin("192.0.2.1", p)
	p.Checked, p.Updated = 75, p.Started.Add(30*time.Second)
	d.update(p.Updated, nil)
	if !strings.Contains(out.String(), "75/100 (75.0%)") {
		t.Fatal(out.String())
	}
}

func TestStatusLeavesPipedInputAlone(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if _, err = w.WriteString("v"); err != nil {
		t.Fatal(err)
	}
	w.Close()
	var out strings.Builder
	var d scanDisplay
	stop := d.start(r, &out, colors(false), 1, time.Minute)
	defer stop()
	d.refresh(time.Now())
	var key [1]byte
	if _, err = r.Read(key[:]); err != nil || key[0] != 'v' || strings.Contains(out.String(), "[v]") {
		t.Fatal(out.String(), err)
	}
}
