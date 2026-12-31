package main

import "testing"

func TestCatalog(t *testing.T) {
	s := testServer(t)
	token, _ := s.add(project{"team", 2, 128, 4})
	f := flavor{4, "standard.x86", 8192, 102400}
	check(t, request(s, token, "POST", "flavors", f), 403)
	check(t, request(s, s.admin, "POST", "flavors", f), 201)
	if s.load() != nil || len(s.db.Flavors) != 1 || s.db.Flavors[0] != f {
		t.Fatal("lost flavor")
	}
	check(t, request(s, s.admin, "POST", "flavors", f), 409)
	check(t, request(s, s.admin, "DELETE", "flavors/standard.x86", nil), 200)
	f.Memory = 99999
	check(t, request(s, s.admin, "POST", "flavors", f), 400)
	if !x86("os.qcow2") || !x86("os.iso") || x86("demo.bin") {
		t.Fatal("architecture")
	}
}
