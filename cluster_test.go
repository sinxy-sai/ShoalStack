package main

import "testing"

func TestOfflineReservation(t *testing.T) {
	s := testServer(t)
	a := host{Name: "a", Online: true, Images: []string{"os.raw"}, Memory: 512, Storage: 10, Slots: 2}
	b := host{Name: "b"}
	v := inventory{Hosts: []host{a, s.observe(report{host: b}).host}}
	if _, ok := v.reservedInventory(); ok {
		t.Fatal("unknown capacity")
	}
	s.observe(report{host: host{Name: "b", Online: true}, Domains: []instance{{machine: machine{Project: "p", Name: "lost", Memory: 512}}}})
	v.Hosts[1] = s.observe(report{host: b}).host
	q, ok := v.reservedInventory()
	candidate := machine{Project: "p", Name: "ok", Image: "os.raw", Memory: 256, Disk: 1}
	p := project{"p", 1, 512, 20}
	if !ok || p.allows(q, candidate, false) == nil || v.place(candidate, "") != "a" || len(v.Instances) > 0 {
		t.Fatal("unsafe offline placement")
	}
}
