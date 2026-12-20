package main

import (
	"context"
	"encoding/binary"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

const bootA = "11111111-1111-1111-1111-111111111111"
const bootB = "22222222-2222-2222-2222-222222222222"

func TestOptions(t *testing.T) {
	for _, tc := range []struct {
		args     string
		interval time.Duration
	}{
		{"local", 30 * time.Minute},
		{"192.0.2.1 -t 60", time.Hour},
		{"-t 10 ips.txt -o", 10 * time.Minute},
		{"-e 500ms local", 500 * time.Millisecond},
		{"local -t 0", 0}, {"local -e 0s", 0}, {"-t 2 ips.txt -e 5s", 0},
		{"local extra", 0}, {"local -p 65536", 0},
	} {
		o, err := parseArgs(strings.Fields(tc.args))
		if tc.interval == 0 {
			if err == nil {
				t.Errorf("aceptó %q", tc.args)
			}
		} else if err != nil || o.interval != tc.interval {
			t.Errorf("%s: %v %v", tc.args, o, err)
		}
	}
}

func TestShortOptionsAndHelp(t *testing.T) {
	for _, args := range [][]string{nil, {"-h"}, {"local", "-h"}} {
		if o, err := parseArgs(args); err != nil || !o.help {
			t.Fatal(args, err)
		}
	}
	var plain, colored strings.Builder
	printHelp(&plain, false)
	printHelp(&colored, true)
	if strings.Contains(plain.String(), "\x1b[") || !strings.Contains(colored.String(), "\x1b[1;36mUsage\x1b[0m") {
		t.Fatal("unexpected help colors")
	}
	optionFlags(&options{}).VisitAll(func(f *flag.Flag) {
		if len(f.Name) != 1 || f.Name[0] < 'a' || f.Name[0] > 'z' ||
			!strings.Contains(plain.String(), "\n  -"+f.Name+" ") {
			t.Errorf("invalid or undocumented option %q", f.Name)
		}
	})
	for _, example := range []string{
		"local -e 1s", "192.168.1.10 -u admin", "ips.txt -u admin -t 60", "local -o",
		"192.168.1.10 -u admin -w -o", "~/ips-lab -u admin -i ~/.ssh/id_ed25519 -p 2222",
	} {
		if !strings.Contains(plain.String(), "./portmon "+example+"\n") {
			t.Error(example)
		}
		if _, err := parseArgs(strings.Fields(example)); err != nil {
			t.Error(err)
		}
	}
	o, err := parseArgs(strings.Fields("-u admin ips.txt -p 2222 -i key -k hosts -d logs -t 60 -o"))
	if err != nil || !o.once || o.user != "admin" || o.port != 2222 || o.identity != "key" || o.knownHosts != "hosts" || o.dir != "logs" || o.interval != time.Hour {
		t.Fatal(o, err)
	}
	if o, err := parseArgs([]string{"-s"}); err != nil || !o.systemd || !strings.Contains(service, "/portmon local -e 1s\n") {
		t.Fatal(o, err)
	}
	for _, args := range []string{"local -once", "local -every 1s", "-user lab ips.txt", "-systemd", "--help", "local -s"} {
		if _, err := parseArgs(strings.Fields(args)); err == nil {
			t.Errorf("accepted %q", args)
		}
	}
}

func TestPasswordOption(t *testing.T) {
	for _, args := range []string{"-w ips.txt", "192.0.2.1 -w -u admin -p 2222 -k hosts -o"} {
		o, err := parseArgs(strings.Fields(args))
		if err != nil || !o.useSSH || !o.askPassword {
			t.Fatal(o, err)
		}
	}
	for _, args := range []string{"-i key ips.txt -w", "-w ips.txt -c 22", "ips.txt -w dummy", "ips.txt -w=dummy"} {
		if _, err := parseArgs(strings.Fields(args)); err == nil || strings.Contains(err.Error(), "dummy") {
			t.Fatal("opciones de contraseña inválidas o valor expuesto")
		}
	}
}

func TestTargets(t *testing.T) {
	list := filepath.Join(t.TempDir(), "lab.red.txt")
	if err := os.WriteFile(list, []byte("\ufeff# equipo\r\n 192.0.2.1 # nota\n\n192.0.2.1\n2001:db8::1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	names, base, err := targets(list)
	if err != nil || base != "lab.red_scan" || !reflect.DeepEqual(names, []string{"192.0.2.1", "2001:db8::1"}) {
		t.Fatal(names, base, err)
	}
	if _, base, err = targets("192.0.2.1"); err != nil || base != "192.0.2.1_scan" {
		t.Fatal(base, err)
	}
	for _, input := range []string{"# vacía\n", "solo texto\nnombre\n", "999.0.0.1 0.0.0.0 :: ff02::1 224.0.0.1\n"} {
		if err = os.WriteFile(list, []byte(input), 0600); err != nil {
			t.Fatal(err)
		}
		if _, _, err = targets(list); err == nil {
			t.Fatal("lista inválida")
		}
	}
}

func TestTargetsInText(t *testing.T) {
	file := filepath.Join(t.TempDir(), "salida.log")
	text := "\ufeff# 192.0.2.100\r\nNombre,ip,estado\n" +
		"[2026-12-20T21:11:19.025Z] 10.0.4.239 HOST ERROR reason=\"ssh: handshake failed\"\n" +
		"equipo#45 a:10.0.4.85:2222 destino=https://[2001:db8::1]:443/\n" +
		"server,10.0.4.168/24,OK # 192.0.2.3\n" +
		"{\"color\":\"#fff\",\"ip\":\"::ffff:10.0.4.85\",\"otro\":\"2001:0DB8:0::1\",\"hosts\":[\"10.0.4.198\",\"10.0.4.253\"]}\n" +
		"src:2001:db8::2 (10.0.4.239), local de prueba\n" +
		"999.192.0.2.12 999.0.0.1 12:30:21 2001:db8::xyz\n" +
		"localhost # esta máquina\nlocal\n" +
		strings.Repeat("x", 70000) + " IP:192.0.2.5."
	if err := os.WriteFile(file, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	want := []string{"10.0.4.239", "10.0.4.85", "2001:db8::1", "10.0.4.168", "10.0.4.198", "10.0.4.253", "2001:db8::2", "local", "192.0.2.5"}
	hosts, base, err := targets(file)
	if err != nil || base != "salida_scan" || !reflect.DeepEqual(hosts, want) {
		t.Fatalf("hosts=%v base=%s err=%v", hosts, base, err)
	}
}

func TestListDoesNotMonitor(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "unused")
	o, err := parseArgs([]string{"-l", "192.0.2.1", "-k", "missing", "-w", "-d", dir})
	if err != nil || !o.list {
		t.Fatal(o, err)
	}
	if err = run(t.Context(), o); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("la vista previa creó archivos", err)
	}
}

func TestInventory(t *testing.T) {
	const header = "sl local_address rem_address st\n"
	const data = bootA + "\n4.01 0\n1\n@tcp\n" + header +
		"0: 0100007F:01BB 00000000:0000 0A\n1: 0100007F:01BB 00000000:0000 0A\n2: 00000000:0042 00000000:0000 01\n" +
		"@udp\n" + header + "0: 00000000:0035 00000000:0000 07\n1: 00000000:AAAA 00000000:0000 01\n"
	const v6 = "@tcp6\n" + header + "0: 00000000000000000000000001000000:FFFF : 0A\n@udp6\n" + header
	const end = "@end\n4.03 0\n"
	s, err := parseRemote(data + v6 + end)
	if err != nil || s.Start != 4.01 || s.End != 4.03 || !reflect.DeepEqual(s.Ports, map[string]bool{"TCP 127.0.0.1:443": true, "UDP 0.0.0.0:53": true, "TCP [::1]:65535": true}) {
		t.Fatalf("%+v %v", s, err)
	}
	if s, err = parseRemote(data + end); err != nil || len(s.Ports) != 2 {
		t.Fatal(s, err)
	}
	if addr, err := endpoint("7F000001:0016", false, binary.BigEndian); err != nil || addr.String() != "127.0.0.1:22" {
		t.Fatal(addr, err)
	}
	for _, bad := range []string{data, data + v6 + "@end\n", data + "@tcp6\n" + header + end, strings.Replace(data, "0100007F", "XXXX", 1) + end, data + "@end\n2.5\n"} {
		if _, err = parseRemote(bad); err == nil {
			t.Fatal("aceptó inventario incompleto")
		}
	}
}

func TestChangesAcrossReboot(t *testing.T) {
	const tcp = "TCP 0.0.0.0:22"
	const udp = "UDP [::]:53"
	host := "192.0.2.1"
	h := history{}
	at := time.Date(2026, 12, 20, 14, 0, 0, 0, time.FixedZone("CST", -6*3600))
	step := func(boot string, up float64, keys ...string) string {
		t.Helper()
		s := sample{Boot: boot, Start: up - .01, End: up, Ports: map[string]bool{}}
		for _, key := range keys {
			s.Ports[key] = true
		}
		o := observation{host: host, at: at, data: s}
		if boot == "" {
			o.err = errors.New("SSH fuera de servicio")
		}
		at = at.Add(time.Second)
		return h.update(o)
	}
	check := func(out string, wants ...string) {
		t.Helper()
		for _, want := range wants {
			if !strings.Contains(out, want) {
				t.Errorf("falta %q en %s", want, out)
			}
		}
	}
	check(step(bootA, 10, tcp), "2026-12-20T20:00:00.000Z", tcp+" INITIAL", "HOST BASELINE")
	if out := step(bootA, 11, tcp); out != "" {
		t.Fatal(out)
	}
	check(step(bootA, 12, tcp, udp), udp+" OPENED", "window=[10.99,12.00]s")
	out := step("", 0)
	check(out, "HOST ERROR")
	if strings.Contains(out, "CLOSED") || len(h.Since) != 2 || step("", 0) != "" {
		t.Fatal(out)
	}
	out = step(bootB, 3, tcp)
	check(out, "RECOVERED", "HOST REBOOT", tcp+" REOPENED", udp+" ABSENT", "window=[0.00,3.00]s")
	if strings.Contains(out, "CLOSED") {
		t.Fatal(out)
	}
	check(step(bootB, 4, tcp, udp), udp+" OPENED")
	if out := step(bootB, 6, tcp, udp); out != "" {
		t.Fatal(out)
	}
	check(step(bootB, 7, tcp), udp+" CLOSED", "uptime=7.00s", "open_for=[1.99,4.01]s")
	step("", 0)
	check(step(bootB, 10), "RECOVERED", tcp+" CLOSED", "window=[6.99,10.00]s")
}

func TestResumeAndLock(t *testing.T) {
	base := filepath.Join(t.TempDir(), "lab_scan")
	db, err := openStore(base)
	if err != nil {
		t.Fatal(err)
	}
	if other, err := openStore(base); err == nil {
		other.log.Close()
		t.Fatal("dos escritores")
	}
	first := observation{host: "local", at: time.Now(), data: sample{Boot: bootA, Start: 3, End: 3, Ports: map[string]bool{"TCP 127.0.0.1:22": true}}}
	if _, err = db.record(first); err != nil {
		t.Fatal(err)
	}
	db.log.Close()
	before, err := os.ReadFile(base + ".log")
	if err != nil {
		t.Fatal(err)
	}
	db, err = openStore(base)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.record(first); err != nil {
		t.Fatal(err)
	}
	db.log.Close()
	if after, err := os.ReadFile(base + ".log"); err != nil || string(after) != string(before) {
		t.Fatal(string(after), err)
	}
	if err = os.WriteFile(base+".json", []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = openStore(base); err == nil {
		t.Fatal("aceptó un estado corrupto")
	}
}

func TestLocalOnce(t *testing.T) {
	if _, err := os.Stat("/proc/sys/kernel/random/boot_id"); err != nil {
		t.Skip("requiere Linux")
	}
	o, err := parseArgs([]string{"127.0.0.1", "-o", "-d", t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if err = run(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(o.dir, "127.0.0.1_scan.log"))
	if err != nil || !strings.Contains(string(b), "127.0.0.1 HOST BASELINE") {
		t.Fatal(string(b), err)
	}
}
