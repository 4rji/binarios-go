// portmonitor watches TCP and UDP ports on one or many hosts and prints their
// state on every round. Standard library only, so the same source builds on
// Linux and macOS, amd64 and arm64.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"net"
	"net/netip"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	stOpen         = "OPEN"
	stClosed       = "CLOSED"
	stFiltered     = "FILTERED"      // TCP: no answer before the timeout
	stOpenFiltered = "OPEN|FILTERED" // UDP: no answer; open but quiet, or dropped
	stUnreach      = "UNREACH"       // no route, or a router said host/network unreachable
	stError        = "ERROR"         // local problem; the note says which
)

const (
	maxSockets = 128   // sockets open at once; macOS allows 256 files by default
	maxChecks  = 20000 // hosts x ports
	udpTries   = 2     // a lost packet shouldn't look like a state change

	// Linux answers closed UDP ports with at most ~1 ICMP error per second per
	// sender, after a burst of 6. Past that it stays silent and a closed port
	// looks OPEN|FILTERED, so UDP probes to one host are paced to match.
	udpBurst  = 5
	udpRefill = 1100 * time.Millisecond
)

type config struct {
	interval time.Duration
	timeout  time.Duration
	once     bool
	tcp, udp bool
	color    bool
	target   string
	fromFile bool
	hosts    []string
	ports    []int
}

type palette struct {
	red, green, yellow, cyan, magenta, dim, reset string
}

func newPalette(on bool) palette {
	if !on {
		return palette{}
	}
	return palette{
		red: "\033[1;31m", green: "\033[1;32m", yellow: "\033[1;33m",
		cyan: "\033[1;36m", magenta: "\033[1;35m", dim: "\033[2m", reset: "\033[0m",
	}
}

func usage(w io.Writer, p palette) {
	name := "portmonitor"
	fmt.Fprintf(w, `
  %sUsage: %s [options] <host|file> <port> [port ...]%s

  %s  %s 10.0.0.5 22 80 443
    %s ips.txt 22 80              one host per line, # for comments
    %s example.com 53,123 8000-8010
    %s -once -tcp 10.0.0.5 22%s

  Options:
    -i <sec>     seconds between rounds (default 5)
    -t <sec>     timeout per check (default 2)
    -once, -1    run one round and exit
    -tcp         check TCP only
    -udp         check UDP only
    -no-color    plain output (also NO_COLOR=1, or when output is not a terminal)

  %sTCP%s  OPEN accepted | CLOSED refused | FILTERED no answer
  %sUDP%s  OPEN replied  | CLOSED rejected (ICMP) | OPEN|FILTERED no answer

`, p.red, name, p.reset, p.yellow, name, name, name, name, p.reset,
		p.cyan, p.reset, p.magenta, p.reset)
}

// secondsFlag accepts plain seconds ("2", "0.5") or a Go duration ("500ms").
type secondsFlag struct {
	d   *time.Duration
	min time.Duration
}

func (s secondsFlag) String() string {
	if s.d == nil {
		return ""
	}
	return s.d.String()
}

func (s secondsFlag) Set(v string) error {
	var d time.Duration
	if f, err := strconv.ParseFloat(v, 64); err == nil {
		if !(f >= 0 && f <= 86400) {
			return errors.New("out of range")
		}
		d = time.Duration(f * float64(time.Second))
	} else if d, err = time.ParseDuration(v); err != nil {
		return errors.New("use seconds, like 2 or 0.5")
	}
	if d < s.min {
		return fmt.Errorf("must be at least %s", s.min)
	}
	*s.d = d
	return nil
}

// splitArgs lets options go anywhere on the command line, not only first.
func splitArgs(args []string, takesValue map[string]bool) (flags, rest []string) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			return flags, append(rest, args[i+1:]...)
		}
		if len(a) < 2 || a[0] != '-' {
			rest = append(rest, a)
			continue
		}
		flags = append(flags, a)
		if takesValue[strings.TrimLeft(a, "-")] && i+1 < len(args) {
			i++
			flags = append(flags, args[i])
		}
	}
	return flags, rest
}

