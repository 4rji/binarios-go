package main

import (
	"cmp"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"
)

// Print writes the report as a series of tables.
func (r *Report) Print(p Printer) {
	p.Table("SITE", r.siteRows())
	p.Table("IDENTIFICATION", r.techRows())
	p.Table("WARNINGS", r.warningRows())
	headers := r.headerRows()
	p.Table(fmt.Sprintf("RESPONSE HEADERS (%d, ● identifies the site)", len(headers)), headers)
	p.Table("COOKIES (values hidden)", r.cookieRows())
	p.Table("TLS CERTIFICATE", r.tlsRows())
	p.Table("PAGE", r.pageRows())
	p.Table("OTHER RESPONSES", r.probeRows())
}

// Markdown is the report as a Markdown file: a heading, then the tables as plain
// text in a code block, so they look the same as in the terminal.
func (r *Report) Markdown(target Target, now time.Time) []byte {
	var tables strings.Builder
	r.Print(Printer{Out: &tables, Width: 100})
	// The fence must be longer than any run of backticks the site sent.
	longest, run := 0, 0
	for _, c := range tables.String() {
		if c == '`' {
			run++
			longest = max(longest, run)
		} else {
			run = 0
		}
	}
	fence := strings.Repeat("`", max(3, longest+1))
	return fmt.Appendf(nil, "# %s\n\nwebid %s, %s\n\n%stext\n%s%s\n",
		target.URL.Hostname(), target.URL, now.Format("2006-01-02 15:04 MST"), fence, tables.String(), fence)
}

func label(name, value string) Row { return styled(name, value, StyleNone) }

func styled(name, value string, style Style) Row {
	return Row{{Text: name, Style: StyleLabel}, {Text: value, Style: style}}
}

func statusStyle(code int) Style {
	switch code / 100 {
	case 2:
		return StyleGood
	case 3:
		return StyleLabel
	case 4:
		return StyleWarn
	}
	return StyleBad
}

func (r *Report) siteRows() []Row {
	page := r.Page
	var rows []Row
	for i, hop := range page.Hops {
		name := ""
		if i == 0 {
			name = "Redirects"
		}
		rows = append(rows, label(name, fmt.Sprintf("%s → %s (%s)", hop.URL, hop.Location, hop.Status)))
	}
	rows = append(rows,
		styled("URL", page.URL.String(), StyleStrong),
		styled("Status", page.Status, statusStyle(page.Code)),
		styled("Title", cmp.Or(r.Doc.Title, "(none)"), StyleStrong),
		label("Protocol", page.Proto),
		label("Connected to", page.Remote),
	)
	if len(r.DNS.Addresses) > 0 {
		rows = append(rows, label("Addresses", list(r.DNS.Addresses, 6, "\n")))
	}
	if r.DNS.CNAME != "" {
		rows = append(rows, label("CNAME", r.DNS.CNAME))
	}
	if len(r.DNS.Names) > 0 {
		rows = append(rows, label("Reverse DNS", list(r.DNS.Names, 3, "\n")))
	}
	return append(rows, label("Response time", page.Duration.Round(time.Millisecond).String()))
}

func (r *Report) techRows() []Row {
	var rows []Row
	previous := ""
	for _, tech := range r.Techs {
		category := tech.Category
		if category == previous {
			category = ""
		}
		previous = tech.Category
		rows = append(rows, Row{
			{Text: category, Style: StyleLabel},
			{Text: tech.String(), Style: StyleGood},
			{Text: list(tech.Evidence, 4, "\n"), Style: StyleDim},
		})
	}
	if len(rows) == 0 {
		rows = []Row{{{Text: "No known technology matched. Check the headers below.", Style: StyleWarn}}}
	}
	return rows
}

func (r *Report) warningRows() []Row {
	var rows []Row
	for _, warning := range r.Warnings {
		rows = append(rows, Row{{Text: "!", Style: StyleBad}, {Text: warning, Style: StyleWarn}})
	}
	return rows
}

func (r *Report) headerRows() []Row {
	var rows []Row
	for _, name := range slices.Sorted(maps.Keys(r.Page.Header)) {
		for _, value := range r.Page.Header[name] {
			if name == "Set-Cookie" {
				value = hideCookieValue(value)
			}
			if len(Identify([]Signal{{Kind: KindHeader, Name: name, Value: value}})) > 0 || name == "Server" || name == "Via" || name == "X-Powered-By" {
				rows = append(rows, Row{{Text: "● " + name, Style: StyleWarn}, {Text: value, Style: StyleWarn}})
			} else {
				rows = append(rows, label("  "+name, value))
			}
		}
	}
	return rows
}

// hideCookieValue keeps a cookie's name and attributes.
func hideCookieValue(cookie string) string {
	pair, attributes, found := strings.Cut(cookie, ";")
	name, _, _ := strings.Cut(pair, "=")
	if found {
		attributes = ";" + attributes
	}
	return name + "=<hidden>" + attributes
}

