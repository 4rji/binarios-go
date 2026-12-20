package main

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/crypto/ssh"
)

//go:embed portmon.service
var service string

func localHosts() map[string]bool {
	hosts := map[string]bool{"local": true}
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if p, err := netip.ParsePrefix(a.String()); err == nil {
			hosts[p.Addr().Unmap().String()] = true
		}
	}
	return hosts
}

func watch(ctx context.Context, host string, o options, read func() (sample, error), updates chan<- observation) {
	timer := time.NewTicker(o.interval)
	defer timer.Stop()
	for {
		s, err := read()
		if ctx.Err() != nil {
			return
		}
		select {
		case updates <- observation{host, time.Now().UTC(), s, err}:
		case <-ctx.Done():
			return
		}
		if o.once || errors.Is(err, errPasswordAuth) {
			return
		}
		select {
		case <-timer.C:
		case <-ctx.Done():
			return
		}
	}
}

func run(ctx context.Context, o options) error {
	hosts, base, err := targets(o.target)
	if err != nil {
		return err
	}
	if o.list {
		for _, host := range hosts {
			fmt.Println(host)
		}
		return nil
	}
	local := localHosts()
	remotes := make(map[string]*remote)
	var cfg *ssh.ClientConfig
	var tcp *tcpMonitor
	for _, host := range hosts {
		ip, _ := netip.ParseAddr(host)
		if len(o.tcpPorts) > 0 && ip.IsValid() {
			// -c también permite comprobar una IP de la propia máquina.
			delete(local, host)
		} else if ip.IsLoopback() {
			local[host] = true
		}
		if local[host] {
			if runtime.GOOS != "linux" {
				return fmt.Errorf("el inventario local requiere Linux")
			}
			continue
		}
		if !o.useSSH {
			if tcp == nil {
				tcp = newTCPMonitor(o.tcpPorts)
			}
			continue
		}
		if cfg == nil {
			var cleanup func()
			cfg, cleanup, err = o.configure()
			if err != nil {
				return fmt.Errorf("configurar SSH: %w", err)
			}
			defer cleanup()
		}
		r := newRemote(host, o.port, cfg)
		if o.askPassword {
			r.password, err = promptPassword(ctx, cfg.User, r.address)
			if err != nil {
				return err
			}
			defer clear(r.password)
		}
		remotes[host] = r
	}
	if err = os.MkdirAll(o.dir, 0700); err != nil {
		return err
	}
	db, err := openStore(filepath.Join(o.dir, base))
	if err != nil {
		return err
	}
	defer db.log.Close()
	fmt.Fprintf(os.Stderr, "portmon · %d equipo(s) · UTC · %s · %s\n", len(hosts), db.log.Name(), db.path)
	if tcp != nil {
		fmt.Fprintf(os.Stderr, "Puertos TCP · %s\n", strings.Join(tcp.ports, ","))
	}
	if !o.once {
		fmt.Fprintf(os.Stderr, "Intervalo %s · Ctrl+C para terminar\n", o.interval)
	}
	ctx, cancel := context.WithCancel(ctx)
	updates := make(chan observation)
	var wg sync.WaitGroup
	defer func() {
		cancel()
		wg.Wait()
	}()
	for _, host := range hosts {
		wg.Add(1)
		go func() {
			defer wg.Done()
			read := localSample
			if r := remotes[host]; r != nil {
				defer r.close()
				read = func() (sample, error) {
					s, err := r.read(ctx)
					if o.interval >= time.Minute {
						r.close()
					}
					return s, err
				}
			} else if !local[host] {
				read = func() (sample, error) { return tcp.read(ctx, host) }
			}
			watch(ctx, host, o, read, updates)
		}()
	}
	go func() { wg.Wait(); close(updates) }()
	failures := 0
	reported := make(map[string]bool)
	for item := range updates {
		if err = db.record(item); err != nil {
			return err
		}
		h := db.hosts[item.host]
		if h.FailedAt != nil && (o.once || errors.Is(item.err, errPasswordAuth)) {
			failures++
		}
		if o.once || (tcp != nil && !local[item.host] && !reported[item.host]) {
			reported[item.host] = true
			if h.FailedAt != nil {
				fmt.Fprintf(os.Stderr, "%s · %q\n", item.host, h.Failure)
			} else if item.data.TCP != nil {
				fmt.Fprintf(os.Stderr, "%s · %s\n", item.host, tcp.summary(item.data.TCP))
			} else {
				fmt.Fprintf(os.Stderr, "%s · %d sockets · %.2fs desde el arranque\n", item.host, len(h.Since), h.End)
			}
		}
	}
	// Al apagar, systemd envía SIGTERM después de detener los servicios ordinarios.
	// Leer una vez más para registrar los cierres desde el último intervalo.
	if !o.once && ctx.Err() != nil {
		for _, host := range hosts {
			if !local[host] {
				continue
			}
			s, readErr := localSample()
			if err = db.record(observation{host, time.Now().UTC(), s, readErr}); err != nil {
				return err
			}
		}
	}
	if err = db.save(); err != nil {
		return err
	}
	if failures > 0 {
		return fmt.Errorf("sin respuesta válida de %d equipo(s)", failures)
	}
	return nil
}

func main() {
	o, err := parseArgs(os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, "portmon:", err)
		fmt.Fprintln(os.Stderr, "Run portmon -h for help.")
		os.Exit(2)
	}
	if o.help {
		printHelp(os.Stdout, useColor(os.Stdout))
		return
	}
	if o.systemd {
		fmt.Print(service)
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err = run(ctx, o)
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, "portmon:", err)
		os.Exit(1)
	}
}
