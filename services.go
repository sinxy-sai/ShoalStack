package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"net/url"
	"os"
	"slices"
	"sync"
	"time"
)

// Bind addresses and backend endpoints are supplied by the operator only.
type member struct {
	ID      string `json:"id"`
	Address string `json:"address"`
}
type policy struct {
	Name     string   `json:"name"`
	Project  string   `json:"project"`
	Listen   string   `json:"listen"`
	Protocol string   `json:"protocol"`
	Min      int      `json:"min"`
	Target   int      `json:"target"`
	Members  []member `json:"members"`
}
type service struct {
	policy
	mu           sync.Mutex
	next         int
	ready, drain map[string]bool
	active       map[string]int
	last         time.Time
	idle         int
	drainingAt   time.Time
}

func (p policy) validate() error {
	bad := errors.New("invalid service configuration")
	if !slug.MatchString(p.Name) || !slug.MatchString(p.Project) || p.Protocol != "tcp" && p.Protocol != "http" || p.Min < 1 || p.Min > len(p.Members) || len(p.Members) > 32 || p.Target < 1 {
		return bad
	}
	if _, e := netip.ParseAddrPort(p.Listen); e != nil {
		return bad
	}
	seen := map[string]bool{}
	for _, m := range p.Members {
		a, e := netip.ParseAddrPort(m.Address)
		if e != nil || !a.IsValid() || a.Addr().IsUnspecified() || a.Port() == 0 || !slug.MatchString(m.ID) || seen[m.ID] || seen[m.Address] || m.Address == p.Listen {
			return bad
		}
		seen[m.ID] = true
		seen[m.Address] = true
	}
	return nil
}
func (p policy) service() *service {
	return &service{policy: p, ready: map[string]bool{}, active: map[string]int{}, drain: map[string]bool{}}
}
func (s *service) take() (string, func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for range s.Members {
		m := s.Members[s.next]
		s.next = (s.next + 1) % len(s.Members)
		if !s.ready[m.ID] || s.drain[m.ID] {
			continue
		}
		s.active[m.ID]++
		return m.Address, func() { s.mu.Lock(); defer s.mu.Unlock(); s.active[m.ID]-- }
	}
	return "", nil
}
func (s *service) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	addr, done := s.take()
	if done == nil {
		http.Error(w, "no healthy upstream", 503)
		return
	}
	defer done()
	p := httputil.ReverseProxy{Rewrite: func(req *httputil.ProxyRequest) {
		req.SetURL(&url.URL{Scheme: "http", Host: addr})
		req.SetXForwarded()
	}}
	p.ServeHTTP(w, r)
}
func (s *service) proxy(c net.Conn) {
	defer c.Close()
	addr, done := s.take()
	if done == nil {
		return
	}
	defer done()
	out, e := net.DialTimeout("tcp", addr, 3*time.Second)
	if e != nil {
		return
	}
	defer out.Close()
	until := time.Now().Add(24 * time.Hour)
	c.SetDeadline(until)
	out.SetDeadline(until)
	go func() { io.Copy(out, c); out.(*net.TCPConn).CloseWrite() }()
	io.Copy(c, out)
}
func (s *service) serve(ctx context.Context, l net.Listener) {
	stop := context.AfterFunc(ctx, func() { l.Close() })
	defer stop()
	if s.Protocol == "http" {
		web := http.Server{Handler: s, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: time.Minute}
		defer web.Close()
		web.Serve(l)
		return
	}
	for {
		c, e := l.Accept()
		if e != nil {
			return
		}
		go s.proxy(c)
	}
}

