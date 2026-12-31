package main

import "testing"

func TestEvacuationLimits(t *testing.T) {
	a := host{Name: "a", Fabric: "lan", PoolID: "pool", Online: true, Maintenance: true, PortFilter: true}
	b := host{Name: "b", Fabric: "lan", PoolID: "pool", Online: true, Slots: 2, Memory: 1024, Storage: 500, Images: []string{"pc.x86"}, PortFilter: true}
	d := instance{machine: machine{Image: "pc.x86", ID: "x", Memory: 128, Disk: 20}, Host: "a", State: "running"}
	v := inventory{Hosts: []host{a, b}, Instances: []instance{d}}
	if r := v.destination(d, a); r.To != "b" {
		t.Fatal(r)
	}
	for _, mutate := range []func(*host){func(h *host) { h.Fabric = "other" }, func(h *host) { h.PortFilter = false }, func(h *host) { h.PoolID = "other" }, func(h *host) { h.Maintenance = true }} {
		v.Hosts[1] = b
		mutate(&v.Hosts[1])
		if r := v.destination(d, a); r.To != "" || r.Reason == "" {
			t.Fatal(r)
		}
	}
	v.Hosts[1] = b
	v.Volumes = []volume{{Attached: d.ID}}
	if r := v.destination(d, a); r.To != "" || r.Reason == "" {
		t.Fatal(r)
	}
}
