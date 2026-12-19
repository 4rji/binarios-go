package main

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
)

// Report is everything collected about one site.
type Report struct {
	Page *Page
	Doc  Document
	DNS  DNSInfo
	Cert *CertInfo

	// The extra requests; nil when skipped.
	Icon      *Probe
	Port80    *Probe
	ErrorPage *Probe

	Signals  []Signal
	Techs    []Tech
	Warnings []string
}

// Probe is one extra request and how it ended.
type Probe struct {
	URL  *url.URL
	Page *Page
	Err  error
}

type DNSInfo struct {
	CNAME     string
	Addresses []string
	Names     []string // reverse DNS
}

type CertInfo struct {
	Leaf   *x509.Certificate
	Host   string
	Verify error
}

// Collect requests the page and, unless onlyPage is set, its favicon, the
// plain HTTP port, and one path that does not exist.
func Collect(ctx context.Context, fetcher *Fetcher, target Target, onlyPage bool) (*Report, error) {
	report := &Report{}
	page, err := fetcher.Get(ctx, target.URL, true)
	// Plain HTTP is a second try only when HTTPS could not be reached at all.
	// Once a connection was made, or the user interrupted, the error stands.
	var unreachable *connectError
	if target.Guessed && errors.As(err, &unreachable) && ctx.Err() == nil {
		plain := *target.URL
		plain.Scheme = "http"
		httpsError := err
		if page, err = fetcher.Get(ctx, &plain, true); err != nil {
			return nil, fmt.Errorf("https: %v; http: %w", httpsError, err)
		}
		target.URL = &plain
		report.Warnings = append(report.Warnings, fmt.Sprintf("HTTPS failed (%v), so plain HTTP was used.", httpsError))
	}
	if err != nil {
		return nil, err
	}
	report.Page = page
	report.Doc = parseDocument(page.Body)
	if page.TLS != nil && len(page.TLS.PeerCertificates) > 0 {
		report.Cert = verify(page.TLS, page.URL.Hostname())
	}

	var group sync.WaitGroup
	group.Go(func() { report.DNS = lookup(ctx, page) })
	if !onlyPage {
		probe := func(u *url.URL, follow bool) *Probe {
			result := &Probe{URL: u}
			group.Go(func() { result.Page, result.Err = fetcher.Get(ctx, u, follow) })
			return result
		}
		if icon, err := page.URL.Parse(cmp.Or(report.Doc.Icon, "/favicon.ico")); err == nil && icon.Host != "" {
			report.Icon = probe(icon, true)
		}
		if target.URL.Scheme == "https" && (target.URL.Port() == "" || target.URL.Port() == "443") {
			host := strings.TrimSuffix(target.URL.Host, ":443")
			report.Port80 = probe(&url.URL{Scheme: "http", Host: host, Path: "/"}, false)
		}
		report.ErrorPage = probe(&url.URL{
			Scheme: target.URL.Scheme, Host: target.URL.Host, Path: "/webid-" + strings.ToLower(rand.Text()[:10]),
		}, true)
	}
	group.Wait()

	report.Signals = report.signals()
	report.Techs = Identify(report.Signals)
	report.Warnings = append(report.Warnings, report.findWarnings()...)
	return report, nil
}

func (r *Report) findWarnings() []string {
	result := Contradictions(r.Signals, r.Techs)
	if r.Page.Code >= 400 {
		result = append(result, fmt.Sprintf("The page answered %s, so this may describe an error or block page instead of the real site.", r.Page.Status))
	}
	if r.Cert != nil && r.Cert.Verify != nil {
		result = append(result, fmt.Sprintf("The certificate is not trusted: %v.", r.Cert.Verify))
	}
	if p := r.ErrorPage; p != nil && p.Err == nil && p.Page.Code == http.StatusOK && len(p.Page.Hops) == 0 {
		result = append(result, "An unknown path returned 200 instead of 404: a single-page app, a catch-all rule, or a decoy.")
	}
	return result
}

// signals lists every observation once. The page comes first, so a signal that
// other responses repeat is credited to the page.
func (r *Report) signals() []Signal {
	var result []Signal
	add := func(origin Origin, kind Kind, name, value string) {
		signal := Signal{Kind: kind, Name: name, Value: value, Origin: origin}
		if !slices.ContainsFunc(result, func(s Signal) bool {
			return s.Kind == kind && s.Name == name && s.Value == value
		}) {
			result = append(result, signal)
		}
	}
	addHeaders := func(origin Origin, header http.Header) {
		for _, name := range slices.Sorted(maps.Keys(header)) {
			if name == "Set-Cookie" {
				continue
			}
			for _, value := range header[name] {
				add(origin, KindHeader, name, value)
			}
		}
	}
	addPage := func(origin Origin, page *Page, doc Document) {
		addHeaders(origin, page.Header)
		for _, cookie := range page.Cookies {
			add(origin, KindCookie, cookie.Name, "")
		}
		for _, meta := range doc.Metas {
			add(origin, KindMeta, meta.Name, meta.Content)
		}
		if doc.Title != "" {
			add(origin, KindTitle, "", doc.Title)
		}
		for _, asset := range doc.Assets {
			add(origin, KindAsset, "", asset)
		}
		add(origin, KindBody, "", string(page.Body))
	}

	addPage("", r.Page, r.Doc)
	if r.Cert != nil {
		add("", KindCert, "", r.Cert.Leaf.Subject.String())
		add("", KindCert, "", r.Cert.Leaf.Issuer.String())
	}
	for _, name := range append([]string{r.DNS.CNAME}, r.DNS.Names...) {
		if name != "" {
			add("", KindDNS, "", name)
		}
	}
	for _, hop := range r.Page.Hops {
		addHeaders(OriginRedirect, hop.Header)
	}
	if p := r.Port80; p != nil && p.Err == nil {
		addPage(OriginPort80, p.Page, parseDocument(p.Page.Body))
	}
	if p := r.ErrorPage; p != nil && p.Err == nil {
		addPage(OriginErrorPage, p.Page, parseDocument(p.Page.Body))
	}
	return result
}

func verify(state *tls.ConnectionState, host string) *CertInfo {
	// ServerName is the name as sent, in ASCII for international domains.
	info := &CertInfo{Leaf: state.PeerCertificates[0], Host: cmp.Or(state.ServerName, host)}
	intermediates := x509.NewCertPool()
	for _, cert := range state.PeerCertificates[1:] {
		intermediates.AddCert(cert)
	}
	_, info.Verify = info.Leaf.Verify(x509.VerifyOptions{DNSName: info.Host, Intermediates: intermediates})
	return info
}

func lookup(ctx context.Context, page *Page) DNSInfo {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	var info DNSInfo
	host := page.URL.Hostname()
	if net.ParseIP(host) != nil {
		info.Addresses = []string{host}
	} else {
		if page.TLS != nil && page.TLS.ServerName != "" {
			host = page.TLS.ServerName
		}
		info.Addresses, _ = net.DefaultResolver.LookupHost(ctx, host)
		if cname, err := net.DefaultResolver.LookupCNAME(ctx, host); err == nil && !strings.EqualFold(strings.TrimSuffix(cname, "."), host) {
			info.CNAME = strings.TrimSuffix(cname, ".")
		}
	}
	// One address is enough to learn who runs the network: use the one that answered.
	if remote, _, err := net.SplitHostPort(page.Remote); err == nil {
		names, _ := net.DefaultResolver.LookupAddr(ctx, remote)
		for _, name := range names {
			info.Names = append(info.Names, strings.TrimSuffix(name, "."))
		}
	}
	return info
}
