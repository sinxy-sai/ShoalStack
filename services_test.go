package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestProxyAndScaling(t *testing.T) {
	proxy := func(msg string) string {
		h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, msg) }))
		t.Cleanup(h.Close)
		return strings.TrimPrefix(h.URL, "http://")
	}
	p := policy{"front", "p", "127.0.0.1:9090", "http", 1, 2, []member{{"a", proxy("a")}, {"b", proxy("b")}}}
	if e := p.validate(); e != nil {
		t.Fatal(e)
	}
	s := p.service()
	call := func() string {
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
		return w.Body.String()
	}
	if !strings.Contains(call(), "no healthy") {
		t.Fatal("unhealthy upstream")
	}
	s.ready["a"] = true
	s.ready["b"] = true
	if call()+call() != "ab" {
		t.Fatal("rotation")
	}
	v := inventory{Hosts: []host{{Name: "node", Online: true}}, Instances: []instance{
		{machine: machine{ID: "a", Project: "p", Image: "a.raw"}, State: "running"},
		{machine: machine{ID: "b", Project: "p", Image: "a.raw"}, State: "stopped"}}}
	now := time.Now()
	s.active["a"] = 2
	if d, op := s.plan(v, now); d.ID != "b" || op != "start" {
		t.Fatal(op, d)
	}
	v.Instances[1].State = "running"
	s.active["a"] = 0
	if _, op := s.plan(v, now); op != "" {
		t.Fatal("cooldown")
	}
	for i := 0; i < 3; i++ {
		if _, op := s.plan(v, now.Add(time.Minute)); op != "" {
			t.Fatal("early shutdown")
		}
	}
	if d, op := s.plan(v, now.Add(time.Minute)); d.ID != "b" || op != "shutdown" {
		t.Fatal(op, d)
	}
	if call()+call() != "aa" {
		t.Fatal("not drained")
	}
}
