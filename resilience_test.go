package main

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestDrainTimeoutKeepsFloor(t *testing.T) {
	p := policy{Min: 1, Target: 2, Project: "p", Members: []member{{ID: "a"}, {ID: "b"}}}.service()
	v := inventory{Hosts: []host{{Name: "n", Online: true}}}
	for _, m := range p.Members {
		p.ready[m.ID] = true
		v.Instances = append(v.Instances, instance{machine: machine{ID: m.ID, Image: "disk.raw", Project: "p"}, State: "running"})
	}
	for i := 0; i < 13; i++ {
		p.plan(v, time.Unix(1000+int64(i)*15, 0))
		_, done := p.take()
		if done == nil {
			t.Fatal("no routable member", i)
		}
		done()
	}
	if len(p.drain) != 0 {
		t.Fatal("ACPI timeout did not rejoin service")
	}
	p.ready["b"] = false
	for i := 0; i < 6; i++ {
		if d, op := p.plan(v, time.Unix(2000+int64(i)*15, 0)); op == "shutdown" && d.ID == "a" {
			t.Fatal("drained last healthy")
		}
	}
}
func TestReclaimProof(t *testing.T) {
	s := testServer(t)
	s.db.Subnets = []subnet{{Project: "default", VPC: "prod", Name: "lan", CIDR: "192.168.1.0/29"}}
	m := machine{ID: "vm-pending", Image: "test.raw", Network: "lan", Project: "default"}
	if e := s.reserveOn(&m, "a"); e != nil {
		t.Fatal(e)
	}
	ack := "other"
	s.agents["a"] = agent{"a", &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"cancelled":"` + ack + `"}`))}, nil
	})}}
	v := inventory{Hosts: []host{{Name: "a", Online: true}}}
	s.reclaim(context.Background(), v)
	if len(s.db.Leases) != 1 {
		t.Fatal("unexpected release")
	}
	ack = m.ID
	v.Hosts[0].Online = false
	s.reclaim(context.Background(), v)
	if len(s.db.Leases) != 1 {
		t.Fatal("incomplete inventory")
	}
	v.Hosts[0].Online = true
	s.reclaim(context.Background(), v)
	if len(s.db.Leases) != 0 {
		t.Fatal("reservation held")
	}
}
func TestFabricAndUnknown(t *testing.T) {
	s := testServer(t)
	a := host{Name: "a", Online: true, Images: []string{"a.bin"}, Memory: 64, Slots: 3, Storage: 128, UsedRAM: 32, Fabric: "first"}
	b := a
	b.Name = "b"
	b.UsedRAM = 0
	b.Fabric = "second"
	m := machine{ID: "one", Project: "default", Network: "n", Memory: 8, Disk: 2, Image: "a.bin"}
	v := inventory{Hosts: []host{a, b}, Instances: []instance{{machine: m, Host: "a"}}}
	m.ID = "two"
	if v.place(m, "") != "a" {
		t.Fatal("split segment")
	}
	s.observe(report{host: a, Domains: v.Instances})
	v = inventory{Hosts: []host{s.observe(report{host: host{Name: "a"}}).host}}
	o := s.summary(v, "default")
	if len(o.Instances) != 1 || o.Instances[0].State != "unknown" || len(v.Instances) != 0 || v.stale("one", "else") {
		t.Fatal("stale inventory")
	}
}
