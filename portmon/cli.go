package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"
)

type options struct {
	sshOptions
	target, dir               string
	tcpPorts                  []string
	useSSH                    bool
	minutes                   int
	interval                  time.Duration
	once, list, systemd, help bool
}

var defaultTCPPorts = []string{"22", "25", "53", "80", "443", "445", "3389", "8006", "8080", "8443"}

func optionFlags(o *options) *flag.FlagSet {
	f := flag.NewFlagSet("portmon", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	f.IntVar(&o.minutes, "t", 30, "Interval in `minutes` (default 30).")
	f.DurationVar(&o.interval, "e", 0, "Set the `time` between checks, e.g. 1s or 500ms. Replaces -t.")
	f.BoolVar(&o.once, "o", false, "Run once, save JSON and log new events, then exit.")
	f.BoolVar(&o.list, "l", false, "Print unique targets and exit without connecting or writing logs.")
	f.StringVar(&o.dir, "d", ".", "Output `directory` for the log and JSON state (default .).")
	f.Func("c", "Check TCP `ports` on IPs (default "+strings.Join(defaultTCPPorts, ",")+").", func(value string) error {
		seen := make(map[string]bool)
		o.tcpPorts = nil
		for _, field := range strings.Split(value, ",") {
			n, err := strconv.ParseUint(strings.TrimSpace(field), 10, 16)
			if err != nil || n == 0 {
				return fmt.Errorf("expected comma-separated TCP ports from 1 to 65535")
			}
			port := strconv.FormatUint(n, 10)
			if !seen[port] {
				o.tcpPorts = append(o.tcpPorts, port)
				seen[port] = true
			}
		}
		return nil
	})
	f.StringVar(&o.user, "u", "", "Remote `user` (default $USER).")
	f.IntVar(&o.port, "p", 22, "Server `port` (default 22).")
	f.StringVar(&o.identity, "i", "", "Private key `file` (default ssh-agent or ~/.ssh/id_ed25519).")
	f.BoolVar(&o.askPassword, "w", false, "Prompt for the SSH account password per host (hidden input, incompatible with -i).")
	f.StringVar(&o.knownHosts, "k", "", "Known hosts `file` (default ~/.ssh/known_hosts).")
	f.BoolVar(&o.systemd, "s", false, "Print the systemd unit for local checks every second.")
	f.BoolVar(&o.help, "h", false, "Show this help and exit.")
	return f
}

func parseArgs(args []string) (options, error) {
	var o options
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
	o.useSSH = used["u"] || used["p"] || used["i"] || used["k"] || o.askPassword
	if o.askPassword && used["i"] {
		return o, fmt.Errorf("choose either -i for a private key or -w for a password")
	}
	if used["c"] && o.useSSH {
		return o, fmt.Errorf("cannot combine -c with SSH options (-u, -p, -i, -w, -k)")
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
	if o.port < 1 || o.port > 65535 {
		return o, fmt.Errorf("-p requires an SSH port from 1 to 65535")
	}
	return o, nil
}

func useColor(out *os.File) bool {
	info, err := out.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0 && os.Getenv("NO_COLOR") == "" && os.Getenv("TERM") != "dumb"
}

func printHelp(w io.Writer, color bool) {
	var heading, flagColor, command, reset string
	if color {
		heading, flagColor, command, reset = "\033[1;36m", "\033[1;33m", "\033[32m", "\033[0m"
	}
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
	fmt.Fprintln(w, "Check remote TCP ports without signing in. Use an IP or extract IPv4 and IPv6 from text files.")
	fmt.Fprintln(w, "Use local or SSH to track all Linux TCP listeners and unconnected UDP sockets across reboots.")
	fmt.Fprintf(w, "\n%sUsage%s\n", heading, reset)
	fmt.Fprintf(w, "  %s./portmon <local|IP|file> [options]%s\n", command, reset)
	fmt.Fprintf(w, "  %s./portmon -s%s\n", command, reset)
	group("Monitoring", "lcteod")
	group("SSH inventory (enabled by any of these options)", "upiwk")
	fmt.Fprintln(w, "  For an encrypted key, run ssh-add ~/.ssh/id_ed25519 and omit -i.")
	fmt.Fprintln(w, "  All SSH logins verify the server key in known_hosts.")
	group("Other", "sh")
	fmt.Fprintf(w, "\n%sExamples%s\n", heading, reset)
	for _, example := range []string{
		"./portmon acceso.log -l",
		"./portmon ~/ips-lab",
		"./portmon ~/ips-lab -o",
		"./portmon ips.txt -c 22,80,443 -o",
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