// Use a pre-provisioned pool. Scale down only an idle, explicitly enrolled VM.
// Remove it from rotation before ACPI shutdown, never force-delete an instance.
func (p *service) plan(v inventory, now time.Time) (instance, string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	var up, down []instance
	load := 0
	for _, m := range p.Members {
		i := slices.IndexFunc(v.Instances, func(d instance) bool { return d.Project == p.Project && d.ID == m.ID })
		if i < 0 {
			p.ready[m.ID] = false
			continue
		}
		d := v.Instances[i]
		load += p.active[m.ID]
		switch d.State {
		case "running":
			up = append(up, d)
		case "stopped":
			down = append(down, d)
			delete(p.drain, m.ID)
			p.ready[m.ID] = false
		default:
			p.ready[m.ID] = false
		}
	}
	if !v.complete() || now.Sub(p.last) < time.Minute {
		return instance{}, ""
	}
	healthy := 0
	for _, d := range up {
		if p.drain[d.ID] {
			// A successful ACPI request does not mean the guest actually stopped.
			// Never start a second drain while the first one is unconfirmed.
			if now.Sub(p.drainingAt) >= 2*time.Minute {
				delete(p.drain, d.ID)
				p.last = now
				p.idle = 0
			}
			return instance{}, ""
		}
		if p.ready[d.ID] {
			healthy++
		}
	}
	if len(up) < p.Min || load >= len(up)*p.Target {
		p.idle = 0
		if len(down) > 0 {
			p.last = now
			return down[0], "start"
		}
	} else if len(up) > p.Min && load*2 < (len(up)-1)*p.Target {
		p.idle++
		if p.idle >= 4 {
			for i := len(up) - 1; i >= 0; i-- {
				d := up[i]
				if (!p.ready[d.ID] || healthy > p.Min) && x86(d.Image) && p.active[d.ID] == 0 && !p.drain[d.ID] {
					p.drainingAt = now
					p.drain[d.ID] = true
					p.last = now
					p.idle = 0
					return d, "shutdown"
				}
			}
		}
	} else {
		p.idle = 0
	}
	return instance{}, ""
}
func (s *server) reconcile(ctx context.Context) {
	s.writer.Lock()
	s.mu.Lock()
	if s.store != nil && s.store.transaction(nil) != nil {
		s.mu.Unlock()
		s.writer.Unlock()
		return
	}
	v := s.scan(ctx)
	for _, p := range s.services {
		d, op := p.plan(v, time.Now())
		if op == "" {
			continue
		}
		err := s.agents[d.Host].call(ctx, "POST", "domains/"+d.ID+"/"+op, nil, &struct{}{})
		if err != nil {
			p.mu.Lock()
			delete(p.drain, d.ID)
			p.mu.Unlock()
			log.Printf("scaling %s: %v", p.Name, err)
		} else {
			s.audit(d, "auto-"+op)
		}
	}
	s.mu.Unlock()
	s.writer.Unlock()
	var wg sync.WaitGroup
	for _, p := range s.services {
		for _, m := range p.Members {
			wg.Add(1)
			go func() {
				defer wg.Done()
				ok := slices.ContainsFunc(v.Instances, func(d instance) bool { return d.Project == p.Project && d.ID == m.ID && d.State == "running" })
				if ok {
					c, e := net.DialTimeout("tcp", m.Address, time.Second)
					ok = e == nil
					if ok {
						c.Close()
					}
				}
				p.mu.Lock()
				p.ready[m.ID] = ok
				p.mu.Unlock()
			}()
		}
	}
	wg.Wait()
}
func (s *server) startServices(ctx context.Context, file string) error {
	b, e := os.ReadFile(file)
	if e != nil {
		return e
	}
	var configs []policy
	if json.Unmarshal(b, &configs) != nil || len(configs) == 0 || len(configs) > 32 {
		return errors.New("expected 1-32 services")
	}
	used := map[string]bool{}
	var listeners []net.Listener
	for _, p := range configs {
		if err := p.validate(); err != nil || used[p.Name] || s.project(p.Project) == nil {
			return errors.New("invalid service or project")
		}
		used[p.Name] = true
		for _, m := range p.Members {
			if used["/"+m.ID] {
				return errors.New("member already enrolled")
			}
			used["/"+m.ID] = true
		}
		s.services = append(s.services, p.service())
	}
	for _, p := range s.services {
		l, e := net.Listen("tcp", p.Listen)
		if e != nil {
			for _, prev := range listeners {
				prev.Close()
			}
			return e
		}
		listeners = append(listeners, l)
	}
	for i, p := range s.services {
		go p.serve(ctx, listeners[i])
	}
	go func() {
		t := time.NewTicker(15 * time.Second)
		defer t.Stop()
		for {
			if ctx.Err() != nil {
				return
			}
			s.reconcile(ctx)
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
	return nil
}
func (s *server) serviceStatus(scope string) []any {
	out := []any{}
	for _, p := range s.services {
		if scope != "" && scope != p.Project {
			continue
		}
		p.mu.Lock()
		n, active := 0, 0
		for _, m := range p.Members {
			if p.ready[m.ID] && !p.drain[m.ID] {
				n++
			}
			active += p.active[m.ID]
		}
		out = append(out, map[string]any{"project": p.Project, "name": p.Name, "healthy": n, "active": active, "capacity": len(p.Members)})
		p.mu.Unlock()
	}
	return out
}
