// Command webid shows how a website identifies itself: the technologies behind
// it, every response header, its certificate, and signals that contradict each
// other. It sends a handful of plain GET requests.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"time"
)

const defaultUserAgent = "Mozilla/5.0 (compatible; webid/1.0)"

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run returns 0 on success, 1 when a site cannot be read, and 2 on bad usage.
func run(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("webid", flag.ContinueOnError)
	flags.SetOutput(stderr)
	color := flags.String("color", "auto", "use color in the terminal: auto, always, or never")
	noSave := flags.Bool("no-save", false, "only show the report: do not save it to host.md")
	quiet := flags.Bool("q", false, "only save the reports: do not show them")
	onlyPage := flags.Bool("only-page", false, "request only the page: skip the favicon, port 80, and unknown-path requests")
	timeout := flags.Duration("timeout", 10*time.Second, "time limit for each request")
	userAgent := flags.String("ua", defaultUserAgent, "User-Agent to send")
	flags.Usage = func() {
		fmt.Fprintln(stderr, `Usage: webid [options] URL
       webid [options] FILE

Shows how a website identifies itself and saves the report to host.md in the
current directory. FILE lists one domain or URL per line; # starts a comment.
A site that does not answer gets no file.

Options:`)
		flags.PrintDefaults()
	}

	// The flag package stops at the first argument that is not a flag. Keep
	// going, so options also work after the URL.
	var addresses []string
	for {
		if err := flags.Parse(args); errors.Is(err, flag.ErrHelp) {
			return 0
		} else if err != nil {
			return 2
		}
		if flags.NArg() == 0 {
			break
		}
		addresses = append(addresses, flags.Arg(0))
		args = flags.Args()[1:]
	}
	if len(addresses) != 1 {
		flags.Usage()
		return 2
	}
	if *color != "auto" && *color != "always" && *color != "never" {
		fmt.Fprintln(stderr, "webid: -color must be auto, always, or never")
		return 2
	}
	if *quiet && *noSave {
		fmt.Fprintln(stderr, "webid: -q and -no-save together leave nothing to do")
		return 2
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	s := scanner{
		stdout: stdout, stderr: stderr, color: *color,
		show: !*quiet, save: !*noSave, onlyPage: *onlyPage,
		timeout: *timeout, userAgent: *userAgent,
	}
	if isList(addresses[0]) {
		return s.scanList(ctx, addresses[0])
	}
	target, err := parseTarget(addresses[0])
	if err != nil {
		fmt.Fprintln(stderr, "webid:", err)
		return 2
	}
	if !s.scan(ctx, target) {
		return 1
	}
	return 0
}

// scanner reads sites and shows or saves their reports.
type scanner struct {
	stdout, stderr io.Writer
	color          string
	show, save     bool
	onlyPage       bool
	timeout        time.Duration
	userAgent      string
}

// scan reads one site, shows its report, and saves it to host.md. A site that
// cannot be read leaves no file.
func (s scanner) scan(ctx context.Context, target Target) bool {
	report, err := Collect(ctx, NewFetcher(s.timeout, s.userAgent), target, s.onlyPage)
	if err != nil {
		fmt.Fprintf(s.stderr, "webid: cannot read %s: %s\n", target.URL.Host, clean(err.Error()))
		return false
	}
	if s.show {
		report.Print(newPrinter(s.stdout, s.color))
	}
	if !s.save {
		return true
	}
	name := target.URL.Hostname() + ".md"
	if err := os.WriteFile(name, report.Markdown(target, time.Now()), 0o644); err != nil {
		fmt.Fprintln(s.stderr, "webid:", err)
		return false
	}
	fmt.Fprintln(s.stderr, "webid: saved", name)
	return true
}

// scanList scans every target in a list file, one after the other. A line that
// is not a valid target, or a site that does not answer, is reported and
// skipped.
func (s scanner) scanList(ctx context.Context, name string) int {
	lines, err := readList(name)
	if err != nil {
		fmt.Fprintln(s.stderr, "webid:", err)
		return 1
	}
	if len(lines) == 0 {
		fmt.Fprintf(s.stderr, "webid: %s lists no domains\n", name)
		return 2
	}
	var failed []string
	for i, line := range lines {
		if ctx.Err() != nil {
			fmt.Fprintf(s.stderr, "webid: interrupted, %d of %d not scanned\n", len(lines)-i, len(lines))
			return 1
		}
		if i > 0 && s.show {
			fmt.Fprintln(s.stdout)
		}
		fmt.Fprintf(s.stderr, "webid: [%d/%d] %s\n", i+1, len(lines), clean(line))
		target, err := parseTarget(line)
		if err != nil {
			fmt.Fprintf(s.stderr, "webid: %s: %s\n", clean(line), err)
			failed = append(failed, line)
			continue
		}
		if !s.scan(ctx, target) {
			failed = append(failed, line)
		}
	}
	read := len(lines) - len(failed)
	if len(failed) == 0 {
		fmt.Fprintf(s.stderr, "webid: read all %d sites\n", read)
		return 0
	}
	fmt.Fprintf(s.stderr, "webid: read %d of %d sites; failed: %s\n", read, len(lines), clean(strings.Join(failed, ", ")))
	return 1
}

// isList reports whether address names an existing file rather than a site.
func isList(address string) bool {
	if strings.Contains(address, "://") {
		return false
	}
	info, err := os.Stat(address)
	return err == nil && info.Mode().IsRegular()
}

// readList returns the targets in a list file: one per line, with blank lines
// and # comments left out.
func readList(name string) ([]string, error) {
	data, err := os.ReadFile(name)
	if err != nil {
		return nil, err
	}
	var targets []string
	for line := range strings.Lines(string(data)) {
		line, _, _ = strings.Cut(line, "#")
		if line = strings.TrimSpace(line); line != "" {
			targets = append(targets, line)
		}
	}
	return targets, nil
}

// Target is the URL to identify.
type Target struct {
	URL     *url.URL
	Guessed bool // no scheme was given, so https is only a first try
}

func parseTarget(address string) (Target, error) {
	target := Target{Guessed: !strings.Contains(address, "://")}
	if target.Guessed {
		address = "https://" + address
	}
	u, err := url.Parse(address)
	if err != nil {
		return target, fmt.Errorf("invalid URL: %w", err)
	}
	switch {
	case u.Scheme != "http" && u.Scheme != "https":
		return target, fmt.Errorf("unsupported scheme %q: use http or https", u.Scheme)
	case u.Hostname() == "":
		return target, errors.New("the URL has no host")
	case u.User != nil:
		return target, errors.New("the URL must not contain a user name or password")
	}
	if u.Path == "" {
		u.Path = "/"
	}
	u.Fragment = ""
	target.URL = u
	return target, nil
}

func newPrinter(out io.Writer, color string) Printer {
	printer := Printer{Out: out, Width: 100, Color: color == "always"}
	if file, ok := out.(*os.File); ok {
		if width := terminalWidth(file); width > 0 {
			printer.Width = min(max(width, 60), 140)
			if color == "auto" {
				printer.Color = os.Getenv("NO_COLOR") == "" && os.Getenv("TERM") != "dumb"
			}
		}
	}
	return printer
}