func parseArgs(args []string) (config, error) {
	cfg := config{interval: 5 * time.Second, timeout: 2 * time.Second}
	var onlyTCP, onlyUDP, noColor, help bool

	fs := flag.NewFlagSet("portmonitor", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Var(secondsFlag{&cfg.interval, 0}, "i", "")
	fs.Var(secondsFlag{&cfg.timeout, 100 * time.Millisecond}, "t", "")
	fs.BoolVar(&cfg.once, "once", false, "")
	fs.BoolVar(&cfg.once, "1", false, "")
	fs.BoolVar(&onlyTCP, "tcp", false, "")
	fs.BoolVar(&onlyUDP, "udp", false, "")
	fs.BoolVar(&noColor, "no-color", false, "")
	fs.BoolVar(&help, "h", false, "")
	fs.BoolVar(&help, "help", false, "")

	flags, rest := splitArgs(args, map[string]bool{"i": true, "t": true})
	if err := fs.Parse(flags); err != nil {
		return cfg, err
	}
	if help || len(rest) < 2 {
		return cfg, flag.ErrHelp
	}

	// -tcp and -udp together mean both, same as giving neither
	cfg.tcp = onlyTCP || !onlyUDP
	cfg.udp = onlyUDP || !onlyTCP
	cfg.color = !noColor && os.Getenv("NO_COLOR") == "" && isTerminal(os.Stdout)

	var err error
	if cfg.ports, err = parsePorts(rest[1:]); err != nil {
		return cfg, err
	}
	cfg.target = rest[0]
	if cfg.hosts, cfg.fromFile, err = loadHosts(cfg.target); err != nil {
		return cfg, err
	}
	if n := len(cfg.hosts) * len(cfg.ports); n > maxChecks {
		return cfg, fmt.Errorf("%d checks per round is too many (limit %d): use fewer hosts or ports", n, maxChecks)
	}
	return cfg, nil
}

func isTerminal(f *os.File) bool {
	fi, err := f.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}

// parsePorts accepts single ports, comma lists and ranges: 22 80,443 8000-8010
func parsePorts(args []string) ([]int, error) {
	var ports []int
	seen := map[int]bool{}
	for _, arg := range args {
		for _, item := range strings.Split(arg, ",") {
			lo, hi, isRange := strings.Cut(item, "-")
			if !isRange {
				hi = lo
			}
			first, err1 := parsePort(lo)
			last, err2 := parsePort(hi)
			if err1 != nil || err2 != nil || first > last {
				return nil, fmt.Errorf("Invalid port: %s", item)
			}
			for p := first; p <= last; p++ {
				if !seen[p] {
					seen[p] = true
					ports = append(ports, p)
				}
			}
		}
	}
	return ports, nil
}

func parsePort(s string) (int, error) {
	if s == "" || strings.TrimLeft(s, "0123456789") != "" {
		return 0, errors.New("not a number")
	}
	p, err := strconv.Atoi(s)
	if err != nil || p < 1 || p > 65535 {
		return 0, errors.New("out of range")
	}
	return p, nil
}

// loadHosts reads hosts from target if it is a file, otherwise target is the
// host. In a file: any number of hosts per line, # starts a comment.
func loadHosts(target string) (hosts []string, fromFile bool, err error) {
	fi, statErr := os.Stat(target)
	if statErr != nil || !fi.Mode().IsRegular() {
		return []string{target}, false, nil
	}
	f, err := os.Open(target)
	if err != nil {
		return nil, true, err
	}
	defer f.Close()

	seen := map[string]bool{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line, _, _ := strings.Cut(sc.Text(), "#")
		for _, h := range strings.Fields(line) { // Fields also drops the \r of Windows files
			if !seen[h] {
				seen[h] = true
				hosts = append(hosts, h)
			}
		}
	}
	if err := sc.Err(); err != nil {
		return nil, true, fmt.Errorf("reading %s: %v", target, err)
	}
	if len(hosts) == 0 {
		return nil, true, fmt.Errorf("No hosts found in %s", target)
	}
	return hosts, true, nil
}

// loadServices reads the usual service name of each port from /etc/services,
// as {tcp name, udp name}. It is the conventional name, not what really runs there.
func loadServices() map[int][2]string {
	f, err := os.Open("/etc/services")
	if err != nil {
		return nil
	}
	defer f.Close()

	services := map[int][2]string{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line, _, _ := strings.Cut(sc.Text(), "#")
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		num, proto, _ := strings.Cut(fields[1], "/")
		port, err := strconv.Atoi(num)
		if err != nil {
			continue
		}
		names := services[port]
		switch {
		case proto == "tcp" && names[0] == "":
			names[0] = fields[0]
		case proto == "udp" && names[1] == "":
			names[1] = fields[0]
		}
		services[port] = names
	}
	return services
}

func serviceLabel(names [2]string) string {
	tcp, udp := names[0], names[1]
	switch {
	case tcp != "" && udp != "" && tcp != udp:
		return tcp + "/" + udp
	case tcp != "":
		return tcp
	}
	return udp
}

type result struct {
	state string
	note  string
}

// classify turns a network error into a port state. onTimeout is the state
// for silence, which means different things on TCP and UDP.
func classify(err error, onTimeout string) result {
	var ne net.Error
	switch {
	case errors.Is(err, syscall.ECONNREFUSED), errors.Is(err, syscall.ECONNRESET):
		return result{state: stClosed}
	case errors.As(err, &ne) && ne.Timeout(), errors.Is(err, syscall.ETIMEDOUT):
		return result{state: onTimeout}
	case errors.Is(err, syscall.EHOSTUNREACH), errors.Is(err, syscall.ENETUNREACH),
		errors.Is(err, syscall.EHOSTDOWN):
		return result{state: stUnreach, note: rootCause(err)}
	}
	return result{state: stError, note: rootCause(err)}
}

func isTimeout(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

// rootCause drops the "dial tcp 1.2.3.4:80: connect:" wrapping.
func rootCause(err error) string {
	for {
		inner := errors.Unwrap(err)
		if inner == nil {
			return err.Error()
		}
		err = inner
	}
}

func checkTCP(ctx context.Context, ip string, port int, timeout time.Duration) result {
	d := net.Dialer{Timeout: timeout}
	conn, err := d.DialContext(ctx, "tcp", net.JoinHostPort(ip, strconv.Itoa(port)))
	if err != nil {
		return classify(err, stFiltered)
	}
	conn.Close()
	return result{state: stOpen}
}

// checkUDP sends a probe on a connected socket and waits for either a reply
// (open) or the ICMP port unreachable that the kernel reports as "connection
// refused" (closed). Silence can't tell an open port from a dropped packet.
func checkUDP(ctx context.Context, ip string, port int, timeout time.Duration) result {
	d := net.Dialer{Timeout: timeout}
	conn, err := d.DialContext(ctx, "udp", net.JoinHostPort(ip, strconv.Itoa(port)))
	if err != nil {
		return classify(err, stOpenFiltered)
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.SetDeadline(time.Now()) })
	defer stop()

	probes := probesFor(port)
	buf := make([]byte, 2048)
	for try := 0; try < udpTries; try++ {
		// A write can fail with the ICMP error caused by the previous one
		if _, err := conn.Write(probes[try%len(probes)]); err != nil {
			return classify(err, stOpenFiltered)
		}
		conn.SetReadDeadline(time.Now().Add(timeout / udpTries))
		_, err := conn.Read(buf)
		if err == nil {
			return result{state: stOpen}
		}
		if !isTimeout(err) {
			return classify(err, stOpenFiltered)
		}
	}
	return result{state: stOpenFiltered}
}

// pacer is a token bucket for the UDP probes sent to one host.
type pacer struct {
	tokens float64
	last   time.Time
}

// reserve takes a token and returns how long to wait before using it.
func (p *pacer) reserve(now time.Time) time.Duration {
	if p.last.IsZero() {
		p.tokens = udpBurst
	} else {
		p.tokens = math.Min(udpBurst, p.tokens+float64(now.Sub(p.last))/float64(udpRefill))
	}
	p.last = now
	p.tokens--
	if p.tokens >= 0 {
		return 0
	}
	return time.Duration(-p.tokens * float64(udpRefill))
}

// row is one output line: a host:port, or a host that didn't resolve.
type row struct {
	host, ip string
	port     int
	failure  string
	tcp, udp result
	done     chan struct{}
}

type monitor struct {
	cfg      config
	pal      palette
	services map[int][2]string
	sem      chan struct{}
	pacers   map[string]*pacer    // by IP
	prev     map[string][2]string // last {tcp, udp} state by host:port
	width    int                  // widest host:port, to align what follows
}

func newMonitor(cfg config) *monitor {
	m := &monitor{
		cfg:      cfg,
		pal:      newPalette(cfg.color),
		services: loadServices(),
		sem:      make(chan struct{}, maxSockets),
		pacers:   map[string]*pacer{},
		prev:     map[string][2]string{},
	}
	for _, h := range cfg.hosts {
		for _, p := range cfg.ports {
			m.width = max(m.width, len(net.JoinHostPort(h, strconv.Itoa(p))))
		}
	}
	return m
}

func (m *monitor) header() {
	cfg, p := m.cfg, m.pal
	ports := fmt.Sprintf("%d ports", len(cfg.ports))
	if len(cfg.ports) <= 20 {
		ports = "port(s) " + strings.Trim(fmt.Sprint(cfg.ports), "[]")
	}
	every := fmt.Sprintf("every %s (Ctrl+C to stop)", cfg.interval)
	if cfg.once {
		every = "once"
	}
	fmt.Printf("  %sMonitoring %d host(s) on %s %s, timeout %s%s\n",
		p.yellow, len(cfg.hosts), ports, every, cfg.timeout, p.reset)

	if cfg.fromFile {
		list := strings.Join(cfg.hosts, " ")
		if len(cfg.hosts) > 12 {
			list = fmt.Sprintf("%s ... (+%d more)", strings.Join(cfg.hosts[:12], " "), len(cfg.hosts)-12)
		}
		fmt.Printf("  %sHosts from %s: %s%s\n", p.yellow, cfg.target, list, p.reset)
	}
	if cfg.tcp {
		fmt.Printf("  %sTCP%s %sOPEN accepted | CLOSED refused | FILTERED no answer%s\n",
			p.cyan, p.reset, p.dim, p.reset)
	}
	if cfg.udp {
		fmt.Printf("  %sUDP%s %sOPEN replied | CLOSED rejected (ICMP) | OPEN|FILTERED no answer%s\n",
			p.magenta, p.reset, p.dim, p.reset)
		if len(cfg.ports) > udpBurst {
			fmt.Printf("      %sover %d UDP ports per host: the rest go ~1 per second, or ICMP rate limits hide closed ports%s\n",
				p.dim, udpBurst, p.reset)
		}
	}
	fmt.Println()
}

func (m *monitor) acquire(ctx context.Context) bool {
	select {
	case m.sem <- struct{}{}:
		return true
	case <-ctx.Done():
		return false
	}
}

func sleep(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-ctx.Done():
		return false
	}
}

