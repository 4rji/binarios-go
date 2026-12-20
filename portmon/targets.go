package main

import (
	"bufio"
	"fmt"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
)

func hostName(s string) (string, bool) {
	if s == "local" || s == "localhost" {
		return "local", true
	}
	ip, err := netip.ParseAddr(s)
	ip = ip.Unmap()
	if err != nil || ip.Zone() != "" || ip.IsUnspecified() || ip.IsMulticast() {
		return "", false
	}
	return ip.String(), true
}

// Conservar los separadores internos de las IP. Los corchetes, barras de
// prefijos CIDR y signos de puntuación de JSON, CSV y URL separan campos.
func fieldSeparator(r rune) bool {
	return !(r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r == '.' || r == ':' || r == '%')
}

// Un campo puede llevar una etiqueta (src:2001:db8::1 o a:192.0.2.1:80).
// Conservar los dos puntos que forman parte de la dirección IPv6.
func stripLabel(field string) string {
	prefix, rest, found := strings.Cut(field, ":")
	if !found || strings.Contains(prefix, ".") || strings.HasPrefix(field, "::") {
		return field
	}
	next, _, _ := strings.Cut(rest, ":")
	if strings.Contains(next, ".") || prefix == "" || strings.Trim(prefix, "0123456789abcdefABCDEF") != "" {
		return rest
	}
	return field
}

func extractLine(line string, add func(string)) {
	line = strings.TrimSpace(strings.TrimPrefix(line, "\ufeff"))
	// No cortar el resto de un registro por un valor como "#fff" o equipo#45.
	for i, r := range line {
		if r == '#' && (i == 0 || line[i-1] == ' ' || line[i-1] == '\t') {
			line = strings.TrimSpace(line[:i])
			break
		}
	}
	if line == "local" || line == "localhost" {
		add("local")
		return
	}
	for _, field := range strings.FieldsFunc(line, fieldSeparator) {
		field = strings.Trim(field, ".")
		if strings.Count(field, ".") < 3 && strings.Count(field, ":") < 2 {
			continue
		}
		field = stripLabel(field)
		// El puerto de una IPv4 en el texto no cambia los puertos a consultar.
		if addr, _, ok := strings.Cut(field, ":"); ok && strings.Contains(addr, ".") {
			field = addr
		}
		if ip, ok := hostName(field); ok {
			add(ip)
		}
	}
}

func targets(input string) ([]string, string, error) {
	if ip, ok := hostName(input); ok {
		return []string{ip}, strings.ReplaceAll(ip, ":", "_") + "_scan", nil
	}
	file, err := os.Open(input)
	if err != nil {
		return nil, "", fmt.Errorf("se esperaba una IP o un archivo: %w", err)
	}
	defer file.Close()
	var names []string
	seen := map[string]bool{}
	add := func(ip string) {
		if !seen[ip] {
			seen[ip] = true
			names = append(names, ip)
		}
	}
	// Un documento JSON completo puede ocupar una sola línea de más de 64 KiB.
	reader := bufio.NewReader(file)
	for {
		line, err := reader.ReadString('\n')
		extractLine(line, add)
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, "", err
		}
	}
	if len(names) == 0 {
		return nil, "", fmt.Errorf("%s no contiene equipos", input)
	}
	base := filepath.Base(input)
	if stem := strings.TrimSuffix(base, filepath.Ext(base)); stem != "" {
		base = stem
	}
	return names, base + "_scan", nil
}
