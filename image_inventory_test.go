package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestProjectImages(t *testing.T) {
	s := testServer(t)
	s.placement.Visibility = map[string][]string{"private.raw": {"a"}}
	s.placement.Catalog = strings.Repeat("f", 64)
	h := host{Online: true, Name: "node", Images: []string{"private.raw", "app.raw"}, CatalogID: s.placement.Catalog}
	v := inventory{Hosts: []host{h}, Instances: []instance{{machine: machine{ID: "other", Image: "private.raw", Project: "a"}}}}
	if got := s.summary(v, "b"); len(got.Hosts[0].Images) != 1 || got.Hosts[0].Images[0] != "app.raw" {
		t.Fatal(got.Hosts)
	}
	m := machine{Image: "private.raw", Project: "b"}
	if _, err := s.candidates(v, v, &m, launchRequest{}); err == nil {
		t.Fatal("private image allowed")
	}
	visible, _ := json.Marshal(s.imageList(v, "b"))
	if strings.Contains(string(visible), "private.raw") || strings.Contains(string(visible), "other") {
		t.Fatal("visible", string(visible))
	}
	m.Project = "a"
	v.Hosts[0] = h
	if hosts, e := s.candidates(v, v, &m, launchRequest{}); e != nil || len(hosts.Hosts) != 1 {
		t.Fatal(hosts, e)
	}
	v.Hosts[0].CatalogID = ""
	if hosts, e := s.candidates(v, v, &m, launchRequest{}); e != nil || len(hosts.Hosts) != 0 {
		t.Fatal("unsigned host")
	}
}
