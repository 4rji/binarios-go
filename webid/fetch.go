package main

import (
	"compress/gzip"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptrace"
	"net/url"
	"slices"
	"strings"
	"time"
)

const (
	maxRedirects = 10
	maxBody      = 4 << 20
)

var errTooManyRedirects = fmt.Errorf("stopped after %d redirects", maxRedirects)

// connectError means the first request never got a connection: the port is
// closed or filtered, or the TLS handshake failed.
type connectError struct{ err error }

func (e *connectError) Error() string { return e.err.Error() }
func (e *connectError) Unwrap() error { return e.err }

// Hop is one redirect that was followed.
type Hop struct {
	URL      *url.URL
	Status   string
	Location string
	Header   http.Header
}

// Page is the response a URL ends at.
type Page struct {
	URL       *url.URL
	Code      int
	Status    string
	Proto     string
	Header    http.Header
	Cookies   []*http.Cookie // from every hop; values are blanked
	Body      []byte
	BodyError error
	Remote    string
	TLS       *tls.ConnectionState
	Duration  time.Duration
	Hops      []Hop
}

// Fetcher sends plain GET requests and nothing else.
type Fetcher struct {
	client    *http.Client
	userAgent string
}

func NewFetcher(timeout time.Duration, userAgent string) *Fetcher {
	jar, _ := cookiejar.New(nil) // never fails without options
	return &Fetcher{
		userAgent: userAgent,
		client: &http.Client{
			Timeout: timeout,
			Jar:     jar,
			Transport: &http.Transport{
				Proxy:       http.ProxyFromEnvironment,
				DialContext: (&net.Dialer{Timeout: timeout}).DialContext,
				// A bad certificate is something to report, not a reason to stop.
				// describeTLS verifies the chain and the host name separately.
				TLSClientConfig:   &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS10},
				ForceAttemptHTTP2: true,
			},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

// Get requests u. With follow it goes through redirects to the final page.
func (f *Fetcher) Get(ctx context.Context, u *url.URL, follow bool) (*Page, error) {
	page := &Page{URL: u}
	for {
		if err := f.getOne(ctx, page); err != nil {
			if page.Remote == "" && len(page.Hops) == 0 {
				return nil, &connectError{err}
			}
			return nil, err
		}
		location := page.Header.Get("Location")
		if !follow || location == "" || page.Code < 300 || page.Code > 399 {
			return page, nil
		}
		next, err := page.URL.Parse(location)
		if err != nil || (next.Scheme != "http" && next.Scheme != "https") || next.Host == "" {
			return page, nil // not a web address: the redirect itself is the page
		}
		if len(page.Hops) == maxRedirects {
			return nil, errTooManyRedirects
		}
		page.Hops = append(page.Hops, Hop{URL: page.URL, Status: page.Status, Location: location, Header: page.Header})
		page.URL = next
	}
}

// getOne requests page.URL and stores the response in page.
func (f *Fetcher) getOne(ctx context.Context, page *Page) error {
	page.Remote = ""
	trace := &httptrace.ClientTrace{GotConn: func(info httptrace.GotConnInfo) {
		page.Remote = info.Conn.RemoteAddr().String()
	}}
	request, err := http.NewRequestWithContext(httptrace.WithClientTrace(ctx, trace), http.MethodGet, page.URL.String(), nil)
	if err != nil {
		return err
	}
	request.Header.Set("User-Agent", f.userAgent)
	request.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
	// Asking for gzip explicitly keeps Content-Encoding in the response; the
	// transport removes it when it decompresses on its own.
	request.Header.Set("Accept-Encoding", "gzip")

	start := time.Now()
	response, err := f.client.Do(request)
	if err != nil {
		var urlError *url.Error
		if errors.As(err, &urlError) {
			return urlError.Err
		}
		return err
	}
	defer response.Body.Close()
	page.Duration = time.Since(start)
	page.Code = response.StatusCode
	page.Status = strings.TrimSpace(response.Status)
	page.Proto = strings.TrimSuffix(response.Proto, ".0")
	if response.ProtoMajor == 1 {
		page.Proto = response.Proto
	}
	page.Header = response.Header
	page.TLS = response.TLS
	for _, cookie := range response.Cookies() {
		cookie.Value, cookie.Raw = "", ""
		page.Cookies = slices.DeleteFunc(page.Cookies, func(c *http.Cookie) bool { return c.Name == cookie.Name })
		page.Cookies = append(page.Cookies, cookie)
	}

	var body io.Reader = response.Body
	if strings.EqualFold(response.Header.Get("Content-Encoding"), "gzip") {
		if zipped, err := gzip.NewReader(response.Body); err == nil {
			body = zipped
		}
	}
	page.Body, page.BodyError = io.ReadAll(io.LimitReader(body, maxBody))
	return nil
}