// resolve returns the address to check for each host, or why there is none.
// Names are looked up again on every round, so a DNS change is noticed. TCP
// and UDP then use the same address, the first one the resolver prefers.
func (m *monitor) resolve(ctx context.Context) map[string]row {
	out := make(map[string]row, len(m.cfg.hosts))
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, host := range m.cfg.hosts {
		if _, err := netip.ParseAddr(host); err == nil {
			out[host] = row{ip: host}
			continue
		}
		wg.Add(1)
		go func(host string) {
			defer wg.Done()
			var r row
			if !m.acquire(ctx) {
				return
			}
			lookup, cancel := context.WithTimeout(ctx, max(m.cfg.timeout, 3*time.Second))
			addrs, err := net.DefaultResolver.LookupIPAddr(lookup, host)
			cancel()
			<-m.sem

			var dnsErr *net.DNSError
			switch {
			case err == nil && len(addrs) > 0:
				r.ip = addrs[0].String()
			case errors.As(err, &dnsErr) && dnsErr.IsNotFound:
				r.failure = "no such host"
			case errors.As(err, &dnsErr) && dnsErr.IsTimeout:
				r.failure = "DNS timeout"
			case err != nil:
				r.failure = rootCause(err)
			default:
				r.failure = "no addresses"
			}
			mu.Lock()
			out[host] = r
			mu.Unlock()
		}(host)
	}
	wg.Wait()
	return out
}

