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
	TCP      *tcpSnapshot       `json:"tcp,omitempty"`
	Failure  string             `json:"error,omitempty"`
	FailedAt *time.Time         `json:"error_since_utc,omitempty"`
}

// Por TCP solo se conoce la hora UTC de la observación. Los inventarios de
// /proc también permiten calcular ventanas relativas al arranque del equipo.
func (h *history) update(o observation) string {
	var out strings.Builder
	at := o.at.UTC()
	event := func(format string, args ...any) {
		fmt.Fprintf(&out, "[%s] %s ", at.Format("2006-01-02T15:04:05.000Z"), o.host)
		fmt.Fprintf(&out, format, args...)
		out.WriteByte('\n')
	}
	s := o.data
	if o.err == nil && s.TCP == nil && s.Boot == h.Boot && s.End < h.End {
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
	if (s.TCP != nil) != (h.TCP != nil) {
		// Un cambio de método requiere una nueva referencia, no un reinicio.
		*h = history{}
	}
	if h.FailedAt != nil {
		event("HOST RECOVERED since_error=%.3fs", at.Sub(*h.FailedAt).Seconds())
		h.FailedAt = nil
		h.Failure = ""
	}
	if s.TCP != nil {
		h.updateTCP(o.host, s.TCP, event)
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

func (h *history) updateTCP(host string, s *tcpSnapshot, event func(string, ...any)) {
	prev := h.TCP
	if prev == nil {
		event("HOST BASELINE mode=tcp")
		prev = &tcpSnapshot{}
	}
	for _, port := range slices.Sorted(maps.Keys(s.Known)) {
		open := s.Known[port]
		wasOpen, known := prev.Known[port]
		if open == wasOpen {
			continue
		}
		kind := "OPENED"
		if !known {
			kind = "INITIAL"
		} else if !open {
			kind = "CLOSED"
		}
		event("TCP %s %s", net.JoinHostPort(host, port), kind)
	}
	if !slices.Equal(prev.Unconfirmed, s.Unconfirmed) {
		event("HOST TCP unconfirmed=[%s]", strings.Join(s.Unconfirmed, ","))
	}
	// Conservar el último valor confirmado solo para puertos aún monitoreados.
	h.TCP = &tcpSnapshot{Known: maps.Clone(s.Known), Unconfirmed: s.Unconfirmed}
	for _, port := range s.Unconfirmed {
		if open, ok := prev.Known[port]; ok {
			h.TCP.Known[port] = open
		}
	}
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
			if h == nil || (h.Boot != "" && (h.Since == nil || h.TCP != nil)) ||
				(h.TCP != nil && h.TCP.Known == nil) || (h.Boot == "" && h.TCP == nil && h.FailedAt == nil) {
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

func (db *store) record(o observation) error {
	h := db.hosts[o.host]
	if h == nil {
		h = &history{}
		db.hosts[o.host] = h
	}
	lines := h.update(o)
	if lines != "" {
		if _, err := db.log.WriteString(lines); err != nil {
			return err
		}
		if err := db.log.Sync(); err != nil {
			return err
		}
		fmt.Print(lines)
	}
	// Evitar una reescritura por segundo cuando no hay cambios.
	if lines != "" || time.Since(db.saved) >= time.Minute {
		return db.save()
	}
	return nil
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
