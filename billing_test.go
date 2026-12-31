package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestMetering(t *testing.T) {
	s := testServer(t)
	key, _ := s.add(project{"tenant", 3, 1024, 8192})
	rate := prices{3600, 3600, 3600}
	check(t, request(s, key, "PUT", "rates", rate), 403)
	check(t, request(s, s.admin, "PUT", "rates", rate), 200)
	v := inventory{Hosts: []host{{Name: "n", Online: true}}, Instances: []instance{{State: "running", machine: machine{Project: "tenant", CPUs: 2, Memory: 1024, Disk: 1024}}}}
	for _, at := range []int64{50, 65, 80, 200} {
		if err := s.meter(v, at); err != nil {
			t.Fatal(err)
		}
	}
	body := request(s, key, "GET", "billing", nil).Body.String()
	if strings.Contains(body, "default") || !strings.Contains(body, `"costMicro":120`) {
		t.Fatal(body)
	}
}
func TestStackPlan(t *testing.T) {
	s := testServer(t)
	key, _ := s.add(project{"tenant", 1, 1024, 8192})
	var spec template
	if e := json.Unmarshal([]byte(`{"project":"default","name":"lab","nodes":[{"name":"web","count":2,"image":"os.raw","network":"lan","flavor":"t1.x86"}]}`), &spec); e != nil {
		t.Fatal(e)
	}
	plan, e := spec.expand()
	if e != nil || len(plan) != 2 || plan[1].Name != "lab-web-2" || plan[1].Project != "default" {
		t.Fatal(plan, e)
	}
	check(t, request(s, key, "POST", "stacks", spec), 403)
	spec.Nodes[0].Count = 17
	if _, e = spec.expand(); e == nil {
		t.Fatal("unbounded stack")
	}
}