// check runs TCP and UDP for one row at the same time, so a row takes one
// timeout, not two.
func (m *monitor) check(ctx context.Context, r *row, udpDelay time.Duration) {
	defer close(r.done)
	var wg sync.WaitGroup
	if m.cfg.tcp {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if m.acquire(ctx) {
				r.tcp = checkTCP(ctx, r.ip, r.port, m.cfg.timeout)
				<-m.sem
			}
		}()
	}
	if m.cfg.udp {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if sleep(ctx, udpDelay) && m.acquire(ctx) {
				r.udp = checkUDP(ctx, r.ip, r.port, m.cfg.timeout)
				<-m.sem
			}
		}()
	}
	wg.Wait()
}

// round checks everything at once and prints the rows in order as they finish.
func (m *monitor) round(ctx context.Context) {
	resolved := m.resolve(ctx)
	if ctx.Err() != nil {
		return
	}

	var rows []*row
	for _, host := range m.cfg.hosts {
		res := resolved[host]
		if res.failure != "" {
			rows = append(rows, &row{host: host, failure: res.failure})
			continue
		}
		for _, port := range m.cfg.ports {
			r := &row{host: host, ip: res.ip, port: port, done: make(chan struct{})}
			var delay time.Duration
			if m.cfg.udp {
				pc := m.pacers[r.ip]
				if pc == nil {
					pc = &pacer{}
					m.pacers[r.ip] = pc
				}
				delay = pc.reserve(time.Now())
			}
			go m.check(ctx, r, delay)
			rows = append(rows, r)
		}
	}

	for _, r := range rows {
		if r.done != nil {
			select {
			case <-r.done:
			case <-ctx.Done():
				return
			}
			if ctx.Err() != nil {
				return
			}
		}
		m.print(r)
	}
}

