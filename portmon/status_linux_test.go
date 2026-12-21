package main

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestStatusKeysWithoutEnter(t *testing.T) {
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Skip("se requiere una pseudoterminal", err)
	}
	defer master.Close()
	fd := int(master.Fd())
	if err := unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0); err != nil {
		t.Fatal(err)
	}
	id, err := unix.IoctlGetInt(fd, unix.TIOCGPTN)
	if err != nil {
		t.Fatal(err)
	}
	tty, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", id), os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer tty.Close()
	state := func() unix.Termios {
		t.Helper()
		s, err := unix.IoctlGetTermios(int(tty.Fd()), unix.TCGETS)
		if err != nil {
			t.Fatal(err)
		}
		return *s
	}
	before := state()
	var out strings.Builder
	var d scanDisplay
	stop := d.start(tty, &out, colors(false), 1, time.Minute)
	if flags := state().Lflag; flags&(unix.ICANON|unix.ECHO) != 0 || flags&unix.ISIG == 0 {
		t.Fatalf("modo de terminal inesperado: %x", flags)
	}
	now := time.Now()
	d.begin("192.0.2.1", &scanProgress{Started: now, Updated: now, Total: 10})
	if _, err := master.WriteString("d"); err != nil {
		t.Fatal(err)
	}
	ready := []unix.PollFd{{Fd: int32(tty.Fd()), Events: unix.POLLIN}}
	if n, err := unix.Poll(ready, 1000); err != nil || n != 1 {
		t.Fatal("la tecla no llegó sin Enter", err)
	}
	d.refresh(now)
	stop()
	if !strings.Contains(out.String(), "192.0.2.1 · 0/10") || state() != before {
		t.Fatal("faltó el detalle o no se restauró la terminal", out.String())
	}
}
