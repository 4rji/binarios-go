package main

import (
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"time"

	"golang.org/x/sys/unix"
)

const (
	statusPeriod = 30 * time.Second
	detailPeriod = 10 * time.Second
	stallAfter   = 5 * time.Second
)

// El mismo bucle que actualiza el historial lee los contadores. Solo entran
// rondas iniciadas en esta ejecución, aunque el JSON tenga parciales anteriores.
type scanDisplay struct {
	out      io.Writer
	color    palette
	hosts    int
	interval time.Duration
	active   map[string]*scanProgress
	ticks    <-chan time.Time
	input    *os.File
	next     time.Time
	verbose  bool
}

func (d *scanDisplay) start(in *os.File, out io.Writer, c palette, hosts int, interval time.Duration) func() {
	d.out, d.color, d.hosts, d.interval = out, c, hosts, interval
	d.active = make(map[string]*scanProgress)
	poll := time.Second
	restore := enableStatusKeys(int(in.Fd()))
	fmt.Fprintf(out, "Estado cada %s", statusPeriod)
	if restore != nil {
		d.input = in
		poll = 100 * time.Millisecond
		fmt.Fprintf(out, " · [espacio] resumen · [d] detalle por IP · [v] detalle cada %s", detailPeriod)
	}
	fmt.Fprintln(out)
	ticker := time.NewTicker(poll)
	d.ticks = ticker.C
	return func() {
		ticker.Stop()
		if restore != nil {
			restore()
		}
	}
}

func (d *scanDisplay) period() time.Duration {
	if d.verbose {
		return detailPeriod
	}
	return statusPeriod
}

func (d *scanDisplay) begin(host string, p *scanProgress) {
	d.active[host] = p
	if d.next.IsZero() {
		d.next = p.Started.Add(d.period())
	}
}

func (d *scanDisplay) refresh(now time.Time) {
	var keys [32]byte
	n := 0
	if d.input != nil {
		n, _ = unix.Read(int(d.input.Fd()), keys[:])
	}
	d.update(now, keys[:max(0, n)])
}

func (d *scanDisplay) update(now time.Time, keys []byte) {
	show := !d.next.IsZero() && !now.Before(d.next)
	detail := d.verbose
	for _, key := range keys {
		switch key {
		case ' ':
			show, detail = true, false
		case '\r', '\n':
			show = true
		case 'd', 'D':
			show, detail = true, true
		case 'v', 'V':
			d.verbose = !d.verbose
			show, detail = true, d.verbose
			if d.verbose {
				fmt.Fprintf(d.out, "Detalle automático activado cada %s\n", detailPeriod)
			} else {
				fmt.Fprintln(d.out, "Detalle automático desactivado")
			}
		}
	}
	if !show {
		return
	}
	d.printStatus(now, detail)
}

func (d *scanDisplay) printStatus(now time.Time, detail bool) {
	fmt.Fprintf(d.out, "%s UTC · ", now.UTC().Format("15:04:05"))
	if len(d.active) == 0 {
		fmt.Fprintf(d.out, "En espera entre rondas · intervalo %s\n", d.interval)
		d.next = time.Time{}
		return
	}
	d.next = now.Add(d.period())
	done, total := 0, 0
	var longest time.Duration
	var stalled string
	for host, p := range d.active {
		done += p.Checked
		total += p.Total
		if age := now.Sub(p.Updated); age > longest {
			longest, stalled = age, host
		}
	}
	c := d.color
	fmt.Fprintf(d.out, "Escaneando · %d/%d equipos activos · %d/%d (%s%.1f%%%s)",
		len(d.active), d.hosts, done, total, c.cyan, 100*float64(done)/float64(total), c.reset)
	if longest >= stallAfter {
		fmt.Fprintf(d.out, " · %s%s sin avance desde hace %s%s", c.yellow, stalled, longest.Truncate(time.Second), c.reset)
	}
	fmt.Fprintln(d.out)
	if !detail {
		return
	}
	for _, host := range slices.Sorted(maps.Keys(d.active)) {
		p := d.active[host]
		elapsed := now.Sub(p.Started)
		fmt.Fprintf(d.out, "  %s%s%s · %d/%d (%.1f%%) · lleva %s", c.cyan, host, c.reset,
			p.Checked, p.Total, 100*float64(p.Checked)/float64(p.Total), elapsed.Truncate(time.Second))
		if age := now.Sub(p.Updated); age >= stallAfter {
			fmt.Fprintf(d.out, " · sin avance desde hace %s", age.Truncate(time.Second))
		} else if p.Checked > 0 && elapsed >= time.Second {
			left := float64(elapsed) * float64(p.Total-p.Checked) / float64(p.Checked)
			fmt.Fprintf(d.out, " · restante ~%s", time.Duration(left).Round(time.Second))
		}
		fmt.Fprintln(d.out)
	}
}

// Conservar ISIG y el procesamiento de salida para que Ctrl+C y los saltos
// de línea sigan funcionando. VMIN y VTIME en cero evitan bloquear al escritor.
func enableStatusKeys(fd int) func() {
	state, err := unix.IoctlGetTermios(fd, getTermios)
	if err != nil {
		return nil
	}
	if group, err := unix.IoctlGetInt(fd, unix.TIOCGPGRP); err == nil {
		if mine, err := unix.Getpgid(0); err != nil || group != mine {
			return nil
		}
	}
	mode := *state
	mode.Lflag &^= unix.ICANON | unix.ECHO | unix.ECHONL
	mode.Cc[unix.VMIN], mode.Cc[unix.VTIME] = 0, 0
	if unix.IoctlSetTermios(fd, setTermios, &mode) != nil {
		return nil
	}
	return func() { unix.IoctlSetTermios(fd, setTermios, state) }
}
