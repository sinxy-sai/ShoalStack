package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMonitoring(t *testing.T) {
	s := testServer(t)
	s.sample(inventory{Hosts: []host{{Name: "node1"}}}, 1)
	check(t, request(s, "secret-user-token", "POST", "instances", map[string]string{"userData": "private"}), 401)
	key, _ := s.add(project{"test", 1, 128, 256})
	check(t, request(s, key, "GET", "monitoring", nil), 403)
	res := request(s, s.admin, "GET", "monitoring", nil)
	check(t, res, 200)
	if !strings.Contains(res.Body.String(), "node1 offline") || !strings.Contains(res.Body.String(), "anonymous") {
		t.Fatal(res.Body.String())
	}
	s.sample(inventory{Hosts: []host{{Name: "node1", Online: true}}}, 2)
	if len(s.telemetry.Alerts) != 0 {
		t.Fatal("alert not resolved")
	}
	b, e := os.ReadFile(filepath.Join(s.dir, "audit.ndjson"))
	if e != nil || strings.Contains(string(b), "private") || strings.Contains(string(b), "secret-user-token") {
		t.Fatal(e)
	}
}
