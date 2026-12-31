package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// Collectors read the last sample without triggering any guest RPCs.
func (s *server) metrics(w http.ResponseWriter, r *http.Request) {
	s.mu.RLock()
	who, ok := s.requestUser(r)
	s.mu.RUnlock()
	if !ok || who.Role != "admin" {
		http.Error(w, "admin required", 403)
		return
	}
	t := &s.telemetry
	t.mu.Lock()
	latest := map[string]reading{}
	for _, v := range t.Samples {
		latest[v.Host] = v
	}
	alerts := len(t.Alerts)
	t.mu.Unlock()
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	fmt.Fprintf(w, "shoal_alerts %d\n", alerts)
	for name, v := range latest {
		online := 0
		if v.Online {
			online = 1
		}
		for k, x := range map[string]any{"host_up": online, "guests": v.Guests, "allocated_ram_mib": v.RAM, "allocated_disk_mib": v.Disk, "sample_timestamp_seconds": v.At, "guest_cpu_seconds": float64(v.CPU) / 1e9, "guest_rx_bytes": v.RX, "guest_tx_bytes": v.TX} {
			fmt.Fprintf(w, "shoal_%s{host=%q} %v\n", k, name, x)
		}
	}
}
func (s *server) webhook(ctx context.Context, endpoint string) error {
	u, e := url.Parse(endpoint)
	if e != nil || u.Host == "" || u.Scheme != "https" || u.User != nil || u.Fragment != "" || u.RawQuery != "" {
		return errors.New("alerts require HTTPS endpoint without credentials")
	}
	s.notices = make(chan []byte, 128)
	c := http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case payload := <-s.notices:
				for attempt := 0; attempt < 3; attempt++ {
					req, err := http.NewRequestWithContext(ctx, "POST", endpoint, bytes.NewReader(payload))
					if err != nil {
						break
					}
					req.Header.Set("Content-Type", "application/json")
					if token := strings.TrimSpace(os.Getenv("SHOAL_ALERT_TOKEN")); token != "" {
						req.Header.Set("Authorization", "Bearer "+token)
					}
					resp, err := c.Do(req)
					if err == nil {
						resp.Body.Close()
						if resp.StatusCode >= 200 && resp.StatusCode < 300 {
							break
						}
					}
					if attempt == 2 {
						log.Print("alert webhook failed, see alerts.ndjson")
						break
					}
					select {
					case <-ctx.Done():
						return
					case <-time.After(time.Second << attempt):
					}
				}
			}
		}
	}()
	return nil
}
func (s *server) notify(v any) {
	if s.notices == nil {
		return
	}
	b, e := json.Marshal(v)
	if e != nil {
		return
	}
	select {
	case s.notices <- b:
	default:
		log.Print("webhook queue full, see local alerts")
	}
}
