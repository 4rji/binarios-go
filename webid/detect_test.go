package main

import (
	"slices"
	"strings"
	"testing"
)

func find(techs []Tech, name string) *Tech {
	for i := range techs {
		if techs[i].Name == name {
			return &techs[i]
		}
	}
	return nil
}

func TestIdentifyRecognizesTechnologyAndVersion(t *testing.T) {
	cases := []struct {
		signal  Signal
		name    string
		version string
	}{
		{Signal{Kind: KindHeader, Name: "Server", Value: "Microsoft-IIS/10.0"}, "Microsoft IIS", "10.0"},
		{Signal{Kind: KindHeader, Name: "X-Aspnet-Version", Value: "4.0.30319"}, "ASP.NET", "4.0.30319"},
		{Signal{Kind: KindHeader, Name: "Via", Value: "1.0 Caddy"}, "Caddy", ""},
		{Signal{Kind: KindHeader, Name: "Server", Value: "nginx/1.24.0 (Ubuntu)"}, "nginx", "1.24.0"},
		{Signal{Kind: KindHeader, Name: "Server", Value: "nginx/1.24.0 (Ubuntu)"}, "Ubuntu", ""},
		{Signal{Kind: KindHeader, Name: "Server", Value: "Apache/2.4.58 (Debian) OpenSSL/3.0.11 PHP/8.2.7"}, "PHP", "8.2.7"},
		{Signal{Kind: KindHeader, Name: "Server", Value: "BaseHTTP/0.6 Python/3.12.1"}, "Python http.server", "3.12.1"},
		{Signal{Kind: KindHeader, Name: "X-Powered-By", Value: "PHP/8.1.2"}, "PHP", "8.1.2"},
		{Signal{Kind: KindHeader, Name: "Cf-Ray", Value: "8f1-IAD"}, "Cloudflare", ""},
		{Signal{Kind: KindCookie, Name: "PHPSESSID"}, "PHP", ""},
		{Signal{Kind: KindCookie, Name: "OSTSESSID"}, "osTicket", ""},
		{Signal{Kind: KindCookie, Name: "zbx_session"}, "Zabbix", ""},
		{Signal{Kind: KindMeta, Name: "generator", Value: "WordPress 6.4.2"}, "WordPress", "6.4.2"},
		{Signal{Kind: KindTitle, Value: "Argo CD"}, "Argo CD", ""},
		{Signal{Kind: KindAsset, Value: "/js/jquery-3.6.0.min.js"}, "jQuery", "3.6.0"},
		{Signal{Kind: KindAsset, Value: "https://x.test/wp-content/themes/a/style.css"}, "WordPress", ""},
		{Signal{Kind: KindBody, Value: `<input type="hidden" name="__VIEWSTATE" value="x">`}, "ASP.NET Web Forms", ""},
		{Signal{Kind: KindBody, Value: `<hr><center>nginx/1.18.0</center>`}, "nginx", "1.18.0"},
		{Signal{Kind: KindBody, Value: "404 page not found\n"}, "Go net/http", ""},
		{Signal{Kind: KindCert, Value: "CN=TRAEFIK DEFAULT CERT"}, "Traefik", ""},
		{Signal{Kind: KindDNS, Value: "d111.cloudfront.net"}, "Amazon CloudFront", ""},
	}
	for _, c := range cases {
		t.Run(c.name+" from "+string(c.signal.Kind), func(t *testing.T) {
			tech := find(Identify([]Signal{c.signal}), c.name)
			if tech == nil {
				t.Fatalf("%q not identified from %+v", c.name, c.signal)
			}
			if tech.Version != c.version {
				t.Errorf("version = %q, want %q", tech.Version, c.version)
			}
			if len(tech.Evidence) == 0 {
				t.Error("no evidence recorded")
			}
		})
	}
}

