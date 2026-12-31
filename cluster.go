package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"sync"
	"time"
)

type endpoint struct {
	addr string
	t    *http.Transport
}

func (e endpoint) RoundTrip(r *http.Request) (*http.Response, error) {
	req := r.Clone(r.Context())
	req.URL.Scheme = "https"
	req.URL.Host = e.addr
	req.Host = e.addr
	return e.t.RoundTrip(req)
}
func (s *server) register(path string) error {
	var cfg struct {
		CA, Cert, Key string
		Nodes         map[string]string
	}
	b, e := os.ReadFile(path)
	if e != nil {
		return e
	}
	if json.Unmarshal(b, &cfg) != nil || len(cfg.Nodes) == 0 {
		return errors.New("invalid node registry")
	}
	cert, e := tls.LoadX509KeyPair(cfg.Cert, cfg.Key)
	if e != nil {
		return e
	}
	b, e = os.ReadFile(cfg.CA)
	if e != nil {
		return e
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(b) {
		return errors.New("invalid node CA")
	}
	for id, addr := range cfg.Nodes {
		host, port, e := net.SplitHostPort(addr)
		if e != nil || host == "" || port == "" || !slug.MatchString(id) || s.agents[id].http != nil {
			return errors.New("invalid or duplicate remote node")
		}
		tr := &http.Transport{TLSClientConfig: &tls.Config{Certificates: []tls.Certificate{cert}, ServerName: id, RootCAs: roots, MinVersion: tls.VersionTLS13}}
		s.agents[id] = agent{id, &http.Client{Timeout: 5 * time.Minute, Transport: endpoint{addr, tr}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
		s.sockets[id] = "peer:" + id
	}
	return nil
}

type nodeCache struct {
	mu     sync.Mutex
	recent map[string]report
}

func (s *server) observe(r report) report {
	s.cache.mu.Lock()
	defer s.cache.mu.Unlock()
	if s.cache.recent == nil {
		s.cache.recent = map[string]report{}
	}
	if r.Online {
		r.LastSeen = time.Now().Unix()
		s.cache.recent[r.Name] = r
	} else if old, ok := s.cache.recent[r.Name]; ok {
		r.LastSeen = old.LastSeen
		r.reserved = old.Domains
		r.held = old.Volumes
	}
	return r
}

// Stale resources count against quotas but cannot be targeted for operations.
func (v inventory) reservedInventory() (inventory, bool) {
	if len(v.Hosts) == 0 {
		return v, false
	}
	for _, h := range v.Hosts {
		if len(h.Faults) > 0 {
			return v, false
		}
		if !h.Online {
			if h.LastSeen == 0 {
				return v, false
			}
			v.Instances = append(v.Instances, h.reserved...)
			v.Volumes = append(v.Volumes, h.held...)
		}
	}
	return v, true
}
func (s *server) heartbeat(ctx context.Context) {
	tick := time.NewTicker(15 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if !s.writer.TryLock() {
				v := s.scan(ctx)
				if s.store == nil || s.store.transaction(nil) == nil {
					s.sample(v, time.Now().Unix())
				}
				continue
			}
			v := s.scan(ctx)
			s.mu.Lock()
			if s.store == nil || s.store.transaction(nil) == nil {
				s.reclaim(ctx, v)
				s.measure(v, time.Now().Unix())
			}
			s.mu.Unlock()
			s.writer.Unlock()
		}
	}
}
func (a agent) alive(ctx context.Context) bool {
	tr := a.http.Transport
	if wrapped, ok := tr.(epochTransport); ok {
		tr = wrapped.base
	}
	if _, remote := tr.(endpoint); !remote {
		return true
	}
	var v struct {
		Name    string
		Version int
	}
	return a.call(ctx, "GET", "heartbeat", nil, &v) == nil && v.Name == a.name && v.Version == 1
}
func (s *server) invalidate() { s.cache.mu.Lock(); defer s.cache.mu.Unlock(); s.cache.recent = nil }
