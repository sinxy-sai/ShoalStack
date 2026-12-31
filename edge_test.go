package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestIndependentEdge(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/fail" {
			w.WriteHeader(503)
			return
		}
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "/ready", 302)
			return
		}
		io.WriteString(w, "application")
	}))
	defer backend.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := member{"m", strings.TrimPrefix(backend.URL, "http://")}
	var r edgeRule
	if json.Unmarshal([]byte(`{"name":"front","project":"p","listen":"127.0.0.1:0","protocol":"http","min":1,"target":3,"healthPath":"/ready"}`), &r) != nil {
		t.Fatal("parse")
	}
	r.Members = []member{m}
	for _, path := range []string{"/redirect", "/fail"} {
		r.HealthPath = path
		if r.healthy(ctx, m) {
			t.Fatal("admitted unhealthy backend")
		}
	}
	r.HealthPath = "https://example.invalid"
	if r.validateRule() == nil {
		t.Fatal("external probe accepted")
	}
	r.HealthPath = "/ready"
	l, e := r.listen()
	if e != nil {
		t.Fatal(e)
	}
	done := make(chan error, 1)
	go func() { done <- r.run(ctx, l) }()
	client := &http.Client{Timeout: 4 * time.Second}
	res, e := client.Get("http://" + l.Addr().String() + "/")
	if e != nil {
		t.Fatal(e)
	}
	b, e := io.ReadAll(res.Body)
	res.Body.Close()
	if e != nil || string(b) != "application" {
		t.Fatalf("forward %s %v", b, e)
	}
	cancel()
	select {
	case e := <-done:
		if e != nil {
			t.Fatal(e)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("stuck draining")
	}
}
