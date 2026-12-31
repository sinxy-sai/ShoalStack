package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

type reading struct {
	At     int64  `json:"at"`
	Host   string `json:"host"`
	Online bool   `json:"online"`
	Guests int    `json:"guests"`
	RAM    int    `json:"usedMiB"`
	Disk   int    `json:"usedDiskMiB"`
	CPU    uint64 `json:"cpuNs"`
	RX     uint64 `json:"rxBytes"`
	TX     uint64 `json:"txBytes"`
}
type entry struct {
	At     int64  `json:"at"`
	User   string `json:"user"`
	Scope  string `json:"scope"`
	Action string `json:"action"`
	Status int    `json:"status"`
}
type telemetry struct {
	mu      sync.Mutex
	Samples []reading `json:"samples"`
	Alerts  []string  `json:"alerts"`
	Audit   []entry   `json:"audit"`
}

func (s *server) appendLog(file string, v any) {
	if file == "alerts" {
		s.notify(v)
	}
	path := filepath.Join(s.dir, file+".ndjson")
	if info, e := os.Stat(path); e == nil && info.Size() > 16<<20 {
		if e = os.Rename(path, path+".1"); e != nil {
			log.Print("log rotation: ", e)
			return
		}
	}
	f, e := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if e != nil {
		log.Print("log unavailable: ", e)
		return
	}
	defer f.Close()
	if e = json.NewEncoder(f).Encode(v); e != nil {
		log.Print("log write failed: ", e)
	}
}
func (s *server) sample(v inventory, now int64) {
	t := &s.telemetry
	t.mu.Lock()
	defer t.mu.Unlock()
	active := []string{}
	for _, h := range v.Hosts {
		r := reading{At: now, Host: h.Name, Online: h.Online, Guests: h.UsedSlots, RAM: h.UsedRAM, Disk: h.UsedDisk}
		if !h.Online {
			active = append(active, h.Name+" offline")
		} else {
			if len(h.Faults) > 0 {
				active = append(active, h.Name+" quarantine")
			}
			if h.Memory > 0 && 100*h.UsedRAM >= 90*h.Memory {
				active = append(active, h.Name+" RAM >= 90%")
			}
			if h.Storage > 0 && 100*h.UsedDisk >= 90*h.Storage {
				active = append(active, h.Name+" disk >= 90%")
			}
		}
		for _, d := range v.Instances {
			if d.Host != h.Name {
				continue
			}
			r.CPU += d.CPU
			r.RX += d.Rx
			r.TX += d.Tx
			if d.State == "error" {
				active = append(active, d.Project+"/"+d.ID+" error")
			}
		}
		t.Samples = append(t.Samples, r)
		s.appendLog("metrics", r)
	}
	if n := len(t.Samples) - 2048; n > 0 {
		t.Samples = slices.Clone(t.Samples[n:])
	}
	for _, a := range active {
		if !slices.Contains(t.Alerts, a) {
			log.Printf("ALERT %s", a)
			s.appendLog("alerts", map[string]any{"at": now, "alert": a, "active": true})
		}
	}
	for _, a := range t.Alerts {
		if !slices.Contains(active, a) {
			log.Printf("RESOLVED %s", a)
			s.appendLog("alerts", map[string]any{"at": now, "alert": a, "active": false})
		}
	}
	t.Alerts = active
}
func (s *server) logged(who user, r *http.Request, status int) {
	if (r.Method == "GET" || r.Method == "HEAD") && status < 400 && !strings.HasSuffix(r.URL.Path, "/console") {
		return
	}
	actor := who.Name
	if actor == "" {
		actor = "anonymous"
	}
	rec := entry{time.Now().Unix(), actor, who.Project, fmt.Sprintf("%s %.256s", r.Method, r.URL.Path), status}
	t := &s.telemetry
	t.mu.Lock()
	defer t.mu.Unlock()
	t.Audit = append(t.Audit, rec)
	if len(t.Audit) > 500 {
		t.Audit = slices.Clone(t.Audit[1:])
	}
	s.appendLog("audit", rec)
}

type recorder struct {
	http.ResponseWriter
	code int
}

func (r *recorder) WriteHeader(n int) { r.code = n; r.ResponseWriter.WriteHeader(n) }
func (s *server) instrument(m http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.RLock()
		who, _ := s.requestUser(r)
		s.mu.RUnlock()
		res := &recorder{w, 200}
		m.ServeHTTP(res, r)
		s.logged(who, r, res.code)
	})
}
func (s *server) monitor(who user) (any, int, error) {
	if who.Role != "admin" {
		return nil, 403, errors.New("administrator required")
	}
	t := &s.telemetry
	t.mu.Lock()
	defer t.mu.Unlock()
	return map[string]any{"samples": slices.Clone(t.Samples), "alerts": slices.Clone(t.Alerts), "audit": slices.Clone(t.Audit)}, 200, nil
}