func TestIdentifyMergesEvidenceForOneTechnology(t *testing.T) {
	techs := Identify([]Signal{
		{Kind: KindHeader, Name: "X-Powered-By", Value: "ASP.NET"},
		{Kind: KindHeader, Name: "X-Aspnet-Version", Value: "4.0.30319"},
		{Kind: KindCookie, Name: "ASP.NET_SessionId"},
	})
	if len(techs) != 1 {
		t.Fatalf("got %d technologies, want 1: %+v", len(techs), techs)
	}
	if techs[0].Version != "4.0.30319" {
		t.Errorf("version = %q", techs[0].Version)
	}
	want := []string{"X-Powered-By: ASP.NET", "X-Aspnet-Version: 4.0.30319", "cookie ASP.NET_SessionId"}
	if !slices.Equal(techs[0].Evidence, want) {
		t.Errorf("evidence = %q, want %q", techs[0].Evidence, want)
	}
}

func TestIdentifyIgnoresProseMentions(t *testing.T) {
	techs := Identify([]Signal{
		{Kind: KindBody, Value: "<p>We migrate WordPress, nginx and Argo CD sites to PHP.</p>"},
		{Kind: KindTitle, Value: "How to install Argo CD and Grafana"},
		{Kind: KindHeader, Name: "X-Request-Id", Value: "nginx"},
	})
	if len(techs) != 0 {
		t.Fatalf("prose identified as technology: %+v", techs)
	}
}

func TestEvidenceNamesWhereTheSignalCameFrom(t *testing.T) {
	techs := Identify([]Signal{{Kind: KindHeader, Name: "Server", Value: "Caddy", Origin: OriginPort80}})
	if len(techs) != 1 || techs[0].Evidence[0] != "Server: Caddy (port 80)" {
		t.Fatalf("techs = %+v", techs)
	}
}

func warningsFor(signals ...Signal) string {
	return strings.Join(Contradictions(signals, Identify(signals)), "\n")
}

func TestContradictionsFlagsHTTP10BackendBehindProxy(t *testing.T) {
	got := warningsFor(
		Signal{Kind: KindHeader, Name: "Server", Value: "Microsoft-IIS/10.0"},
		Signal{Kind: KindHeader, Name: "Via", Value: "1.0 Caddy"},
	)
	if !strings.Contains(got, "HTTP/1.0") || !strings.Contains(got, "Microsoft IIS") {
		t.Fatalf("warning = %q", got)
	}
}

func TestContradictionsAcceptsHTTP11BackendBehindProxy(t *testing.T) {
	got := warningsFor(
		Signal{Kind: KindHeader, Name: "Server", Value: "Microsoft-IIS/10.0"},
		Signal{Kind: KindHeader, Name: "Via", Value: "1.1 Caddy"},
	)
	if got != "" {
		t.Fatalf("unexpected warning %q", got)
	}
}

func TestContradictionsFlagsDifferentWebServers(t *testing.T) {
	got := warningsFor(
		Signal{Kind: KindHeader, Name: "Server", Value: "Microsoft-IIS/10.0"},
		Signal{Kind: KindBody, Value: "<p>Error code explanation: 404 - Nothing matches the given URI.</p>", Origin: OriginErrorPage},
	)
	if !strings.Contains(got, "Microsoft IIS") || !strings.Contains(got, "Python http.server") {
		t.Fatalf("warning = %q", got)
	}
}

func TestIdentifyKeepsOneURLPerTechnology(t *testing.T) {
	techs := Identify([]Signal{
		{Kind: KindAsset, Value: "/wp-content/a.css"},
		{Kind: KindAsset, Value: "/wp-content/b.css"},
		{Kind: KindMeta, Name: "generator", Value: "WordPress 6.4.2"},
	})
	want := []string{"URL: /wp-content/a.css", "meta generator: WordPress 6.4.2"}
	if len(techs) != 1 || !slices.Equal(techs[0].Evidence, want) {
		t.Fatalf("techs = %+v, want evidence %q", techs, want)
	}
}
