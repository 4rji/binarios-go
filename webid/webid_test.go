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

// TestMain runs the tests in an empty directory, so the reports that run saves
// do not land next to the sources.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "webid-test")
	if err == nil {
		err = os.Chdir(dir)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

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

func TestRunSavesTheReportToHostMD(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile("127.0.0.1.md", []byte("old content\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewTLSServer(&decoy{})
	defer server.Close()

	code, out, errOut := runTool(t, "-color", "always", server.URL)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	if !strings.Contains(out, "Microsoft IIS 10.0") {
		t.Errorf("the report is not shown: %q", out)
	}
	if !strings.Contains(errOut, "saved 127.0.0.1.md") {
		t.Errorf("stderr %q does not name the file", errOut)
	}
	saved, err := os.ReadFile("127.0.0.1.md")
	if err != nil {
		t.Fatal(err)
	}
	report := string(saved)
	if !strings.HasPrefix(report, "# 127.0.0.1\n") || !strings.Contains(report, "\n```text\n╭─ SITE") ||
		!strings.HasSuffix(report, "╯\n```\n") {
		t.Errorf("file is not a Markdown report:\n%s", report)
	}
	if !strings.Contains(report, "Microsoft IIS 10.0") || strings.Contains(report, "old content") {
		t.Errorf("file is not the new report:\n%s", report)
	}
	if strings.Contains(report, "\x1b[") {
		t.Error("file contains color codes")
	}
}

func TestRunQSavesWithoutShowing(t *testing.T) {
	t.Chdir(t.TempDir())
	server := httptest.NewTLSServer(&decoy{})
	defer server.Close()
	code, out, errOut := runTool(t, "-q", "-only-page", server.URL)
	if code != 0 || out != "" {
		t.Fatalf("exit %d, stdout %q, stderr %q; want 0 and no output", code, out, errOut)
	}
	if _, err := os.Stat("127.0.0.1.md"); err != nil {
		t.Error(err)
	}
}

func TestRunNoSaveOnlyShows(t *testing.T) {
	t.Chdir(t.TempDir())
	server := httptest.NewTLSServer(&decoy{})
	defer server.Close()
	code, out, errOut := runTool(t, "-no-save", "-only-page", server.URL)
	if code != 0 || !strings.Contains(out, "Microsoft IIS 10.0") {
		t.Fatalf("exit %d, stderr %q; want 0 and the report", code, errOut)
	}
	if entries, _ := os.ReadDir("."); len(entries) != 0 {
		t.Errorf("-no-save wrote %v", entries)
	}
}

func TestRunDoesNotCreateAFileWhenTheSiteCannotBeRead(t *testing.T) {
	t.Chdir(t.TempDir())
	server := httptest.NewServer(&decoy{})
	defer server.Close()
	if code, _, _ := runTool(t, strings.Replace(server.URL, "http://", "https://", 1)); code != 1 {
		t.Fatalf("exit %d, want 1", code)
	}
	if entries, _ := os.ReadDir("."); len(entries) != 0 {
		t.Errorf("files exist after a failed run: %v", entries)
	}
}

func TestRunScansEveryTargetInAListFile(t *testing.T) {
	t.Chdir(t.TempDir())
	server := httptest.NewTLSServer(&decoy{})
	defer server.Close()
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	dead := "https://localhost:" + closed.URL[strings.LastIndex(closed.URL, ":")+1:]
	list := "# targets\n\n" + dead + "\r\nftp://bad.test\n  " + server.URL + "  # the decoy\n"
	if err := os.WriteFile("targets.txt", []byte(list), 0o644); err != nil {
		t.Fatal(err)
	}

	code, out, errOut := runTool(t, "-only-page", "targets.txt")
	if code != 1 {
		t.Fatalf("exit %d, want 1 because two targets failed: %s", code, errOut)
	}
	for _, want := range []string{"[1/3] " + dead, "cannot read localhost", "[2/3] ftp://bad.test", "unsupported scheme",
		"[3/3] " + server.URL, "saved 127.0.0.1.md", "read 1 of 3 sites; failed: " + dead + ", ftp://bad.test"} {
		if !strings.Contains(errOut, want) {
			t.Errorf("stderr lacks %q:\n%s", want, errOut)
		}
	}
	if !strings.Contains(out, "Microsoft IIS 10.0") {
		t.Errorf("the decoy's report is not shown: %s", out)
	}
	if _, err := os.Stat("127.0.0.1.md"); err != nil {
		t.Error(err)
	}
	if _, err := os.Stat("localhost.md"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a file was saved for the site that did not answer: %v", err)
	}
}

func TestRunRejectsAnEmptyListFile(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile("empty.txt", []byte("# nothing yet\n\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, _, errOut := runTool(t, "empty.txt"); code != 2 || !strings.Contains(errOut, "lists no domains") {
		t.Fatalf("exit %d, stderr %q; want 2 and a message", code, errOut)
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
	for _, args := range [][]string{{}, {"a.test", "b.test"}, {"ftp://a.test"}, {"https://"}, {"a.test", "-color", "blue"}, {"-q", "-no-save", "a.test"}} {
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