func (r *Report) cookieRows() []Row {
	var rows []Row
	for _, cookie := range r.Page.Cookies {
		// With the value blanked, String gives "name=; attributes".
		_, attributes, _ := strings.Cut(cookie.String(), "; ")
		rows = append(rows, label(cookie.Name, cmp.Or(attributes, "(no attributes)")))
	}
	return rows
}

func (r *Report) tlsRows() []Row {
	if r.Cert == nil {
		return nil
	}
	state, leaf := r.Page.TLS, r.Cert.Leaf
	sum := sha256.Sum256(leaf.Raw)
	trust := styled("Trust", "valid for "+r.Cert.Host, StyleGood)
	if r.Cert.Verify != nil {
		trust = styled("Trust", r.Cert.Verify.Error(), StyleBad)
	}
	days := int(time.Until(leaf.NotAfter).Hours() / 24)
	return []Row{
		label("Version", tls.VersionName(state.Version)),
		label("Cipher", tls.CipherSuiteName(state.CipherSuite)),
		label("Key exchange", state.CurveID.String()),
		label("ALPN", cmp.Or(state.NegotiatedProtocol, "(none)")),
		styled("Subject", cmp.Or(leaf.Subject.String(), "(empty)"), StyleStrong),
		styled("Issuer", leaf.Issuer.String(), StyleStrong),
		label("Names", cmp.Or(list(leaf.DNSNames, 10, ", "), "(none)")),
		label("Valid", fmt.Sprintf("%s to %s (%d days left)", leaf.NotBefore.Format(time.DateOnly), leaf.NotAfter.Format(time.DateOnly), days)),
		trust,
		label("SHA-256", hex.EncodeToString(sum[:])),
	}
}

func (r *Report) pageRows() []Row {
	size := fmt.Sprintf("%d bytes", len(r.Page.Body))
	if r.Page.BodyError != nil {
		size += fmt.Sprintf(" (incomplete: %v)", r.Page.BodyError)
	} else if len(r.Page.Body) == maxBody {
		size += " (cut at the limit)"
	}
	rows := []Row{label("Size", size)}
	if r.Doc.Lang != "" {
		rows = append(rows, label("Language", r.Doc.Lang))
	}
	for _, name := range []string{"generator", "application-name", "author", "description"} {
		for _, meta := range r.Doc.Metas {
			if meta.Name == name {
				style := StyleNone
				if name == "generator" || name == "application-name" {
					style = StyleWarn
				}
				rows = append(rows, styled("Meta "+name, meta.Content, style))
			}
		}
	}
	if r.Doc.Password {
		rows = append(rows, styled("Login form", "yes, the page has a password field", StyleWarn))
	}
	if len(r.Doc.Scripts) > 0 {
		rows = append(rows, label("Scripts", list(r.Doc.Scripts, 8, "\n")))
	}
	return rows
}

func (r *Report) probeRows() []Row {
	var rows []Row
	if p := r.Port80; p != nil {
		rows = append(rows, p.row("Port 80"))
	}
	if p := r.ErrorPage; p != nil {
		rows = append(rows, p.row("Unknown path"))
	}
	if p := r.Icon; p != nil {
		row := p.row("Favicon")
		if p.Err == nil && p.Page.Code == http.StatusOK {
			if isImage(p.Page.Header.Get("Content-Type"), p.Page.Body) {
				row = label("Favicon", fmt.Sprintf("%s\nShodan: http.favicon.hash:%d", p.URL, shodanHash(p.Page.Body)))
			} else {
				row = label("Favicon", p.URL.String()+"\nnot an image")
			}
		}
		rows = append(rows, row)
	}
	return rows
}

func (p *Probe) row(name string) Row {
	if p.Err != nil {
		return styled(name, fmt.Sprintf("%s\nno answer: %v", p.URL, p.Err), StyleDim)
	}
	lines := []string{p.URL.String(), p.Page.Status}
	if len(p.Page.Hops) > 0 {
		lines[1] += " after a redirect to " + p.Page.URL.String()
	} else if location := p.Page.Header.Get("Location"); location != "" {
		lines[1] += " → " + location
	}
	if server := p.Page.Header.Get("Server"); server != "" {
		lines = append(lines, "Server: "+server)
	}
	if title := parseDocument(p.Page.Body).Title; title != "" {
		lines = append(lines, "Title: "+title)
	}
	return label(name, strings.Join(lines, "\n"))
}

// list joins at most max items and says how many were left out.
func list(items []string, max int, separator string) string {
	if len(items) <= max {
		return strings.Join(items, separator)
	}
	return strings.Join(items[:max], separator) + separator + fmt.Sprintf("(+%d more)", len(items)-max)
}
