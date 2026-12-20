package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
	"golang.org/x/crypto/ssh/knownhosts"
	"golang.org/x/term"
)

// Comando fijo de lectura. Solo viajan los campos necesarios del inventario.
// El servidor puede restringir la clave a este comando con authorized_keys.
const inventoryCommand = `set -e
export LC_ALL=C
cd /proc
cat sys/kernel/random/boot_id uptime
printf '\001\000' | od -An -tu2
set -- tcp udp
if [ -f net/tcp6 ] || [ -f net/udp6 ]; then set -- "$@" tcp6 udp6; fi
for table do
    echo "@$table"
    awk 'NR==1 || $4=="0A" || $4=="07" {print $1,$2,$3,$4}' "net/$table"
done
echo @end
cat uptime`

func parseRemote(output string) (sample, error) {
	header, body, _ := strings.Cut(output, "@")
	lines := strings.Split(strings.TrimSpace(header), "\n")
	if len(lines) != 3 {
		return sample{}, fmt.Errorf("cabecera SSH incompleta")
	}
	s := sample{Boot: lines[0], Ports: make(map[string]bool)}
	var err error
	if s.Start, err = uptime(lines[1]); err != nil {
		return sample{}, err
	}
	var order binary.ByteOrder
	switch strings.TrimSpace(lines[2]) {
	case "1":
		order = binary.LittleEndian
	case "256":
		order = binary.BigEndian
	default:
		return sample{}, fmt.Errorf("orden de bytes desconocido")
	}
	for _, name := range []string{"tcp", "udp", "tcp6", "udp6"} {
		if name == "tcp6" && strings.HasPrefix(body, "end\n") {
			break
		}
		table, rest, ok := strings.Cut(body, "@")
		if !ok || !strings.HasPrefix(table, name+"\n") {
			return sample{}, fmt.Errorf("falta la tabla %s por SSH", name)
		}
		if err = s.readTable(name, strings.NewReader(table[len(name)+1:]), order); err != nil {
			return sample{}, err
		}
		body = rest
	}
	last, ok := strings.CutPrefix(body, "end\n")
	if !ok {
		return sample{}, fmt.Errorf("inventario SSH incompleto")
	}
	if s.End, err = uptime(last); err != nil {
		return sample{}, err
	}
	return s, s.validate()
}

type sshOptions struct {
	user, identity, knownHosts string
	port                       int
	askPassword                bool
}

func promptPassword(ctx context.Context, user, address string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	fd := int(os.Stdin.Fd())
	state, err := term.GetState(fd)
	if err != nil {
		return nil, errors.New("-w requiere una terminal interactiva")
	}
	fmt.Fprintf(os.Stderr, "Contraseña SSH de %s@%s: ", user, address)
	defer fmt.Fprintln(os.Stderr)
	type result struct {
		password []byte
		err      error
	}
	done := make(chan result, 1)
	go func() {
		pw, err := term.ReadPassword(fd)
		done <- result{pw, err}
	}()
	select {
	case <-ctx.Done():
		// Ctrl+C puede interrumpir el programa mientras ReadPassword espera.
		term.Restore(fd, state)
		return nil, ctx.Err()
	case r := <-done:
		if r.err != nil {
			return nil, fmt.Errorf("leer contraseña SSH: %w", r.err)
		}
		if len(r.password) == 0 {
			return nil, errors.New("la contraseña SSH está vacía")
		}
		return r.password, nil
	}
}

func (o sshOptions) configure() (*ssh.ClientConfig, func(), error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, nil, err
	}
	if o.knownHosts == "" {
		o.knownHosts = filepath.Join(home, ".ssh", "known_hosts")
	}
	check, err := knownhosts.New(o.knownHosts)
	if err != nil {
		return nil, nil, err
	}
	if o.user == "" {
		o.user = os.Getenv("USER")
	}
	if o.user == "" {
		return nil, nil, errors.New("faltó -u para SSH")
	}
	cfg := &ssh.ClientConfig{User: o.user, HostKeyCallback: check}
	if o.askPassword {
		// Cada equipo recibe su propio método de autenticación al conectar.
		return cfg, func() {}, nil
	}
	if sock := os.Getenv("SSH_AUTH_SOCK"); o.identity == "" && sock != "" {
		conn, err := net.DialTimeout("unix", sock, 3*time.Second)
		if err != nil {
			return nil, nil, fmt.Errorf("ssh-agent: %w", err)
		}
		keys := agent.NewClient(conn)
		cfg.Auth = []ssh.AuthMethod{ssh.PublicKeysCallback(keys.Signers)}
		return cfg, func() { conn.Close() }, nil
	}
	if o.identity == "" {
		o.identity = filepath.Join(home, ".ssh", "id_ed25519")
	}
	key, err := os.ReadFile(o.identity)
	if err != nil {
		return nil, nil, fmt.Errorf("usa ssh-agent o -i para indicar la clave: %w", err)
	}
	signer, err := ssh.ParsePrivateKey(key)
	if err != nil {
		return nil, nil, fmt.Errorf("clave SSH (para claves cifradas usa ssh-agent): %w", err)
	}
	cfg.Auth = []ssh.AuthMethod{ssh.PublicKeys(signer)}
	return cfg, func() {}, nil
}

// Cada equipo mantiene su propia conexión durante los intervalos cortos.
type remote struct {
	address  string
	config   *ssh.ClientConfig
	password []byte
	socket   net.Conn
	client   *ssh.Client
}

func (r *remote) close() {
	if r.client != nil {
		r.client.Close()
		r.client = nil
	}
}

var errPasswordAuth = errors.New("falló el acceso con contraseña, se detiene el monitoreo de este equipo")

func (r *remote) connect(ctx context.Context) error {
	conn, err := new(net.Dialer).DialContext(ctx, "tcp", r.address)
	if err != nil {
		return err
	}
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	cfg := *r.config
	sentPassword := false
	if r.password != nil {
		cfg.Auth = []ssh.AuthMethod{ssh.PasswordCallback(func() (string, error) {
			sentPassword = true
			return string(r.password), nil
		})}
	}
	c, ch, req, err := ssh.NewClientConn(conn, r.address, &cfg)
	if err != nil {
		conn.Close()
		if sentPassword {
			// No repetir automáticamente una contraseña que pudo ser rechazada.
			return fmt.Errorf("%w: %w", errPasswordAuth, err)
		}
		return err
	}
	r.socket = conn
	r.client = ssh.NewClient(c, ch, req)
	return nil
}

// Si SSH se corta en pleno reinicio, se descarta la lectura completa.
func (r *remote) read(ctx context.Context) (sample, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if r.client == nil {
		if err := r.connect(ctx); err != nil {
			return sample{}, err
		}
	}
	socket := r.socket
	stop := context.AfterFunc(ctx, func() { socket.Close() })
	defer stop()
	session, err := r.client.NewSession()
	if err != nil {
		r.close()
		return sample{}, err
	}
	defer session.Close()
	var stderr bytes.Buffer
	session.Stderr = &stderr
	output, err := session.Output(inventoryCommand)
	if err != nil {
		r.close()
		if ctx.Err() != nil {
			return sample{}, ctx.Err()
		}
		return sample{}, fmt.Errorf("lectura por SSH: %w %s", err, strings.TrimSpace(stderr.String()))
	}
	return parseRemote(string(output))
}

func newRemote(host string, port int, cfg *ssh.ClientConfig) *remote {
	return &remote{address: net.JoinHostPort(host, strconv.Itoa(port)), config: cfg}
}
