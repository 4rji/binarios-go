package main

import (
	"encoding/json"
	"fmt"
	"maps"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
)

type observation struct {
	host string
	at   time.Time
	data sample
	err  error
	step *checkUpdate
}

type scanProgress struct {
	Started time.Time `json:"started_utc"`
	Updated time.Time `json:"updated_utc"`
	Checked int       `json:"checks_done"`
	Total   int       `json:"checks_total"`
}

type opening struct {
	After float64 `json:"after_s"`
	By    float64 `json:"by_s"`
}

type history struct {
	Boot     string             `json:"boot_id,omitempty"`
	Start    float64            `json:"sample_start_s,omitempty"`
	End      float64            `json:"uptime_s,omitempty"`
	LastOK   time.Time          `json:"last_ok_utc,omitzero"`
	Since    map[string]opening `json:"opening_windows,omitzero"`
	TCP      *portSnapshot      `json:"tcp,omitempty"`
	UDP      *portSnapshot      `json:"udp,omitempty"`
	Partial  *scanProgress      `json:"partial,omitempty"`
	Failure  string             `json:"error,omitempty"`
	FailedAt *time.Time         `json:"error_since_utc,omitempty"`
}

// Por red solo se conoce la hora UTC de la observación. Los inventarios de
// /proc también permiten calcular ventanas relativas al arranque del equipo.
func (h *history) update(o observation) string {
	var out strings.Builder
	at := o.at.UTC()
	event := func(format string, args ...any) {
		fmt.Fprintf(&out, "[%s] %s ", at.Format("2006-01-02T15:04:05.000Z"), o.host)
		fmt.Fprintf(&out, format, args...)
		out.WriteByte('\n')
	}
	if step := o.step; step != nil {
		if step.total > 0 {
			h.Partial = &scanProgress{Started: at, Updated: at, Total: step.total}
			if h.Boot == "" && h.TCP == nil && h.UDP == nil && h.FailedAt == nil {
				h.TCP = &portSnapshot{Known: make(map[string]bool)}
				event("HOST BASELINE mode=network checks=%d", step.total)
			}
			return out.String()
		}
		h.Partial.Checked++
		h.Partial.Updated = at
		if step.state == unknown {
			return ""
		}
	} else {
		h.Partial = nil
	}
	s := o.data
	network := o.step != nil || s.TCP != nil || s.UDP != nil
	if o.err == nil && !network && s.Boot == h.Boot && s.End < h.End {
		o.err = fmt.Errorf("el tiempo activo retrocedió sin cambiar el arranque")
	}
	if o.err != nil {
		reason := o.err.Error()
		if h.FailedAt == nil {
			h.FailedAt = &at
		}
		if h.Failure != reason {
			event("HOST ERROR reason=%q", reason)
			h.Failure = reason
		}
		return out.String()
	}
	if network != (h.TCP != nil || h.UDP != nil) {
		// Un cambio de método requiere una nueva referencia, no un reinicio.
		*h = history{Partial: h.Partial}
	}
	if h.FailedAt != nil {
		event("HOST RECOVERED since_error=%.3fs", at.Sub(*h.FailedAt).Seconds())
		h.FailedAt = nil
		h.Failure = ""
	}
	if network {
		if h.TCP == nil && h.UDP == nil {
			event("HOST BASELINE mode=network")
		}
		if o.step != nil {
			h.updateCheck(o.host, o.step, event)
			return out.String()
		}
		h.TCP = updatePorts(o.host, "TCP", h.TCP, s.TCP, event)
		h.UDP = updatePorts(o.host, "UDP", h.UDP, s.UDP, event)
		h.LastOK = at
		return out.String()
	}
	initial := h.Boot == ""
	reboot := !initial && h.Boot != s.Boot
	lower := h.Start
	if initial || reboot {
		lower = 0
		if initial {
			event("HOST BASELINE boot_id=%s uptime=%.2fs", s.Boot, s.End)
		} else {
			event("HOST REBOOT boot_id=%s previous=%s uptime=%.2fs", s.Boot, h.Boot, s.End)
		}
	}
	next := make(map[string]opening, len(s.Ports))
	for _, key := range slices.Sorted(maps.Keys(s.Ports)) {
		first, exists := h.Since[key]
		if exists && !reboot {
			next[key] = first
			continue
		}
		kind := "OPENED"
		if initial {
			kind = "INITIAL"
		} else if reboot && exists {
			kind = "REOPENED"
		}
		next[key] = opening{After: lower, By: s.End}
		event("%s %s uptime=%.2fs window=[%.2f,%.2f]s", key, kind, s.End, lower, s.End)
	}
	for _, key := range slices.Sorted(maps.Keys(h.Since)) {
		if s.Ports[key] {
			continue
		}
		if reboot {
			// No se observó el cierre en el arranque anterior.
			event("%s ABSENT uptime=%.2fs", key, s.End)
		} else {
			// Con una sola observación positiva, el límite inferior es cero.
			first := h.Since[key]
			shortest := max(0, lower-first.By)
			longest := s.End - first.After
			event("%s CLOSED uptime=%.2fs window=[%.2f,%.2f]s open_for=[%.2f,%.2f]s", key, s.End, lower, s.End, shortest, longest)
		}
	}
	h.Boot, h.Start, h.End, h.LastOK, h.Since = s.Boot, s.Start, s.End, at, next
	return out.String()
}

