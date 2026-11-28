package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const (
	vtURL   = "https://www.virustotal.com/api/v3/ip_addresses/"
	geoURL  = "http://ip-api.com/json/"
	timeout = 8 * time.Second
	sleepVT = 15 * time.Second
)

type geoResp struct {
	Status  string `json:"status"`
	City    string `json:"city"`
	Country string `json:"country"`
}

func getGeo(client *http.Client, url string) (city, country string) {
	city, country = "Desconocida", "Desconocido"
	resp, err := client.Get(url)
	if err != nil {
		return
	}
	defer resp.Body.Close()
	var g geoResp
	if resp.StatusCode == http.StatusOK && json.NewDecoder(resp.Body).Decode(&g) == nil && strings.EqualFold(g.Status, "success") {
		if g.City != "" {
			city = g.City
		}
		if g.Country != "" {
			country = g.Country
		}
	}
	return
}

func vtHTTP(client *http.Client, url, key string) (io.ReadCloser, error) {
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("x-apikey", key)
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("VirusTotal HTTP %d", resp.StatusCode)
	}
	return resp.Body, nil
}

func vtCurl(url, key string) (io.ReadCloser, error) {
	cmd := exec.Command("curl", "--disable", "--silent", "--show-error",
		"--max-time", fmt.Sprint(int(timeout.Seconds())), "--header", "@-",
		"--write-out", "\n%{http_code}", url)
	cmd.Stdin = strings.NewReader("x-apikey: " + key + "\n")
	out, err := cmd.Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return nil, fmt.Errorf("curl: %w: %s", err, bytes.TrimSpace(exit.Stderr))
		}
		return nil, err
	}
	i := bytes.LastIndexByte(out, '\n')
	if i < 0 {
		return nil, errors.New("curl returned no HTTP status")
	}
	if status := string(out[i+1:]); status != "200" {
		return nil, fmt.Errorf("VirusTotal HTTP %s", status)
	}
	return io.NopCloser(bytes.NewReader(out[:i])), nil
}

type checker struct {
	client                     *http.Client
	key, mode, vtBase, geoBase string
	color                      bool
}

func terminalColor(f *os.File) bool {
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0 && os.Getenv("TERM") != "dumb" && os.Getenv("NO_COLOR") == ""
}

func paint(enabled bool, code, text string) string {
	if enabled {
		return "\x1b[" + code + "m" + text + "\x1b[0m"
	}
	return text
}

func (c checker) lookup(ip string) (string, error) {
	var body io.ReadCloser
	var err error
	if c.mode == "curl" {
		body, err = vtCurl(c.vtBase+ip, c.key)
	} else {
		body, err = vtHTTP(c.client, c.vtBase+ip, c.key)
	}
	if err != nil {
		return "", err
	}
	defer body.Close()

	var v struct {
		Data struct {
			Attributes struct {
				Stats struct {
					Malicious  *int `json:"malicious"`
					Suspicious *int `json:"suspicious"`
				} `json:"last_analysis_stats"`
			} `json:"attributes"`
		} `json:"data"`
	}
	if err := json.NewDecoder(body).Decode(&v); err != nil {
		return "", err
	}
	stats := v.Data.Attributes.Stats
	if stats.Malicious == nil || stats.Suspicious == nil {
		return "", errors.New("VirusTotal returned incomplete analysis statistics")
	}
	malicious := paint(c.color && *stats.Malicious > 0, "31", fmt.Sprintf("%d maliciosos", *stats.Malicious))
	suspicious := paint(c.color && *stats.Suspicious > 0, "33", fmt.Sprintf("%d sospechosos", *stats.Suspicious))
	line := fmt.Sprintf("%s → %s / %s", paint(c.color, "36", ip), malicious, suspicious)
	if c.mode == "geo" {
		city, country := getGeo(c.client, c.geoBase+ip)
		line += fmt.Sprintf(" → %s, %s", city, country)
	}
	return line, nil
}

func (c checker) process(arg string) error {
	if !strings.HasSuffix(strings.ToLower(arg), ".txt") {
		ip := strings.TrimSpace(arg)
		if net.ParseIP(ip) == nil {
			return fmt.Errorf("%s → IP inválida", ip)
		}
		line, err := c.lookup(ip)
		if err != nil {
			return fmt.Errorf("%s → %w", ip, err)
		}
		fmt.Println(line)
		return nil
	}
	f, err := os.Open(arg)
	if err != nil {
		return err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	var next time.Time
	failures := 0
	for sc.Scan() {
		ip := strings.TrimSpace(sc.Text())
		if ip == "" {
			continue
		}
		if net.ParseIP(ip) == nil {
			fmt.Fprintf(os.Stderr, "%s → IP inválida\n", ip)
			failures++
			continue
		}
		time.Sleep(time.Until(next))
		line, err := c.lookup(ip)
		next = time.Now().Add(sleepVT)
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s → %v\n", ip, err)
			failures++
			continue
		}
		fmt.Println(line)
	}
	if err := sc.Err(); err != nil {
		return err
	}
	if failures > 0 {
		return fmt.Errorf("entradas con error: %d", failures)
	}
	return nil
}

func printUsage(out *os.File) {
	name := filepath.Base(os.Args[0])
	color := terminalColor(out)
	heading := func(s string) string { return paint(color, "1;36", s) }
	fmt.Fprintf(out, "%s\nLook up IPv4 or IPv6 reputation in VirusTotal.\n\n", heading("VirusTotal IP lookup"))
	fmt.Fprintf(out, "%s\n  %s [-mode vt|geo|curl] <IP or .txt file>\n  %s -h\n\n", heading("Usage"), name, name)
	fmt.Fprintf(out, "%s\n", heading("Modes"))
	fmt.Fprintln(out, "  vt     Query VirusTotal directly (default).")
	fmt.Fprintln(out, "  geo    Also send the IP to ip-api.com over HTTP for city and country.")
	fmt.Fprintln(out, "  curl   Query VirusTotal using the installed curl executable.")
	fmt.Fprintf(out, "\n%s\n  Set VT_API_KEY to your VirusTotal API key before running a lookup.\n", heading("Environment"))
	fmt.Fprintf(out, "\n%s\n  %s 1.1.1.1\n  %s -mode geo 2606:4700:4700::1111\n  %s -mode curl ips.txt\n", heading("Examples"), name, name, name)
	fmt.Fprintln(out, "  Use one IP per line in a .txt file.")
}

func main() {
	mode := flag.String("mode", "vt", "Lookup mode: vt, geo, or curl")
	var help bool
	flag.BoolVar(&help, "h", false, "Show usage")
	flag.BoolVar(&help, "help", false, "Show usage")
	flag.Usage = func() { printUsage(os.Stderr) }
	flag.Parse()
	if len(os.Args) == 1 || help {
		printUsage(os.Stdout)
		return
	}
	if flag.NArg() != 1 || (*mode != "vt" && *mode != "geo" && *mode != "curl") {
		flag.Usage()
		os.Exit(2)
	}
	key := os.Getenv("VT_API_KEY")
	if strings.TrimSpace(key) == "" || strings.ContainsAny(key, "\r\n") {
		fmt.Fprintln(os.Stderr, "Error: VT_API_KEY ausente o inválida.")
		os.Exit(1)
	}
	client := &http.Client{Timeout: timeout, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	c := checker{client: client, key: key, mode: *mode, vtBase: vtURL, geoBase: geoURL, color: terminalColor(os.Stdout)}
	if err := c.process(flag.Arg(0)); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
