package main

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"io"
	"net/netip"
	"os"
	"strconv"
	"strings"
)

// Los dos tiempos acotan la lectura completa de las tablas, en segundos del arranque.
type sample struct {
	Boot       string
	Start, End float64
	Ports      map[string]bool
	TCP, UDP   *portSnapshot
}

func uptime(line string) (float64, error) {
	fields := strings.Fields(line)
	if len(fields) > 0 {
		if v, err := strconv.ParseFloat(fields[0], 64); err == nil && v >= 0 && v < 1e12 {
			return v, nil
		}
	}
	return 0, fmt.Errorf("tiempo de actividad inválido")
}

func (s sample) validate() error {
	if len(s.Boot) != 36 || strings.Trim(s.Boot, "0123456789abcdef-") != "" || s.End < s.Start {
		return fmt.Errorf("identificador de arranque o tiempo de actividad inválido")
	}
	return nil
}

func readUptime() (float64, error) {
	b, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return 0, err
	}
	return uptime(string(b))
}

func localSample() (sample, error) {
	b, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return sample{}, err
	}
	s := sample{Boot: strings.TrimSpace(string(b)), Ports: make(map[string]bool)}
	if s.Start, err = readUptime(); err != nil {
		return sample{}, err
	}
	tables := []string{"tcp", "udp"}
	_, tcp6Err := os.Stat("/proc/net/tcp6")
	_, udp6Err := os.Stat("/proc/net/udp6")
	if !os.IsNotExist(tcp6Err) || !os.IsNotExist(udp6Err) {
		tables = append(tables, "tcp6", "udp6")
	}
	for _, name := range tables {
		f, err := os.Open("/proc/net/" + name)
		if err != nil {
			return sample{}, err
		}
		err = s.readTable(name, f, binary.NativeEndian)
		f.Close()
		if err != nil {
			return sample{}, err
		}
	}
	if s.End, err = readUptime(); err != nil {
		return sample{}, err
	}
	return s, s.validate()
}

// Linux escribe cada palabra de 32 bits de la dirección en el orden nativo del equipo.
func endpoint(addr string, ipv6 bool, order binary.ByteOrder) (netip.AddrPort, error) {
	host, port, ok := strings.Cut(addr, ":")
	if !ok || len(port) != 4 || (!ipv6 && len(host) != 8) || (ipv6 && len(host) != 32) {
		return netip.AddrPort{}, fmt.Errorf("dirección de socket inválida %q", addr)
	}
	var raw [16]byte
	for i := 0; i < len(host); i += 8 {
		word, err := strconv.ParseUint(host[i:i+8], 16, 32)
		if err != nil {
			return netip.AddrPort{}, err
		}
		order.PutUint32(raw[i/2:], uint32(word))
	}
	ip, _ := netip.AddrFromSlice(raw[:len(host)/2])
	n, err := strconv.ParseUint(port, 16, 16)
	if err != nil {
		return netip.AddrPort{}, err
	}
	return netip.AddrPortFrom(ip, uint16(n)), nil
}

func (s sample) readTable(name string, r io.Reader, order binary.ByteOrder) error {
	scan := bufio.NewScanner(r)
	if !scan.Scan() || !strings.Contains(scan.Text(), "local_address") {
		return fmt.Errorf("falta cabecera de /proc/net/%s", name)
	}
	proto, state := "TCP", "0A" // LISTEN
	if strings.HasPrefix(name, "udp") {
		proto, state = "UDP", "07" // UNCONN
	}
	for scan.Scan() {
		fields := strings.Fields(scan.Text())
		if len(fields) < 4 {
			return fmt.Errorf("fila incompleta en /proc/net/%s", name)
		}
		if fields[3] != state {
			continue
		}
		ap, err := endpoint(fields[1], strings.HasSuffix(name, "6"), order)
		if err != nil {
			return fmt.Errorf("/proc/net/%s: %w", name, err)
		}
		if ap.Port() != 0 {
			s.Ports[proto+" "+ap.String()] = true
		}
	}
	return scan.Err()
}
