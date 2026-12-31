package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAsyncReadAndReplay(t *testing.T) {
	s := testServer(t)
	entered, release := make(chan struct{}), make(chan struct{})
	s.agents["node"] = agent{"node", &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		out := `{"slots":2,"memoryMiB":64,"storageMiB":64,"images":["os.bin"]}`
		if r.Method == "POST" {
			out = `{"id":"vm-ok"}`
			if r.URL.Path == "/v1/domains" {
				close(entered)
				<-release
			}
		}
		return &http.Response{Body: io.NopCloser(strings.NewReader(out)), StatusCode: 200}, nil
	})}}
	submit := func(key, name string, want int) task {
		r := httptest.NewRequest("POST", "/api/v1/instances", strings.NewReader(`{"name":"`+name+`","project":"default","network":"lan","flavor":"t1.nano","image":"os.bin"}`))
		r.Header.Set("Authorization", "Bearer "+s.admin)
		r.Header.Set("Idempotency-Key", key)
		r.Header.Set("Prefer", "respond-async")
		w := httptest.NewRecorder()
		s.routes().ServeHTTP(w, r)
		check(t, w, want)
		var x task
		json.Unmarshal(w.Body.Bytes(), &x)
		return x
	}
	job := submit("key", "web", 202)
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("not started")
	}
	ready := make(chan int, 1)
	go func() { ready <- request(s, s.admin, "GET", "me", nil).Code }()
	select {
	case c := <-ready:
		if c != 200 {
			t.Fatal(c)
		}
	case <-time.After(time.Second):
		close(release)
		t.Fatal("read blocked by slow node")
	}
	if submit("key", "web", 202).ID != job.ID {
		t.Fatal("duplicate")
	}
	submit("key", "db", 409)
	cancel := submit("another", "db", 202)
	check(t, request(s, s.admin, "DELETE", "tasks/"+cancel.ID, nil), 200)
	close(release)
	for i := 0; i < 100; i++ {
		w := request(s, s.admin, "GET", "tasks/"+job.ID, nil)
		if strings.Contains(w.Body.String(), `"state":"done"`) {
			file, _ := os.ReadFile(filepath.Join(s.dir, "state.json"))
			if strings.Contains(string(file), s.admin) {
				t.Fatal("persisted credential")
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("task did not finish")
}
func TestTaskHandoff(t *testing.T) {
	s := testServer(t)
	s.db.Tasks = []taskRecord{{Task: task{State: "running"}}, {Task: task{State: "queued"}}}
	if s.recoverTasks() != nil || s.db.Tasks[0].Task.State != "inspect" || s.db.Tasks[1].Task.State != "interrupted" {
		t.Fatal("unsafe replay")
	}
}
