package main

import (
	"encoding/base64"
	"encoding/binary"
	"html"
	"net/http"
	"regexp"
	"slices"
	"strings"
)

// Document is what an HTML page says about itself.
type Document struct {
	Title    string
	Lang     string
	Metas    []Meta
	Assets   []string // script, stylesheet, image, and frame URLs as written
	Scripts  []string
	Icon     string
	Password bool // has a password field
}

type Meta struct{ Name, Content string }

var (
	titlePattern = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
	tagPattern   = regexp.MustCompile(`(?is)<(html|meta|link|script|img|iframe|input)\b([^>]*)>`)
	attrPattern  = regexp.MustCompile(`(?s)([a-zA-Z_:][-\w:.]*)\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'>]+))`)
)

func parseDocument(body []byte) Document {
	var doc Document
	text := string(body)
	if found := titlePattern.FindStringSubmatch(text); found != nil {
		doc.Title = oneLine(found[1])
	}
	for _, tag := range tagPattern.FindAllStringSubmatch(text, -1) {
		attrs := map[string]string{}
		for _, attr := range attrPattern.FindAllStringSubmatch(tag[2], -1) {
			attrs[strings.ToLower(attr[1])] = oneLine(attr[2] + attr[3] + attr[4])
		}
		switch strings.ToLower(tag[1]) {
		case "html":
			doc.Lang = attrs["lang"]
		case "meta":
			if attrs["name"] != "" && attrs["content"] != "" {
				doc.Metas = append(doc.Metas, Meta{strings.ToLower(attrs["name"]), attrs["content"]})
			}
		case "link":
			if slices.Contains(strings.Fields(strings.ToLower(attrs["rel"])), "icon") && doc.Icon == "" {
				doc.Icon = attrs["href"]
			}
			doc.addAsset(attrs["href"])
		case "script":
			if doc.addAsset(attrs["src"]) {
				doc.Scripts = append(doc.Scripts, attrs["src"])
			}
		case "input":
			doc.Password = doc.Password || strings.EqualFold(attrs["type"], "password")
		default:
			doc.addAsset(attrs["src"])
		}
	}
	return doc
}

// addAsset records a URL once. Inline data is not a URL.
func (d *Document) addAsset(address string) bool {
	if address == "" || strings.HasPrefix(address, "data:") || slices.Contains(d.Assets, address) {
		return false
	}
	d.Assets = append(d.Assets, address)
	return true
}

func oneLine(text string) string {
	return strings.Join(strings.Fields(html.UnescapeString(text)), " ")
}

func isImage(contentType string, body []byte) bool {
	return len(body) > 0 && !strings.HasPrefix(http.DetectContentType(body), "text/html") &&
		(strings.HasPrefix(strings.ToLower(contentType), "image/") || strings.HasPrefix(http.DetectContentType(body), "image/"))
}

// shodanHash is the value of Shodan's http.favicon.hash filter: MurmurHash3
// (x86, 32 bits, seed 0) over base64 with a newline after every 76 characters
// and at the end.
func shodanHash(data []byte) int32 {
	encoded := base64.StdEncoding.EncodeToString(data)
	var text []byte
	for len(encoded) > 76 {
		text = append(append(text, encoded[:76]...), '\n')
		encoded = encoded[76:]
	}
	text = append(append(text, encoded...), '\n')

	const c1, c2 = 0xcc9e2d51, 0x1b873593
	mix := func(k uint32) uint32 {
		k *= c1
		k = k<<15 | k>>17
		return k * c2
	}
	var hash uint32
	size := uint32(len(text))
	for ; len(text) >= 4; text = text[4:] {
		hash ^= mix(binary.LittleEndian.Uint32(text))
		hash = hash<<13 | hash>>19
		hash = hash*5 + 0xe6546b64
	}
	var tail uint32
	for i, b := range text {
		tail |= uint32(b) << (8 * i)
	}
	hash ^= mix(tail) // mix(0) is 0, so an empty tail changes nothing
	hash ^= size
	hash ^= hash >> 16
	hash *= 0x85ebca6b
	hash ^= hash >> 13
	hash *= 0xc2b2ae35
	hash ^= hash >> 16
	return int32(hash)
}