func (m *monitor) stateColor(state string) string {
	switch state {
	case stOpen:
		return m.pal.green
	case stClosed, stError:
		return m.pal.red
	}
	return m.pal.yellow
}

func (m *monitor) print(r *row) {
	p := m.pal
	var b strings.Builder
	fmt.Fprintf(&b, "  [%s]", time.Now().Format("15:04:05"))

	if r.failure != "" {
		fmt.Fprintf(&b, " %sUNRESOLVED%s  %s %s(%s)%s", p.red, p.reset, r.host, p.dim, r.failure, p.reset)
		fmt.Println(b.String())
		return
	}

	if m.cfg.tcp {
		fmt.Fprintf(&b, " %sTCP%s %s%-8s%s ", p.cyan, p.reset, m.stateColor(r.tcp.state), r.tcp.state, p.reset)
	}
	if m.cfg.udp {
		fmt.Fprintf(&b, " %sUDP%s %s%-13s%s ", p.magenta, p.reset, m.stateColor(r.udp.state), r.udp.state, p.reset)
	}

	// Everything after host:port is optional
	var extra strings.Builder
	if name := serviceLabel(m.services[r.port]); name != "" {
		fmt.Fprintf(&extra, " %s[%s]%s", p.cyan, name, p.reset)
	}
	if r.ip != r.host {
		fmt.Fprintf(&extra, " %s(%s)%s", p.dim, r.ip, p.reset)
	}
	if r.tcp.note != "" {
		fmt.Fprintf(&extra, " %sTCP: %s%s", p.yellow, r.tcp.note, p.reset)
	}
	if r.udp.note != "" {
		fmt.Fprintf(&extra, " %sUDP: %s%s", p.yellow, r.udp.note, p.reset)
	}

	target := net.JoinHostPort(r.host, strconv.Itoa(r.port))
	now := [2]string{r.tcp.state, r.udp.state}
	if before, ok := m.prev[target]; ok && before != now {
		var changes []string
		if before[0] != now[0] {
			changes = append(changes, "TCP was "+before[0])
		}
		if before[1] != now[1] {
			changes = append(changes, "UDP was "+before[1])
		}
		fmt.Fprintf(&extra, " %s<< %s%s", p.magenta, strings.Join(changes, ", "), p.reset)
	}
	m.prev[target] = now

	if extra.Len() == 0 {
		fmt.Fprintf(&b, " %s", target)
	} else {
		fmt.Fprintf(&b, " %-*s%s", m.width, target, extra.String())
	}
	fmt.Println(b.String())
}

func main() {
	cfg, err := parseArgs(os.Args[1:])
	if err != nil {
		p := newPalette(os.Getenv("NO_COLOR") == "" && isTerminal(os.Stderr))
		if !errors.Is(err, flag.ErrHelp) {
			fmt.Fprintf(os.Stderr, "\n  %s%s%s\n", p.red, err, p.reset)
		}
		usage(os.Stderr, p)
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	m := newMonitor(cfg)
	m.header()
	total := len(cfg.hosts) * len(cfg.ports)
	for {
		m.round(ctx)
		if ctx.Err() != nil || cfg.once {
			break
		}
		// Blank line between rounds when there's more than one check
		if total > 1 {
			fmt.Println()
		}
		if !sleep(ctx, cfg.interval) {
			break
		}
	}
	if ctx.Err() != nil {
		fmt.Println(m.pal.reset)
	}
}
