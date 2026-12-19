package main

import (
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
)

const faviconBytes = "\x00\x00\x01\x00hello"

// decoy answers like a Python backend that pretends to be IIS behind Caddy.
type decoy struct {
	mu       sync.Mutex
	requests []string
}

func (d *decoy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	d.mu.Lock()
	d.requests = append(d.requests, r.Method+" "+r.URL.Path)
	d.mu.Unlock()
	h := w.Header()
	h.Set("Server", "Microsoft-IIS/10.0")
	h.Set("Via", "1.0 Caddy")
	h.Set("X-Powered-By", "ASP.NET")
	h.Set("X-AspNet-Version", "4.0.30319")
	switch r.URL.Path {
	case "/":
		http.SetCookie(w, &http.Cookie{Name: "hop", Value: "topsecret1"})
		http.Redirect(w, r, "/home", http.StatusFound)
	case "/home":
		h.Set("Content-Type", "text/html")
		http.SetCookie(w, &http.Cookie{Name: "ASP.NET_SessionId", Value: "topsecret2", HttpOnly: true})
		h.Set("Content-Encoding", "gzip")
		zw := gzip.NewWriter(w)
		fmt.Fprint(zw, `<html lang="en"><head><title>Employee &amp; Partner Portal</title>
			<meta content="AcmeGen 2.1" name="generator"><link rel="shortcut icon" href="/fav.ico">
			<script src="/js/jquery-3.6.0.min.js"></script></head><body><input type=password></body></html>`)
		zw.Close()
	case "/fav.ico":
		h.Set("Content-Type", "image/x-icon")
		io.WriteString(w, faviconBytes)
	default:
		w.WriteHeader(http.StatusNotFound)
		io.WriteString(w, "<title>Error response</title><p>Error code explanation: 404 - Nothing matches the given URI.</p>")
	}
}

func runTool(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr strings.Builder
	code := run(args, &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func TestRunReportsHowTheSiteIdentifiesItself(t *testing.T) {
	d := &decoy{}
	server := httptest.NewTLSServer(d)
	defer server.Close()

	code, out, errOut := runTool(t, server.URL, "-color", "never")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	for _, want := range []string{
		"Microsoft IIS 10.0", "ASP.NET 4.0.30319", "Caddy", "jQuery 3.6.0", // identification
		"Employee & Partner Portal", "AcmeGen 2.1", "/home", "302", // page and redirect
		"TLS 1.3", "Content-Encoding", "gzip", // connection and raw headers
		"Python http.server", "HTTP/1.0", // contradictions
		"http.favicon.hash:" + fmt.Sprint(shodanHash([]byte(faviconBytes))),
		"ASP.NET_SessionId",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q", want)
		}
	}
	if strings.Contains(out, "topsecret") {
		t.Error("output contains a cookie value")
	}
	for _, request := range d.requests {
		if !strings.HasPrefix(request, "GET ") {
			t.Errorf("sent %q, want only GET", request)
		}
	}
	if t.Failed() {
		t.Log(out)
	}
}

func TestRunOnlyPageSendsNoExtraRequests(t *testing.T) {
	d := &decoy{}
	server := httptest.NewTLSServer(d)
	defer server.Close()
	if code, _, errOut := runTool(t, "-only-page", server.URL); code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	if got := strings.Join(d.requests, ","); got != "GET /,GET /home" {
		t.Fatalf("requests = %s", got)
	}
}

func TestRunFallsBackToHTTPWhenSchemeIsOmitted(t *testing.T) {
	server := httptest.NewServer(&decoy{})
	defer server.Close()
	code, out, errOut := runTool(t, strings.TrimPrefix(server.URL, "http://"))
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	if !strings.Contains(out, "http://127.0.0.1") {
		t.Errorf("final URL missing: %s", out)
	}
}

func TestRunDoesNotDowngradeAnExplicitHTTPSURL(t *testing.T) {
	server := httptest.NewServer(&decoy{})
	defer server.Close()
	if code, _, _ := runTool(t, strings.Replace(server.URL, "http://", "https://", 1)); code != 1 {
		t.Fatalf("exit %d, want 1", code)
	}
}

func TestRunStopsRedirectLoops(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		http.Redirect(w, r, "/again", http.StatusFound)
	}))
	defer server.Close()
	code, _, errOut := runTool(t, "-only-page", server.URL)
	if code != 1 || !strings.Contains(errOut, "redirect") {
		t.Fatalf("exit %d, stderr %q", code, errOut)
	}
	if requests != maxRedirects+1 {
		t.Errorf("sent %d requests, want %d", requests, maxRedirects+1)
	}
}

func TestRunDSavesTheReportToAFileNamedAfterTheHost(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile("127.0.0.1", []byte("old content\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewTLSServer(&decoy{})
	defer server.Close()

	code, out, errOut := runTool(t, "-d", server.URL)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	if out != "" {
		t.Errorf("stdout = %q, want nothing", out)
	}
	if !strings.Contains(errOut, "127.0.0.1") {
		t.Errorf("stderr %q does not name the file", errOut)
	}
	saved, err := os.ReadFile("127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	report := string(saved)
	if !strings.Contains(report, "Microsoft IIS 10.0") || strings.Contains(report, "old content") {
		t.Errorf("file is not the new report:\n%s", report)
	}
	if strings.Contains(report, "\x1b[") {
		t.Error("file contains color codes")
	}
}

func TestRunDDoesNotCreateAFileWhenTheSiteCannotBeRead(t *testing.T) {
	t.Chdir(t.TempDir())
	server := httptest.NewServer(&decoy{})
	defer server.Close()
	if code, _, _ := runTool(t, "-d", strings.Replace(server.URL, "http://", "https://", 1)); code != 1 {
		t.Fatalf("exit %d, want 1", code)
	}
	if _, err := os.Stat("127.0.0.1"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("file exists after a failed run: %v", err)
	}
}

func TestRunWarnsWhenUnknownPathsReturn200(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "<title>App</title>")
	}))
	defer server.Close()
	_, out, _ := runTool(t, server.URL)
	if !strings.Contains(out, "unknown path returned 200") {
		t.Fatalf("no catch-all warning: %s", out)
	}
}

func TestRunRejectsBadUsage(t *testing.T) {
	for _, args := range [][]string{{}, {"a.test", "b.test"}, {"ftp://a.test"}, {"https://"}, {"a.test", "-color", "blue"}} {
		if code, _, errOut := runTool(t, args...); code != 2 || errOut == "" {
			t.Errorf("run(%q) = %d, stderr %q; want exit 2 with a message", args, code, errOut)
		}
	}
}

func TestShodanHashKnownVector(t *testing.T) {
	if got := shodanHash([]byte("hello")); got != 1155597304 {
		t.Fatalf("shodanHash(hello) = %d, want 1155597304", got)
	}
}

func TestRunDoesNotFallBackWhenHTTPSFailsAfterConnecting(t *testing.T) {
	// HTTPS works here, but the page redirects to a port nobody listens on.
	// Retrying over plain HTTP would report a different site.
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, closed.URL, http.StatusFound)
	}))
	defer server.Close()
	code, out, errOut := runTool(t, "-only-page", strings.TrimPrefix(server.URL, "https://"))
	if code != 1 || out != "" || strings.Contains(errOut, "http:") {
		t.Fatalf("exit %d, stdout %q, stderr %q; want the HTTPS error and no HTTP attempt", code, out, errOut)
	}
}
