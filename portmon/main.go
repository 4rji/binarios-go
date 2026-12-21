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
	"sync"
	"syscall"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/term"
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
		case updates <- observation{host: host, at: time.Now().UTC(), data: s, err: err}:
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
	var checks *networkMonitor
	networkHosts := 0
	var hasUDP bool
	for _, host := range hosts {
		ip, _ := netip.ParseAddr(host)
		if len(o.ports) > 0 && ip.IsValid() {
			// -p también permite comprobar una IP de la propia máquina.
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
			if checks == nil {
				checks = newNetworkMonitor(o.ports)
			}
			networkHosts++
			hasUDP = hasUDP || monitorUDP(host)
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
	prefix, err := filepath.Abs(filepath.Join(o.dir, base))
	if err != nil {
		return err
	}
	db, err := openStore(prefix)
	if err != nil {
		return err
	}
	defer db.log.Close()
	status, output := colors(useColor(os.Stderr)), colors(useColor(os.Stdout))
	updates := make(chan observation, 64)
	var display scanDisplay
	fmt.Fprintf(os.Stderr, "%sportmon%s · %d equipo(s) · UTC · %s · %s\n", status.cyan, status.reset, len(hosts), db.log.Name(), db.path)
	if checks != nil {
		unit := "puertos"
		if len(checks.ports) == 1 {
			unit = "puerto"
		}
		protocols := "TCP"
		if hasUDP {
			protocols += " + UDP en IP privadas y loopback"
		}
		fmt.Fprintf(os.Stderr, "%s · %s%d%s %s por equipo\n", protocols, status.cyan, len(checks.ports), status.reset, unit)
		checks.updates = updates
		if term.IsTerminal(int(os.Stderr.Fd())) {
			stop := display.start(os.Stdin, os.Stderr, status, networkHosts, o.interval)
			defer stop()
		}
	}
	if !o.once {
		fmt.Fprintf(os.Stderr, "Intervalo %s%s%s · Ctrl+C para terminar\n", status.yellow, o.interval, status.reset)
	}
	ctx, cancel := context.WithCancel(ctx)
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
				read = func() (sample, error) { return checks.read(ctx, host) }
			}
			watch(ctx, host, o, read, updates)
		}()
	}
	go func() { wg.Wait(); close(updates) }()
	failures := 0
	reported := make(map[string]string)
	for {
		var item observation
		var ok bool
		select {
		case <-display.ticks:
			display.refresh(time.Now())
			continue
		case item, ok = <-updates:
		}
		if !ok {
			break
		}
		lines, err := db.record(item)
		if err != nil {
			return err
		}
		h := db.hosts[item.host]
		if step := item.step; step != nil {
			if display.ticks == nil {
				continue
			}
			if step.total > 0 {
				display.begin(item.host, h.Partial)
			} else if len(checks.ports) == portCount && step.state == open {
				fmt.Fprintf(os.Stderr, "%s%s%s · %s abierto · %s%s%s\n", status.cyan, item.host, status.reset, step.protocol, status.green, step.port, status.reset)
			}
			continue
		}
		if h.FailedAt != nil && (o.once || errors.Is(item.err, errPasswordAuth)) {
			failures++
		}
		if checks != nil && !local[item.host] {
			delete(display.active, item.host)
			var summary string
			if item.err != nil {
				summary = output.red + item.host + " · sin respuesta concluyente" + output.reset
			} else {
				summary = output.networkLine(item.host, checks.summary(item.data.TCP), checks.summary(item.data.UDP))
			}
			if reported[item.host] != summary {
				fmt.Println(summary)
				reported[item.host] = summary
			}
			continue
		}
		fmt.Print(output.events(lines))
		if o.once {
			if h.FailedAt != nil {
				fmt.Fprintf(os.Stderr, "%s · %q\n", item.host, h.Failure)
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
			lines, err := db.record(observation{host: host, at: time.Now().UTC(), data: s, err: readErr})
			if err != nil {
				return err
			}
			fmt.Print(output.events(lines))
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
