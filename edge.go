package main

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"sync"
	"time"
)

type edgeRule struct {
	policy
	HealthPath  string `json:"healthPath,omitempty"`
	Certificate string `json:"certificate,omitempty"`
	Key         string `json:"key,omitempty"`
}

func (r edgeRule) validateRule() error {
	if err := r.validate(); err != nil {
		return err
	}
	if r.HealthPath != "" {
		u, err := url.ParseRequestURI(r.HealthPath)
		if err != nil || u.Host != "" || u.IsAbs() || u.Path == "" || u.Path[0] != '/' || r.Protocol != "http" {
			return errors.New("require an HTTP health path")
		}
	}
	if (r.Certificate == "") != (r.Key == "") || r.Certificate != "" && r.Protocol != "http" {
		return errors.New("expected paired HTTP TLS credentials")
	}
	return nil
}
func (r edgeRule) healthy(ctx context.Context, m member) bool {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if r.HealthPath == "" {
		c, e := (&net.Dialer{}).DialContext(ctx, "tcp", m.Address)
		if e != nil {
			return false
		}
		c.Close()
		return true
	}
	client := http.Client{Transport: &http.Transport{DisableKeepAlives: true}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, e := http.NewRequestWithContext(ctx, "GET", "http://"+m.Address+r.HealthPath, nil)
	if e != nil {
		return false
	}
	res, e := client.Do(req)
	if e != nil {
		return false
	}
	res.Body.Close()
	return res.StatusCode >= 200 && res.StatusCode < 300
}
func (r edgeRule) probe(ctx context.Context, s *service) {
	var wg sync.WaitGroup
	for _, m := range r.Members {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ready := r.healthy(ctx, m)
			s.mu.Lock()
			s.ready[m.ID] = ready
			s.mu.Unlock()
		}()
	}
	wg.Wait()
}
func (r edgeRule) listen() (net.Listener, error) {
	if e := r.validateRule(); e != nil {
		return nil, e
	}
	if r.Certificate != "" {
		pair, e := tls.LoadX509KeyPair(r.Certificate, r.Key)
		if e != nil {
			return nil, e
		}
		return tls.Listen("tcp", r.Listen, &tls.Config{Certificates: []tls.Certificate{pair}, MinVersion: tls.VersionTLS12})
	}
	return net.Listen("tcp", r.Listen)
}

// Edge processes have no credentials for the cloud registry or compute nodes.
func (r edgeRule) run(ctx context.Context, l net.Listener) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	s := r.service()
	r.probe(ctx, s)
	go func() {
		tick := time.NewTicker(5 * time.Second)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				r.probe(ctx, s)
			}
		}
	}()
	return s.listen(ctx, l)
}
func runEdge(ctx context.Context, file string) error {
	data, e := os.ReadFile(file)
	if e != nil {
		return e
	}
	var rules []edgeRule
	if json.Unmarshal(data, &rules) != nil || len(rules) < 1 || len(rules) > 32 {
		return errors.New("expected 1..32 static edge services")
	}
	var listeners []net.Listener
	defer func() {
		for _, l := range listeners {
			l.Close()
		}
	}()
	for _, r := range rules {
		l, e := r.listen()
		if e != nil {
			return fmt.Errorf("listen %s: %w", r.Name, e)
		}
		listeners = append(listeners, l)
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan error, len(rules))
	for i, r := range rules {
		go func() { done <- r.run(ctx, listeners[i]) }()
	}
	var first error
	for range rules {
		e := <-done
		if e != nil && first == nil {
			first = e
		}
		cancel()
	}
	return first
}
func (s *service) listen(ctx context.Context, l net.Listener) error {
	if s.Protocol == "http" {
		web := http.Server{Handler: s, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: time.Minute}
		done := make(chan struct{})
		stop := context.AfterFunc(ctx, func() {
			defer close(done)
			deadline, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			if web.Shutdown(deadline) != nil {
				web.Close()
			}
		})
		e := web.Serve(l)
		if !stop() {
			<-done
		}
		if errors.Is(e, http.ErrServerClosed) {
			return nil
		}
		return e
	}
	stop := context.AfterFunc(ctx, func() { l.Close() })
	defer stop()
	var sessions sync.WaitGroup
	for {
		c, e := l.Accept()
		if e != nil {
			if ctx.Err() == nil {
				return e
			}
			done := make(chan struct{})
			go func() { sessions.Wait(); close(done) }()
			select {
			case <-done:
			case <-time.After(30 * time.Second):
			}
			return nil
		}
		sessions.Add(1)
		go func() { defer sessions.Done(); s.proxy(c) }()
	}
}
