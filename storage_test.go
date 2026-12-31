package main

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
)

func TestVolumeBudget(t *testing.T) {
	s := testServer(t)
	tr := transport(func(r *http.Request) (*http.Response, error) {
		body := `{"volumes":[{"project":"default","id":"vol","name":"base","diskMiB":10}]}`
		if r.Method == "POST" {
			body = `{"id":"vol","name":"base","project":"default","diskMiB":20}`
		}
		return &http.Response{Body: io.NopCloser(strings.NewReader(body)), StatusCode: 200}, nil
	})
	s.agents["a"] = agent{"a", &http.Client{Transport: tr}}
	for size, code := range map[int]int{8: 400, 20: 200, 2000: 409} {
		check(t, request(s, s.admin, "POST", "volumes/vol/grow", map[string]int{"diskMiB": size}), code)
	}
}
func TestStackRetryAndScale(t *testing.T) {
	sock := os.Getenv("SHOAL_TEST_SOCKET")
	if sock == "" {
		t.Skip("use make integration")
	}
	s := testServer(t)
	s.agents["node"] = connect("node", sock)
	node := map[string]any{"count": 1, "name": "web", "network": "lan", "image": "harbor.bin", "flavor": "t1.nano"}
	spec := map[string]any{"name": "retry", "project": "default", "nodes": []any{node}}
	w := request(s, s.admin, "POST", "stacks", spec)
	check(t, w, 201)
	var first, expanded stack
	json.Unmarshal(w.Body.Bytes(), &first)
	path := "stacks/default/retry"
	node["count"] = 2
	w = request(s, s.admin, "PUT", path, spec)
	check(t, w, 200)
	json.Unmarshal(w.Body.Bytes(), &expanded)
	if len(expanded.Members) != 2 || expanded.Members[0] != first.Members[0] || strings.Contains(w.Body.String(), "specHashes") {
		t.Fatal(w.Body)
	}
	node["flavor"] = "t1.small"
	check(t, request(s, s.admin, "PUT", path, spec), 409)
	node["flavor"] = "t1.nano"
	missing := "instances/" + first.Members[0]
	check(t, request(s, s.admin, "POST", missing+"/stop", nil), 200)
	check(t, request(s, s.admin, "DELETE", missing, nil), 200)
	if !strings.Contains(request(s, s.admin, "GET", "stacks", nil).Body.String(), "degraded") {
		t.Fatal("missing drift")
	}
	w = request(s, s.admin, "PUT", path, spec)
	check(t, w, 200)
	var repaired stack
	json.Unmarshal(w.Body.Bytes(), &repaired)
	if repaired.Members[0] == first.Members[0] || repaired.Members[1] != expanded.Members[1] {
		t.Fatal("incorrect repair")
	}
	for _, id := range repaired.Members {
		check(t, request(s, s.admin, "POST", "instances/"+id+"/stop", nil), 200)
	}
	check(t, request(s, s.admin, "DELETE", path, nil), 200)
}