func portChange(prev *portSnapshot, port string, isOpen bool) string {
	wasOpen, known := prev.Known[port]
	switch {
	case isOpen == wasOpen:
		return ""
	case !known:
		return "INITIAL"
	case isOpen:
		return "OPENED"
	default:
		return "CLOSED"
	}
}

// Durante una ronda solo se modifican los puertos abiertos o cuyo cierre
// se confirmó. Los demás conservan su estado hasta tener la muestra completa.
func (h *history) updateCheck(host string, step *checkUpdate, event func(string, ...any)) {
	target := &h.TCP
	if step.protocol == "UDP" {
		target = &h.UDP
	}
	if *target == nil {
		*target = &portSnapshot{Known: make(map[string]bool)}
	}
	prev := *target
	isOpen := step.state == open
	kind := portChange(prev, step.port, isOpen)
	if kind != "" {
		event("%s %s %s", step.protocol, net.JoinHostPort(host, step.port), kind)
	}
	if kind != "" || isOpen {
		prev.Known[step.port] = isOpen
		if i := slices.Index(prev.Unconfirmed, step.port); i >= 0 {
			prev.Unconfirmed = slices.Delete(prev.Unconfirmed, i, i+1)
		}
	}
}

func updatePorts(host, protocol string, prev, s *portSnapshot, event func(string, ...any)) *portSnapshot {
	if s == nil {
		return nil
	}
	if prev == nil {
		prev = &portSnapshot{}
	}
	for _, port := range slices.Sorted(maps.Keys(s.Known)) {
		if kind := portChange(prev, port, s.Known[port]); kind != "" {
			event("%s %s %s", protocol, net.JoinHostPort(host, port), kind)
		}
	}
	// Conservar el último valor confirmado solo para puertos aún monitoreados.
	next := &portSnapshot{Known: maps.Clone(s.Known), Unconfirmed: slices.Clone(s.Unconfirmed)}
	for _, port := range s.Unconfirmed {
		if open, ok := prev.Known[port]; ok {
			next.Known[port] = open
		}
	}
	return next
}

func (h *history) valid() bool {
	if h == nil {
		return false
	}
	if h.Boot != "" {
		return h.Since != nil && h.TCP == nil && h.UDP == nil
	}
	if h.TCP == nil && h.UDP == nil {
		return h.FailedAt != nil
	}
	return (h.TCP == nil || h.TCP.Known != nil) && (h.UDP == nil || h.UDP.Known != nil)
}

type store struct {
	log   *os.File
	path  string
	hosts map[string]*history
	saved time.Time
}

func openStore(prefix string) (*store, error) {
	log, err := os.OpenFile(prefix+".log", os.O_CREATE|os.O_APPEND|os.O_WRONLY|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(log.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		log.Close()
		return nil, fmt.Errorf("no se pudo bloquear %s.log (¿otro portmon activo?): %w", prefix, err)
	}
	db := &store{log: log, path: prefix + ".json", hosts: make(map[string]*history)}
	data, err := os.ReadFile(db.path)
	if os.IsNotExist(err) {
		return db, nil
	}
	if err == nil {
		err = json.Unmarshal(data, &db.hosts)
		if err == nil && db.hosts == nil {
			err = fmt.Errorf("estado nulo")
		}
		for host, h := range db.hosts {
			if !h.valid() {
				err = fmt.Errorf("estado incompleto para %s", host)
				break
			}
		}
	}
	if err != nil {
		log.Close()
		return nil, fmt.Errorf("%s: %w", db.path, err)
	}
	return db, nil
}

func (db *store) record(o observation) (string, error) {
	h := db.hosts[o.host]
	if h == nil {
		h = &history{}
		db.hosts[o.host] = h
	}
	boundary := (o.step != nil && o.step.total > 0) || (o.step == nil && h.Partial != nil)
	lines := h.update(o)
	if lines != "" {
		if _, err := db.log.WriteString(lines); err != nil {
			return "", err
		}
		if err := db.log.Sync(); err != nil {
			return "", err
		}
	}
	// Evitar una reescritura por segundo cuando no hay cambios.
	if lines != "" || boundary || time.Since(db.saved) >= time.Minute {
		return lines, db.save()
	}
	return lines, nil
}

func (db *store) save() error {
	b, err := json.MarshalIndent(db.hosts, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(db.path), ".portmon-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(append(b, '\n')); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err = os.Rename(f.Name(), db.path); err != nil {
		return err
	}
	db.saved = time.Now()
	return nil
}
