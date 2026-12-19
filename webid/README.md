# webid

Shows how a website identifies itself, as color tables in the terminal.

It is a standalone Go program: no dependencies, and nothing imported from the rest of this repository. You can copy this folder or just the binary.

```bash
go build -o webid .
./webid example.com
./webid https://example.com/login
```

Without a scheme it tries HTTPS first, and plain HTTP only when HTTPS cannot be reached (closed port or failed handshake). An error after connecting, or Ctrl-C, is reported as is.

## What it shows

| Table | Content |
| --- | --- |
| SITE | Redirects, final URL, status, title, protocol, addresses, CNAME, reverse DNS |
| IDENTIFICATION | Web server, application, framework, language, proxy, CDN, and hosting, with versions and the evidence for each |
| WARNINGS | Signals that contradict each other, an untrusted certificate, an error page, or a site that answers 200 to any path |
| RESPONSE HEADERS | Every header the server sent; `●` marks the ones that identify the site |
| COOKIES | Names and attributes; values are never shown |
| TLS CERTIFICATE | Version, cipher, issuer, names, validity, trust, SHA-256 |
| PAGE | Size, language, generator, login form, scripts |
| OTHER RESPONSES | Port 80, an unknown path, and the favicon with its Shodan hash |

Headers are what the site claims about itself, and they can be fake. The WARNINGS table helps spot that. For example, `Via: 1.0 Caddy` next to `Server: Microsoft-IIS/10.0` means the server behind Caddy speaks HTTP/1.0, which IIS does not.

## Options

| Option | Meaning |
| --- | --- |
| `-d` | Save the report to a file named after the host in the current directory, like `> host`: `./webid -d example.com` writes `example.com`, overwriting it, without color. Nothing is written when the site cannot be read. Git ignores these files in this folder; move one to `examples/` to keep it |
| `-only-page` | Request only the page; skip the favicon, port 80, and unknown-path requests |
| `-color auto\|always\|never` | Use `always` with `less -R`. `auto` also respects `NO_COLOR` |
| `-timeout 10s` | Time limit for each request |
| `-ua "..."` | User-Agent to send; the default is `Mozilla/5.0 (compatible; webid/1.0)` |

## What it sends

Only GET requests: the page and its redirects, the favicon, `http://host/`, and one random path that should not exist (`/webid-<random>`), because error pages often reveal the real server. It also makes DNS lookups. It does not log in, scan ports, or guess paths.

## Adding a technology

Add one line to `signatures.go` and a case to `TestIdentifyRecognizesTechnologyAndVersion`, then run `go test ./...`.
