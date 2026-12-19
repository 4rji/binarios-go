package main

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// Kind is the part of a site a signal was read from.
type Kind string

const (
	KindHeader Kind = "header"
	KindCookie Kind = "cookie" // the name only, never the value
	KindMeta   Kind = "meta"
	KindTitle  Kind = "title"
	KindAsset  Kind = "asset" // a script, stylesheet, image, or frame URL
	KindBody   Kind = "body"
	KindCert   Kind = "certificate"
	KindDNS    Kind = "dns"
)

// Origin is the response a signal came from. The empty origin is the page itself.
type Origin string

const (
	OriginRedirect  Origin = "redirect"
	OriginPort80    Origin = "port 80"
	OriginErrorPage Origin = "error page"
)

// Signal is one observation that may identify a technology.
type Signal struct {
	Kind   Kind
	Name   string
	Value  string
	Origin Origin
}

// Tech is one identified technology and the evidence for it.
type Tech struct {
	Category string
	Name     string
	Version  string
	Evidence []string
}

func (t Tech) String() string {
	return strings.TrimSpace(t.Name + " " + t.Version)
}

// Identify matches the signals against the signatures. Evidence for the same
// technology is merged, and the result follows categoryOrder.
func Identify(signals []Signal) []Tech {
	var techs []Tech
	for _, signal := range signals {
		for _, candidate := range signatures {
			version, snippet, ok := candidate.match(signal)
			if !ok {
				continue
			}
			i := slices.IndexFunc(techs, func(t Tech) bool {
				return t.Category == candidate.category && t.Name == candidate.name
			})
			if i < 0 {
				techs = append(techs, Tech{Category: candidate.category, Name: candidate.name})
				i = len(techs) - 1
			}
			if techs[i].Version == "" {
				techs[i].Version = version
			}
			evidence := signal.describe(snippet)
			if !slices.ContainsFunc(techs[i].Evidence, func(known string) bool {
				// One URL is enough: a page can load dozens from the same place.
				return known == evidence || signal.Kind == KindAsset && strings.HasPrefix(known, urlEvidence)
			}) {
				techs[i].Evidence = append(techs[i].Evidence, evidence)
			}
		}
	}
	slices.SortStableFunc(techs, func(a, b Tech) int {
		return slices.Index(categoryOrder, a.Category) - slices.Index(categoryOrder, b.Category)
	})
	return techs
}

// match returns the version and the text that matched.
func (s signature) match(signal Signal) (version, snippet string, ok bool) {
	if s.kind != signal.Kind || (s.key != "" && !strings.EqualFold(s.key, signal.Name)) {
		return "", "", false
	}
	if s.pattern == nil {
		return "", "", true
	}
	text := signal.Value
	if signal.Kind == KindCookie {
		text = signal.Name
	}
	groups := s.pattern.FindStringSubmatch(text)
	if groups == nil {
		return "", "", false
	}
	for _, group := range groups[1:] {
		if group != "" {
			version = strings.TrimRight(group, ".")
			break
		}
	}
	return version, groups[0], true
}

const urlEvidence = "URL: "

func (s Signal) describe(snippet string) string {
	var text string
	switch s.Kind {
	case KindHeader:
		text = s.Name + ": " + shorten(s.Value, 80)
	case KindCookie:
		text = "cookie " + s.Name
	case KindMeta:
		text = "meta " + s.Name + ": " + shorten(s.Value, 80)
	case KindBody:
		text = "HTML: " + shorten(snippet, 60)
	case KindAsset:
		text = urlEvidence + shorten(s.Value, 80)
	case KindDNS:
		text = "DNS: " + shorten(s.Value, 80)
	default:
		text = string(s.Kind) + ": " + shorten(s.Value, 80)
	}
	if s.Origin != "" {
		text += " (" + string(s.Origin) + ")"
	}
	return text
}

// http11Servers answer an HTTP/1.1 request with HTTP/1.1.
var http11Servers = []string{
	"Microsoft IIS", "nginx", "OpenResty", "Apache httpd", "Apache Tomcat", "LiteSpeed", "Jetty", "Kestrel",
}

// RFC 9110, section 7.6.3: each Via entry starts with the protocol version of
// the message the proxy received, so in a response it is the backend's version.
var viaHTTP10 = regexp.MustCompile(`^(?:HTTP/)?1\.0\s+(\S+?),?(?:\s|$)`)

// Contradictions reports signals that do not fit together: a hidden proxy, a
// second server, or a site that imitates another product.
func Contradictions(signals []Signal, techs []Tech) []string {
	var result []string
	for _, via := range signals {
		if via.Kind != KindHeader || !strings.EqualFold(via.Name, "Via") {
			continue
		}
		proxy := viaHTTP10.FindStringSubmatch(via.Value)
		if proxy == nil {
			continue
		}
		for _, server := range signals {
			if server.Kind != KindHeader || !strings.EqualFold(server.Name, "Server") || server.Origin != via.Origin {
				continue
			}
			for _, tech := range Identify([]Signal{server}) {
				warning := fmt.Sprintf("\"Via: %s\" means the server behind %s answered with HTTP/1.0, but %s answers with HTTP/1.1. The Server header may be fake.",
					shorten(via.Value, 60), proxy[1], tech)
				if slices.Contains(http11Servers, tech.Name) && !slices.Contains(result, warning) {
					result = append(result, warning)
				}
			}
		}
	}
	var servers []string
	for _, tech := range techs {
		if tech.Category == catServer {
			servers = append(servers, fmt.Sprintf("%s [%s]", tech, tech.Evidence[0]))
		}
	}
	if len(servers) > 1 {
		result = append(result, "The site shows more than one web server: "+strings.Join(servers, ", ")+". There is a proxy in front, or one of them is imitated.")
	}
	return result
}

// shorten collapses whitespace and limits text to max characters.
func shorten(text string, max int) string {
	runes := []rune(strings.Join(strings.Fields(text), " "))
	if len(runes) <= max {
		return string(runes)
	}
	return string(runes[:max-1]) + "…"
}
