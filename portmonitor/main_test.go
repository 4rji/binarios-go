package main

import (
	"context"
	"net"
	"reflect"
	"testing"
	"time"
)

func TestParsePorts(t *testing.T) {
	got, err := parsePorts([]string{"22", "80,443", "8000-8002", "22"})
	want := []int{22, 80, 443, 8000, 8001, 8002}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, %v; want %v", got, err, want)
	}
	for _, bad := range []string{"0", "65536", "abc", "22-", "-22", "90-80", "1,,2", "+80"} {
		if _, err := parsePorts([]string{bad}); err == nil {
			t.Errorf("parsePorts(%q) accepted an invalid port", bad)
		}
	}
}

func TestSplitArgs(t *testing.T) {
	flags, rest := splitArgs([]string{"host", "-i", "3", "22", "-once", "80"}, map[string]bool{"i": true})
	if !reflect.DeepEqual(flags, []string{"-i", "3", "-once"}) || !reflect.DeepEqual(rest, []string{"host", "22", "80"}) {
		t.Fatalf("flags %v, rest %v", flags, rest)
	}
}

func TestPacer(t *testing.T) {
	var p pacer
	now := time.Now()
	for i := 0; i < udpBurst; i++ {
		if d := p.reserve(now); d != 0 {
			t.Fatalf("probe %d inside the burst waits %s", i, d)
		}
	}
	if d := p.reserve(now); d != udpRefill {
		t.Fatalf("first probe past the burst waits %s, want %s", d, udpRefill)
	}
	if d := p.reserve(now.Add(time.Minute)); d != 0 {
		t.Fatalf("after a long pause the probe waits %s", d)
	}
}

// freePort returns a loopback port with nothing listening on it.
func freePort(t *testing.T, network string) int {
	t.Helper()
	if network == "tcp" {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer l.Close()
		return l.Addr().(*net.TCPAddr).Port
	}
	c, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	return c.LocalAddr().(*net.UDPAddr).Port
}

func TestTCPStates(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	ctx := context.Background()

	if r := checkTCP(ctx, "127.0.0.1", l.Addr().(*net.TCPAddr).Port, time.Second); r.state != stOpen {
		t.Errorf("listening port: %+v, want OPEN", r)
	}
	if r := checkTCP(ctx, "127.0.0.1", freePort(t, "tcp"), time.Second); r.state != stClosed {
		t.Errorf("free port: %+v, want CLOSED", r)
	}
}

func TestUDPStates(t *testing.T) {
	ctx := context.Background()

	echo, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer echo.Close()
	go func() {
		buf := make([]byte, 2048)
		for {
			n, addr, err := echo.ReadFrom(buf)
			if err != nil {
				return
			}
			echo.WriteTo(buf[:n], addr)
		}
	}()
	if r := checkUDP(ctx, "127.0.0.1", echo.LocalAddr().(*net.UDPAddr).Port, time.Second); r.state != stOpen {
		t.Errorf("port that replies: %+v, want OPEN", r)
	}

	quiet, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer quiet.Close()
	if r := checkUDP(ctx, "127.0.0.1", quiet.LocalAddr().(*net.UDPAddr).Port, 400*time.Millisecond); r.state != stOpenFiltered {
		t.Errorf("port that stays quiet: %+v, want OPEN|FILTERED", r)
	}

	if r := checkUDP(ctx, "127.0.0.1", freePort(t, "udp"), time.Second); r.state != stClosed {
		t.Errorf("free port: %+v, want CLOSED", r)
	}
}
