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

// run returns 0 on success, 1 when the site cannot be read, and 2 on bad usage.
func run(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("webid", flag.ContinueOnError)
	flags.SetOutput(stderr)
	color := flags.String("color", "auto", "use color: auto, always, or never")
	save := flags.Bool("d", false, "save the report to a file named after the host, like > host")
	onlyPage := flags.Bool("only-page", false, "request only the page: skip the favicon, port 80, and unknown-path requests")
	timeout := flags.Duration("timeout", 10*time.Second, "time limit for each request")
	userAgent := flags.String("ua", defaultUserAgent, "User-Agent to send")
	flags.Usage = func() {
		fmt.Fprintln(stderr, "Usage: webid [options] URL\n\nShows how a website identifies itself.\n\nOptions:")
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
	target, err := parseTarget(addresses[0])
	if err != nil {
		fmt.Fprintln(stderr, "webid:", err)
		return 2
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	report, err := Collect(ctx, NewFetcher(*timeout, *userAgent), target, *onlyPage)
	if err != nil {
		fmt.Fprintf(stderr, "webid: cannot read %s: %s\n", target.URL.Host, clean(err.Error()))
		return 1
	}
	if !*save {
		report.Print(newPrinter(stdout, *color))
		return 0
	}

	// Like "webid URL > host": a file in the current directory, created or
	// overwritten, and no color unless -color always asks for it.
	name := target.URL.Hostname()
	file, err := os.Create(name)
	if err != nil {
		fmt.Fprintln(stderr, "webid:", err)
		return 1
	}
	report.Print(newPrinter(file, *color))
	if err := file.Close(); err != nil {
		fmt.Fprintln(stderr, "webid:", err)
		return 1
	}
	fmt.Fprintln(stderr, "webid: saved", name)
	return 0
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
