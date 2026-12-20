//go:build linux

package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

// Solo acepta sesiones del propio test y el comando fijo de lectura.
func serveInventory(conn net.Conn, cfg *ssh.ServerConfig) error {
	defer conn.Close()
	server, channels, requests, err := ssh.NewServerConn(conn, cfg)
	if err != nil {
		return err
	}
	defer server.Close()
	go ssh.DiscardRequests(requests)
	for incoming := range channels {
		if incoming.ChannelType() != "session" {
			return errors.New("canal inesperado")
		}
		ch, requests, err := incoming.Accept()
		if err != nil {
			return err
		}
		req := <-requests
		var cmd struct{ Command string }
		if req == nil || req.Type != "exec" || ssh.Unmarshal(req.Payload, &cmd) != nil || cmd.Command != inventoryCommand {
			return errors.New("comando inesperado")
		}
		if err = req.Reply(true, nil); err != nil {
			return err
		}
		out, err := exec.Command("/bin/sh", "-c", inventoryCommand).Output()
		if err != nil {
			return err
		}
		if _, err = ch.Write(out); err != nil {
			return err
		}
		if _, err = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{0})); err != nil {
			return err
		}
		ch.Close()
	}
	return nil
}

func TestSSHPasswordLoopback(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if errors.Is(err, syscall.EPERM) {
		t.Skip("se requiere acceso a loopback")
	}
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	const secret = "temporary test password"
	server := &ssh.ServerConfig{PasswordCallback: func(c ssh.ConnMetadata, pw []byte) (*ssh.Permissions, error) {
		if c.User() != "test" || string(pw) != secret {
			return nil, errors.New("credencial inválida")
		}
		return nil, nil
	}}
	server.AddHostKey(signer)
	dir := t.TempDir()
	opts := sshOptions{user: "test", askPassword: true, knownHosts: filepath.Join(dir, "known_hosts"), port: listener.Addr().(*net.TCPAddr).Port}
	entry := knownhosts.Line([]string{listener.Addr().String()}, signer.PublicKey())
	if err := os.WriteFile(opts.knownHosts, []byte(entry+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SSH_AUTH_SOCK", filepath.Join(dir, "missing-agent"))
	client, cleanup, err := opts.configure()
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	for _, valid := range []bool{true, false} {
		done := make(chan error, 1)
		go func() {
			c, err := listener.Accept()
			if err == nil {
				err = serveInventory(c, server)
			}
			done <- err
		}()
		r := newRemote("127.0.0.1", opts.port, client)
		r.password = []byte(secret)
		if !valid {
			r.password = []byte("rejected test password")
		}
		s, err := r.read(ctx)
		r.close()
		if valid && (err != nil || s.Boot == "") {
			t.Fatalf("no se recibió inventario: %v", err)
		}
		if !valid && (!errors.Is(err, errPasswordAuth) || strings.Contains(err.Error(), string(r.password))) {
			t.Fatal("el error de autenticación no es seguro")
		}
		select {
		case err := <-done:
			if (err == nil) != valid {
				t.Fatal("resultado inesperado del servidor", err)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
}

func TestStopAfterPasswordFailure(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	events := make(chan observation, 2)
	watch(ctx, "test", options{interval: time.Millisecond}, func() (sample, error) {
		return sample{}, fmt.Errorf("test: %w", errPasswordAuth)
	}, events)
	if len(events) != 1 || ctx.Err() != nil {
		t.Fatal("se reintentó una contraseña rechazada")
	}
}

func TestSSHLoopback(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if errors.Is(err, syscall.EPERM) {
		t.Skip("se requiere acceso a loopback")
	}
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	tcp := "TCP " + listener.Addr().String()
	dir := t.TempDir()
	opts := sshOptions{user: "test", identity: filepath.Join(dir, "key"), knownHosts: filepath.Join(dir, "known_hosts"), port: listener.Addr().(*net.TCPAddr).Port}
	_, serverKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(serverKey)
	if err != nil {
		t.Fatal(err)
	}
	entry := knownhosts.Line([]string{listener.Addr().String()}, signer.PublicKey())
	if err = os.WriteFile(opts.knownHosts, []byte(entry+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	userKey, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := ssh.MarshalPrivateKey(private, "temporary test key")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(opts.identity, pem.EncodeToMemory(encoded), 0600); err != nil {
		t.Fatal(err)
	}
	authorized, err := ssh.NewPublicKey(userKey)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &ssh.ServerConfig{PublicKeyCallback: func(c ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
		if c.User() != "test" || !bytes.Equal(key.Marshal(), authorized.Marshal()) {
			return nil, fmt.Errorf("clave inesperada")
		}
		return nil, nil
	}}
	cfg.AddHostKey(signer)
	client, cleanup, err := opts.configure()
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	if err = client.HostKeyCallback(listener.Addr().String(), listener.Addr(), authorized); err == nil {
		t.Fatal("aceptó una clave de servidor distinta")
	}
	done := make(chan error, 1)
	go func() {
		c, err := listener.Accept()
		if err == nil {
			err = serveInventory(c, cfg)
		}
		done <- err
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	r := newRemote("127.0.0.1", opts.port, client)
	defer r.close()
	udp, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer udp.Close()
	name := "UDP " + udp.LocalAddr().String()
	for _, open := range []bool{true, false} {
		if !open {
			udp.Close()
		}
		a, err := localSample()
		if err != nil {
			t.Fatal(err)
		}
		b, err := r.read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if a.Boot != b.Boot || !a.Ports[tcp] || !b.Ports[tcp] || a.Ports[name] != open || b.Ports[name] != open {
			t.Fatal("los inventarios locales y remotos no reflejan los sockets de prueba")
		}
	}
	r.close()
	select {
	case err = <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	listener.Close()
	s, err := localSample()
	if err != nil || s.Ports[tcp] {
		t.Fatalf("el TCP de prueba sigue abierto: %v", err)
	}
}
