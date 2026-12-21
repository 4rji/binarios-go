package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/term"
)

type options struct {
	sshOptions
	target, dir               string
	ports                     []string
	useSSH                    bool
	minutes                   int
	interval                  time.Duration
	once, list, systemd, help bool
}

func optionFlags(o *options) *flag.FlagSet {
	f := flag.NewFlagSet("portmon", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	f.IntVar(&o.minutes, "t", 30, "Interval in `minutes` (default 30).")
	f.DurationVar(&o.interval, "e", 0, "Set the `time` between checks, e.g. 1s or 500ms. Replaces -t.")
	f.BoolVar(&o.once, "o", false, "Run once, save JSON and log new events, then exit.")
	f.BoolVar(&o.list, "l", false, "Print unique targets and exit without connecting or writing logs.")
	f.StringVar(&o.dir, "d", ".", "Output `directory` for the log and JSON state (default .).")
	ports := func(value string) error {
		var numbers []int
		for _, field := range strings.Split(value, ",") {
			n, err := strconv.ParseUint(strings.TrimSpace(field), 10, 16)
			if err != nil || n == 0 {
				return fmt.Errorf("expected comma-separated ports from 1 to 65535")
			}
			numbers = append(numbers, int(n))
		}
		slices.Sort(numbers)
		o.ports = nil
		for _, n := range slices.Compact(numbers) {
			o.ports = append(o.ports, strconv.Itoa(n))
		}
		return nil
	}
	f.Func("p", "Limit both protocols to these `ports` (e.g. 53,443). Default is all 1-65535.", ports)
	f.Func("c", "Legacy alias for -p `ports` outside SSH mode.", ports)
	f.StringVar(&o.user, "u", "", "Remote `user` (default $USER).")
	f.StringVar(&o.identity, "i", "", "Private key `file` (default ssh-agent or ~/.ssh/id_ed25519).")
	f.BoolVar(&o.askPassword, "w", false, "Prompt for the SSH account password per host (hidden input, incompatible with -i).")
	f.StringVar(&o.knownHosts, "k", "", "Known hosts `file` (default ~/.ssh/known_hosts).")
	f.BoolVar(&o.systemd, "s", false, "Print the systemd unit for local checks every second.")
	f.BoolVar(&o.help, "h", false, "Show this help and exit.")
	return f
}

func parseArgs(args []string) (options, error) {
	var o options
	o.port = 22
	f := optionFlags(&o)
	if len(args) == 0 {
		o.help = true
		return o, nil
	}
	// Evitar que flag incluya una contraseña en un mensaje de error.
	for _, arg := range args {
		if strings.HasPrefix(arg, "-w=") || strings.HasPrefix(arg, "--w=") {
			return o, fmt.Errorf("-w takes no value, enter the password at the prompt")
		}
	}
	// Aceptar opciones antes y después del destino.
	err := f.Parse(args)
	if err == nil && f.NArg() > 0 {
		o.target = f.Arg(0)
		err = f.Parse(f.Args()[1:])
	}
	if err == flag.ErrHelp {
		return o, fmt.Errorf("only single-letter options are supported")
	}
	if err != nil {
		return o, err
	}
	if o.help {
		return o, nil
	}
	if o.systemd {
		if o.target != "" || f.NFlag() != 1 {
			return o, fmt.Errorf("use -s on its own")
		}
		return o, nil
	}
	if o.target == "" || f.NArg() != 0 {
		return o, fmt.Errorf("specify local, one IP address or a text file containing IPs")
	}
	used := map[string]bool{}
	f.Visit(func(item *flag.Flag) { used[item.Name] = true })
	o.useSSH = used["u"] || used["i"] || used["k"] || o.askPassword
	if o.askPassword && used["i"] {
		return o, fmt.Errorf("choose either -i for a private key or -w for a password")
	}
	if used["c"] && (used["p"] || o.useSSH) {
		return o, fmt.Errorf("cannot combine -c with -p or SSH options")
	}
	if o.useSSH && used["p"] {
		if len(o.ports) != 1 {
			return o, fmt.Errorf("SSH requires a single server port with -p")
		}
		o.port, _ = strconv.Atoi(o.ports[0])
		o.ports = nil
	}
	if used["t"] && used["e"] {
		return o, fmt.Errorf("choose either -t or -e")
	}
	if !used["e"] {
		if o.minutes <= 0 || int64(o.minutes) > int64((1<<63-1)/time.Minute) {
			return o, fmt.Errorf("-t requires a positive number of minutes")
		}
		o.interval = time.Duration(o.minutes) * time.Minute
	}
	if o.interval <= 0 {
		return o, fmt.Errorf("-e requires a positive duration")
	}
	return o, nil
}

func useColor(out *os.File) bool {
	return os.Getenv("NO_COLOR") == "" && os.Getenv("TERM") != "dumb" && term.IsTerminal(int(out.Fd()))
}

type palette struct {
	cyan, yellow, green, red, reset string
}

func colors(enabled bool) palette {
	if !enabled {
		return palette{}
	}
	return palette{"\033[1;36m", "\033[1;33m", "\033[32m", "\033[31m", "\033[0m"}
}

func (c palette) networkLine(host, tcp, udp string) string {
	line := c.cyan + host + c.reset
	if tcp == "" && udp == "" {
		return line + " · abiertos · " + c.yellow + "ninguno confirmado" + c.reset
	}
	if tcp != "" {
		line += " · TCP abiertos · " + c.green + tcp + c.reset
	}
	if udp != "" {
		line += " · UDP abiertos · " + c.green + udp + c.reset
	}
	return line
}

func (c palette) events(lines string) string {
	if c.reset == "" || lines == "" {
		return lines
	}
	var out strings.Builder
	for line := range strings.Lines(lines) {
		color := c.cyan
		switch {
		case strings.Contains(line, "HOST ERROR"), strings.Contains(line, " CLOSED "):
			color = c.red
		case strings.Contains(line, " OPENED "), strings.Contains(line, " INITIAL "), strings.Contains(line, " RECOVERED "):
			color = c.green
		}
		fmt.Fprintln(&out, color+strings.TrimSuffix(line, "\n")+c.reset)
	}
	return out.String()
}

func printHelp(w io.Writer, color bool) {
	c := colors(color)
	heading, flagColor, command, reset := c.cyan, c.yellow, c.green, c.reset
	f := optionFlags(&options{})
	group := func(title, keys string) {
		fmt.Fprintf(w, "\n%s%s%s\n", heading, title, reset)
		for _, key := range keys {
			item := f.Lookup(string(key))
			param, desc := flag.UnquoteUsage(item)
			label := strings.TrimSpace("-" + item.Name + " " + strings.ToUpper(param))
			fmt.Fprintf(w, "  %s%-13s%s %s\n", flagColor, label, reset, desc)
		}
	}
	fmt.Fprintf(w, "%sportmon%s  Linux TCP/UDP monitor  ·  UTC\n", heading, reset)
	fmt.Fprintln(w, "Check TCP ports without signing in. Use an IP or extract IPv4 and IPv6 from text files.")
	fmt.Fprintln(w, "Private and loopback IPs also get an empty UDP datagram. Only replies confirm open UDP ports.")
	fmt.Fprintln(w, "A full round takes about 27 minutes per group of up to five hosts.")
	fmt.Fprintln(w, "Port changes are saved as they arrive. JSON marks unfinished network rounds as partial.")
	fmt.Fprintln(w, "Use local or SSH to track all Linux TCP listeners and unconnected UDP sockets across reboots.")
	fmt.Fprintf(w, "\n%sUsage%s\n", heading, reset)
	fmt.Fprintf(w, "  %s./portmon <local|IP|file> [options]%s\n", command, reset)
	fmt.Fprintf(w, "  %s./portmon -s%s\n", command, reset)
	group("Monitoring", "lpcteod")
	fmt.Fprintf(w, "\n%sDuring network checks%s\n", heading, reset)
	fmt.Fprintf(w, "  A terminal shows progress every %s. Press a key without Enter.\n", statusPeriod)
	fmt.Fprintln(w, "  Space        Show a summary for active hosts.")
	fmt.Fprintln(w, "  d            Show progress, elapsed time and estimated time left per host.")
	fmt.Fprintf(w, "  v            Toggle automatic details every %s.\n", detailPeriod)
	group("SSH inventory (enabled by any of these options)", "uiwk")
	fmt.Fprintln(w, "  In SSH mode, -p sets the SSH server port (default 22).")
	fmt.Fprintln(w, "  For an encrypted key, run ssh-add ~/.ssh/id_ed25519 and omit -i.")
	fmt.Fprintln(w, "  All SSH logins verify the server key in known_hosts.")
	group("Other", "sh")
	fmt.Fprintf(w, "\n%sExamples%s\n", heading, reset)
	for _, example := range []string{
		"./portmon acceso.log -l",
		"./portmon ~/ips-lab",
		"./portmon ~/ips-lab -o",
		"./portmon ips.txt -p 22,53,443 -o",
		"./portmon local -e 1s",
		"./portmon 192.168.1.10 -u admin",
		"./portmon 192.168.1.10 -u admin -w -o",
		"./portmon ~/ips-lab -u admin -i ~/.ssh/id_ed25519 -p 2222",
		"./portmon ips.txt -u admin -t 60",
		"./portmon local -o",
	} {
		fmt.Fprintf(w, "  %s%s%s\n", command, example, reset)
	}
}
