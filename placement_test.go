package main

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestHardPlacement(t *testing.T) {
	s := testServer(t)
	s.placement.CPU = map[string]int{"default": 2}
	h := host{Name: "a", Online: true, Images: []string{"os.raw"}, Slots: 2, Memory: 2048, Storage: 2048, CPU: 4, Zone: "a"}
	b := h
	b.Name = "b"
	b.Zone = "b"
	b.KVM = true
	v := inventory{Hosts: []host{h, b}}
	m := machine{Project: "default", Memory: 128, Disk: 32, CPUs: 2, Image: "os.raw"}
	u, e := s.candidates(v, v, &m, launchRequest{RequireKVM: true, Zone: "b"})
	if e != nil || u.place(m, "") != "b" || u.place(m, "a") != "" {
		t.Fatal(u, e)
	}
	v.Instances = []instance{{machine: m}}
	if _, e := s.candidates(v, v, &m, launchRequest{}); e == nil {
		t.Fatal("vCPU quota")
	}
}
func TestReplicate(t *testing.T) {
	s := testServer(t)
	sum := strings.Repeat("a", 64)
	tr := transport(func(r *http.Request) (*http.Response, error) {
		body, status := "abcd", 200
		if r.URL.Path == "/v1/host" {
			body = `{"digestCheck":true}`
		}
		if r.Method == "PUT" {
			b, _ := io.ReadAll(r.Body)
			if string(b) != "abcd" || r.Header.Get("X-Shoal-Image-SHA256") != sum {
				t.Fatal("copy")
			}
			body = `{"name":"os.raw","bytes":4,"sha256":"` + sum + `"}`
			status = 201
		}
		return &http.Response{StatusCode: status, ContentLength: int64(len(body)), Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	for _, id := range []string{"a", "b"} {
		s.agents[id] = agent{id, &http.Client{Transport: tr}}
	}
	input := map[string]string{"source": "a", "target": "b", "sha256": sum}
	check(t, request(s, s.admin, "POST", "replicas/os.raw", input), 201)
	s.placement.Digests = map[string]string{"os.raw": strings.Repeat("b", 64)}
	check(t, request(s, s.admin, "POST", "replicas/os.raw", input), 400)
}
