package main

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestResolveCreation(t *testing.T) {
	for _, state := range []string{"running", "refused", "confirmed", "stopped"} {
		t.Run(state, func(t *testing.T) {
			s := testServer(t)
			key, e := s.add(project{"tenant", 2, 128, 16})
			if e != nil {
				t.Fatal(e)
			}
			s.db.Tasks = []taskRecord{{Task: task{ID: "job", Path: "/api/v1/instances", Project: "tenant", Resource: "vm-test", State: "inspect", Node: "n", Stage: "defining"}}}
			s.db.Leases = []lease{{Pending: "n", Project: "tenant", ID: "vm-test"}}
			s.agents["n"] = agent{"n", &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
				body := "{}"
				if r.Method == "GET" && (state == "running" || state == "stopped") {
					body = `{"domains":[{"id":"vm-test","state":"` + state + `","project":"tenant"}]}`
				}
				if r.Method == "POST" {
					if r.URL.Path != "/v1/reservations/vm-test/cancel" {
						t.Error("unexpected mutation", r.URL)
					}
					if state == "confirmed" {
						body = `{"cancelled":"vm-test"}`
					}
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
			})}}
			check(t, request(s, key, "POST", "tasks/job/reconcile", nil), 403)
			want := 409
			if state == "confirmed" || state == "running" {
				want = 200
			}
			check(t, request(s, s.admin, "POST", "tasks/job/reconcile", nil), want)
			if state == "confirmed" {
				if len(s.db.Leases) != 0 || s.findTask("job").State != "cancelled" {
					t.Fatal("reservation left behind")
				}
			} else if len(s.db.Leases) != 1 || (s.db.Leases[0].Pending == "") != (state == "running") {
				t.Fatal("unsafe release")
			}
		})
	}
}
func TestLaunchIdentityOnLostReply(t *testing.T) {
	s := testServer(t)
	ids := make(chan string, 1)
	s.agents["n"] = agent{"n", &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		if r.Method == "POST" {
			var m machine
			if json.NewDecoder(r.Body).Decode(&m) != nil {
				t.Error("bad request")
			}
			ids <- m.ID
			return nil, io.ErrUnexpectedEOF
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"slots":5,"memoryMiB":128,"storageMiB":64,"images":["os.bin"]}`))}, nil
	})}}
	req, _ := http.NewRequest("POST", "http://local/api/v1/instances", nil)
	req.Pattern = "POST /api/v1/instances"
	req.Header.Set("Authorization", "Bearer "+s.admin)
	req.Header.Set("Idempotency-Key", "lost")
	x, status, e := s.taskRoute(req, []byte(`{"name":"guest","image":"os.bin","project":"default","network":"lan","flavor":"t1.nano"}`))
	if e != nil || status != 202 {
		t.Fatal(status, e)
	}
	taskID := x.(task).ID
	select {
	case received := <-ids:
		if received == "" || received != x.(task).Resource {
			t.Fatal("changed ID")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no create")
	}
	for range 200 {
		s.mu.RLock()
		item := *s.findTask(taskID)
		s.mu.RUnlock()
		if item.State == "inspect" && item.Stage == "defining" && item.Node == "n" && item.Resource == x.(task).Resource {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("missing inspection record")
}
