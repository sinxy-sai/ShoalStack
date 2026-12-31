package main

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestLedgerBoundaries(t *testing.T) {
	s := testServer(t)
	start := time.Date(2026, 1, 31, 23, 59, 55, 0, time.UTC).Unix()
	v := inventory{Hosts: []host{{Name: "n", Online: true}}, Instances: []instance{{machine: machine{Project: "default", CPUs: 1}, State: "running"}}}
	s.db.Rates = prices{CPU: 7200}
	s.db.Tariffs = []tariff{{start + 10, prices{CPU: 3600}, s.db.Rates}}
	for _, at := range []int64{start, start + 15, start + 90} {
		if e := s.meter(v, at); e != nil {
			t.Fatal(e)
		}
	}
	bills := s.db.Bills
	if len(bills) != 2 || bills[0].Seconds != 5 || bills[0].Cost != 5 || bills[1].Seconds != 10 || bills[1].Cost != 15 || bills[1].Gaps != 75 {
		t.Fatal(bills)
	}
}
func TestMetricScope(t *testing.T) {
	s := testServer(t)
	key, _ := s.add(project{"p", 1, 64, 32})
	s.sample(inventory{Hosts: []host{{Name: "n", Online: true}}}, 10)
	if !strings.Contains(request(s, s.admin, "GET", "metrics", nil).Body.String(), `shoal_host_up{host="n"} 1`) {
		t.Fatal("missing metrics")
	}
	check(t, request(s, key, "GET", "metrics", nil), 403)
	if s.webhook(context.Background(), "http://test.invalid") == nil {
		t.Fatal("insecure alert endpoint")
	}
}

func TestDeletedProjectArchive(t *testing.T) {
	s := testServer(t)
	s.agents["n"] = agent{"n", &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("{}"))}, nil
	})}}
	if _, err := s.add(project{"retired", 1, 64, 32}); err != nil {
		t.Fatal(err)
	}
	s.db.Bills = []statement{{Project: "retired", Month: "2026-01", Cost: 1234}}
	check(t, request(s, s.admin, "DELETE", "projects/retired", nil), 200)
	if e := s.load(); e != nil {
		t.Fatal(e)
	}
	key, err := s.add(project{"retired", 1, 64, 32})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(request(s, s.admin, "GET", "billing", nil).Body.String(), "1234") || strings.Contains(request(s, key, "GET", "billing", nil).Body.String(), "1234") {
		t.Fatal("history lost or leaked to replacement project")
	}
}
