package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func testServer(t *testing.T) *server {
	t.Helper()
	s := &server{dir: t.TempDir(), agents: map[string]agent{}}
	if err := s.load(); err != nil {
		t.Fatal(err)
	}
	return s
}
func request(s *server, token, method, path string, input any) *httptest.ResponseRecorder {
	b, _ := json.Marshal(input)
	r := httptest.NewRequest(method, "/api/v1/"+path, bytes.NewReader(b))
	r.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	s.routes().ServeHTTP(w, r)
	return w
}
func check(t *testing.T, w *httptest.ResponseRecorder, want int) {
	t.Helper()
	if w.Code != want {
		t.Fatalf("unexpected status %d, want %d: %s", w.Code, want, w.Body.String())
	}
}
func TestScopeAndRotation(t *testing.T) {
	s := testServer(t)
	old, err := s.add(project{"blue", 1, 64, 32})
	if err != nil {
		t.Fatal(err)
	}
	other, err := s.add(project{"green", 1, 64, 32})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.load(); err != nil {
		t.Fatal(err)
	}
	check(t, request(s, "", "GET", "overview", nil), 401)
	check(t, request(s, old, "POST", "projects", project{}), 403)
	check(t, request(s, old, "POST", "projects/green/rotate", nil), 403)
	check(t, request(s, old, "POST", "instances", create{Project: "green"}), 403)
	o := request(s, old, "GET", "overview", nil)
	check(t, o, 200)
	if strings.Contains(o.Body.String(), "green") || strings.Contains(o.Body.String(), old) {
		t.Fatal("cross-project information leak")
	}
	check(t, request(s, s.admin, "POST", "projects/blue/rotate", nil), 200)
	check(t, request(s, old, "GET", "overview", nil), 401)
	check(t, request(s, other, "GET", "overview", nil), 200)
}

func TestPlacement(t *testing.T) {
	a := host{Name: "a", Online: true, Slots: 4, Memory: 256, UsedRAM: 192, Storage: 512, Images: []string{"demo.bin"}}
	b := a
	b.Name = "b"
	b.UsedRAM = 16
	v := inventory{Hosts: []host{a, b}}
	m := machine{Image: "demo.bin", Disk: 16, Memory: 64}
	if v.place(m, "a") != "a" || v.place(m, "missing") != "" {
		t.Fatal("explicit placement ignored")
	}
	if v.place(m, "") != "b" {
		t.Fatal("did not choose least loaded host")
	}
	v.Hosts[1].UsedSlots = 4
	if v.place(m, "b") != "" {
		t.Fatal("pinned request fell back to another node")
	}
	if v.place(m, "") != "a" {
		t.Fatal("slot filter")
	}
	v.Hosts[0].Images = nil
	if v.place(m, "") != "" {
		t.Fatal("image filter")
	}
	v.Hosts[1].Online = false
	if v.complete() {
		t.Fatal("partial inventory")
	}
}
func TestCleanupOnStartFailure(t *testing.T) {
	s := testServer(t)
	var deleted string
	tr := transport(func(r *http.Request) (*http.Response, error) {
		code, body := 200, "{}"
		switch {
		case r.Method == "GET":
			body = `{"slots":1,"images":["demo.bin"],"memoryMiB":64,"storageMiB":32}`
		case strings.HasSuffix(r.URL.Path, "/start"):
			code = 409
			body = `{"error":"busy"}`
		case r.Method == "DELETE":
			deleted = r.URL.Path
		}
		return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	s.agents["a"] = agent{"a", &http.Client{Transport: tr}}
	check(t, request(s, s.admin, "POST", "instances", create{"", "default", "demo", "net", "demo.bin", "t1.nano"}), 409)
	if !strings.HasPrefix(deleted, "/v1/domains/vm-") {
		t.Fatal("orphaned definition")
	}
}

func TestQuotaConcurrency(t *testing.T) {
	s := testServer(t)
	key, err := s.add(project{"blue", 1, 64, 16})
	if err != nil {
		t.Fatal(err)
	}
	var m machine
	var mu sync.Mutex
	tr := transport(func(r *http.Request) (*http.Response, error) {
		mu.Lock()
		defer mu.Unlock()
		v := report{host: host{Slots: 3, Images: []string{"demo.bin"}, Memory: 128, Storage: 64}}
		if r.URL.Path == "/v1/domains" {
			if err := json.NewDecoder(r.Body).Decode(&m); err != nil {
				return nil, err
			}
		}
		var out any = instance{machine: m}
		if r.Method == "GET" {
			if m.ID != "" {
				v.Domains = []instance{{machine: m}}
			}
			out = v
		}
		b, _ := json.Marshal(out)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(b))}, nil
	})
	s.agents["a"] = agent{"a", &http.Client{Transport: tr}}
	results := make(chan int, 2)
	for _, id := range []string{"one", "two"} {
		go func() {
			results <- request(s, key, "POST", "instances", create{"", "blue", id, "net", "demo.bin", "t1.small"}).Code
		}()
	}
	a, b := <-results, <-results
	if (a != 201 || b != 409) && (a != 409 || b != 201) {
		t.Fatalf("unexpected outcomes %d %d", a, b)
	}
	check(t, request(s, key, "POST", "instances/"+m.ID+"/snapshot", nil), 409)
}

// An isolated real agent can be supplied to the optional cross-repository test.
func TestStack(t *testing.T) {
	sock := os.Getenv("SHOAL_TEST_SOCKET")
	if sock == "" {
		t.Skip("use make integration")
	}
	s := testServer(t)
	s.agents["reef"] = connect("reef", sock)
	token, err := s.add(project{"test", 2, 128, 64})
	if err != nil {
		t.Fatal(err)
	}
	other, err := s.add(project{"other", 2, 128, 64})
	if err != nil {
		t.Fatal(err)
	}
	createVM := func(name, image string) string {
		w := request(s, token, "POST", "instances", create{"reef", "test", name, "lan", image, "t1.small"})
		check(t, w, 201)
		var d instance
		if err := json.Unmarshal(w.Body.Bytes(), &d); err != nil || d.ID == "" || d.Host != "reef" {
			t.Fatal("no domain id")
		}
		return "instances/" + d.ID
	}
	vm := createVM("vm-a", "harbor.bin")
	check(t, request(s, other, "POST", vm+"/stop", nil), 404)
	check(t, request(s, other, "GET", vm+"/console", nil), 404)
	check(t, request(s, other, "DELETE", vm, nil), 404)
	check(t, request(s, token, "DELETE", vm, nil), 409)
	waitText(t, s, token, vm, "Data disk online")
	for _, op := range []string{"pause", "resume", "stop", "snapshot", "start"} {
		check(t, request(s, token, "POST", vm+"/"+op, nil), 200)
	}
	check(t, request(s, token, "POST", vm+"/console", map[string]string{"text": "before-#"}), 200)
	waitText(t, s, token, vm, "before-2")
	for _, op := range []string{"stop", "restore", "start"} {
		check(t, request(s, token, "POST", vm+"/"+op, nil), 200)
	}
	check(t, request(s, token, "POST", vm+"/console", map[string]string{"text": "after-#"}), 200)
	waitText(t, s, token, vm, "after-2")
	check(t, request(s, token, "POST", vm+"/discard-snapshot", nil), 409)
	if os.Getenv("SHOAL_TEST_LINUX") != "" {
		linux := createVM("linux", "linux-6_1.linux")
		waitText(t, s, token, linux, "~ #")
		check(t, request(s, token, "POST", linux+"/console", map[string]string{"text": "uname -a\r"}), 200)
		waitText(t, s, token, linux, "riscv32 GNU/Linux")
	}
	check(t, request(s, token, "POST", vm+"/stop", nil), 200)
	check(t, request(s, other, "POST", vm+"/discard-snapshot", nil), 404)
	check(t, request(s, token, "POST", vm+"/discard-snapshot", nil), 200)
	check(t, request(s, token, "POST", vm+"/restore", nil), 409)
	check(t, request(s, token, "DELETE", vm, nil), 200)
	check(t, request(s, token, "GET", vm+"/console", nil), 404)
}
func waitText(t *testing.T, s *server, token, path, needle string) {
	t.Helper()
	end := time.Now().Add(25 * time.Second)
	for {
		out := request(s, token, "GET", path+"/console", nil)
		check(t, out, 200)
		var tail struct{ Text string }
		if err := json.Unmarshal(out.Body.Bytes(), &tail); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(tail.Text, needle) {
			return
		}
		if time.Now().After(end) {
			t.Fatalf("did not see %q: %s", needle, out.Body.String())
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestImageImport(t *testing.T) {
	s := testServer(t)
	s.agents["node"] = agent{"node", &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/v1/images/new.bin" || r.Method != "PUT" {
			t.Fatal("invalid destination")
		}
		raw, err := io.ReadAll(r.Body)
		if err != nil || string(raw) != "data" {
			t.Fatal("corrupt image")
		}
		return &http.Response{StatusCode: 201, Body: io.NopCloser(strings.NewReader(`{"bytes":4}`))}, nil
	})}}
	key, err := s.add(project{"lab", 1, 64, 16})
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		key    string
		status int
	}{{"", 403}, {key, 403}, {s.admin, 201}} {
		r := httptest.NewRequest("PUT", "/api/v1/images/node/new.bin", strings.NewReader("data"))
		r.Header.Set("Authorization", "Bearer "+test.key)
		w := httptest.NewRecorder()
		s.routes().ServeHTTP(w, r)
		check(t, w, test.status)
	}
}

func TestUnconfirmedStartPreservesDisk(t *testing.T) {
	s := testServer(t)
	tr := transport(func(r *http.Request) (*http.Response, error) {
		switch {
		case r.Method == "DELETE":
			t.Fatal("lost start reply must never destroy a disk")
		case strings.HasSuffix(r.URL.Path, "/start"):
			return nil, io.ErrUnexpectedEOF
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("{}"))}, nil
	})
	s.agents["node"] = agent{"node", &http.Client{Transport: tr}}
	v := inventory{Hosts: []host{{Name: "node", Online: true, Slots: 1, Memory: 32, Storage: 10, Images: []string{"test.bin"}}}}
	_, err := s.launch(context.Background(), v, create{"node", "default", "vm", "net", "test.bin", "t1.nano"})
	if err == nil || !strings.Contains(err.Error(), "inspect vm-") {
		t.Fatal("missing recovery ID", err)
	}
}

func TestStackVolume(t *testing.T) {
	sock := os.Getenv("SHOAL_TEST_SOCKET")
	if sock == "" {
		t.Skip("use make integration")
	}
	s := testServer(t)
	s.agents["reef"] = connect("reef", sock)
	token, _ := s.add(project{"portable", 2, 256, 48})
	other, _ := s.add(project{"outsider", 2, 256, 48})
	post := func(path string, in any, want int) *httptest.ResponseRecorder {
		res := request(s, token, "POST", path, in)
		check(t, res, want)
		return res
	}
	spec := volume{Project: "portable", Name: "data", Host: "reef", Disk: 16}
	var vol volume
	if json.Unmarshal(post("volumes", spec, 201).Body.Bytes(), &vol) != nil || vol.ID == "" {
		t.Fatal("create volume")
	}
	path := "volumes/" + vol.ID
	check(t, request(s, other, "DELETE", path, nil), 404)
	if strings.Contains(request(s, other, "GET", "overview", nil).Body.String(), vol.ID) {
		t.Fatal("leak")
	}
	for i, name := range []string{"first", "second"} {
		var d instance
		if json.Unmarshal(post("instances", create{"reef", "portable", name, "lan", "harbor.bin", "t1.small"}, 201).Body.Bytes(), &d) != nil {
			t.Fatal("launch")
		}
		vm := "instances/" + d.ID
		spec.Name = "over"
		spec.Disk = 17
		post("volumes", spec, 409)
		post(vm+"/stop", nil, 200)
		ref := map[string]string{"instance": d.ID}
		post(path+"/attach", ref, 200)
		check(t, request(s, token, "DELETE", vm, nil), 409)
		post(vm+"/start", nil, 200)
		post(path+"/detach", ref, 409)
		waitText(t, s, token, vm, "Data disk online")
		post(vm+"/console", map[string]string{"text": []string{"+", "?"}[i]}, 200)
		waitText(t, s, token, vm, "volume=1")
		post(vm+"/stop", nil, 200)
		post(path+"/detach", ref, 200)
		check(t, request(s, token, "DELETE", vm, nil), 200)
	}
	check(t, request(s, token, "DELETE", path, nil), 200)
}

func TestStackX86(t *testing.T) {
	sock := os.Getenv("SHOAL_TEST_SOCKET")
	if sock == "" || os.Getenv("TEST_QEMU") == "" {
		t.Skip("use TEST_QEMU and X86_IMAGES with make integration")
	}
	s := testServer(t)
	s.agents["reef"] = connect("reef", sock)
	peer := os.Getenv("SHOAL_TEST_PEER")
	s.agents["peer"] = connect("peer", peer)
	s.sockets = map[string]string{"peer": peer, "reef": sock}
	token, _ := s.add(project{"pc", 2, 512, 128})
	w := request(s, token, "POST", "instances", create{"reef", "pc", "linux", "lan", "debian.x86", "t1.x86"})
	check(t, w, 201)
	var d instance
	if json.Unmarshal(w.Body.Bytes(), &d) != nil || d.CPUs != 2 || d.Accelerator == "" {
		t.Fatal(w.Body.String())
	}
	vm := "instances/" + d.ID
	waitText(t, s, token, vm, "GUEST-READY x86_64 CPUs=2")
	check(t, request(s, token, "POST", vm+"/console", map[string]string{"text": "uname -m\r"}), 200)
	waitText(t, s, token, vm, "uname -m\r\nx86_64")
	post := func(op string, b any, want int) { check(t, request(s, token, "POST", vm+"/"+op, b), want) }
	testPublicIngress(t, s, token, vm, post)
	post("enable-recovery", nil, 200)
	post("console", map[string]string{"text": "echo shoal-live >/tmp/marker; echo saved-ok\r"}, 200)
	waitText(t, s, token, vm, "\r\nsaved-ok")
	post("migrate", map[string]string{"host": "reef"}, 400)
	post("migrate", map[string]string{"host": "/tmp/peer.sock"}, 400)
	for _, node := range []string{"peer", "reef"} {
		if node == "peer" {
			check(t, request(s, token, "POST", "hosts/reef/drain", nil), 403)
			check(t, request(s, s.admin, "POST", "hosts/reef/evacuate", nil), 409)
			check(t, request(s, s.admin, "POST", "hosts/reef/drain", nil), 200)
			check(t, request(s, s.admin, "POST", "hosts/reef/evacuate", nil), 200)
			check(t, request(s, s.admin, "POST", "hosts/reef/activate", nil), 200)
		} else {
			post("migrate", map[string]string{"host": node}, 200)
		}
		inv := s.scan(context.Background())
		matches := 0
		for _, vm := range inv.Instances {
			if vm.ID == d.ID {
				matches++
				if !vm.AutoRecover || vm.Host != node || vm.State != "running" {
					t.Fatal("wrong target or policy", vm)
				}
			}
		}
		if matches != 1 {
			t.Fatal("domain ownership", matches)
		}
		post("console", map[string]string{"text": "cat /tmp/marker\r"}, 200)
		waitText(t, s, token, vm, "\r\nshoal-live")
	}
	post("disable-recovery", nil, 200)
	testPeerLinux(t, s, token, vm)
	check(t, request(s, token, "POST", vm+"/stop", nil), 200)
	check(t, request(s, token, "DELETE", vm, nil), 200)
}

func TestStandby(t *testing.T) {
	d := t.TempDir()
	open := func() *os.File {
		f, err := os.OpenFile(d+"/.lock", os.O_CREATE|os.O_RDWR, 0600)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { f.Close() })
		return f
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	active, waiting := open(), open()
	if acquire(ctx, active, false) != nil || acquire(ctx, waiting, false) == nil {
		t.Fatal("ownership not exclusive")
	}
	done := make(chan error, 1)
	go func() { done <- acquire(ctx, waiting, true) }()
	select {
	case <-done:
		t.Fatal("premature takeover")
	case <-time.After(60 * time.Millisecond):
	}
	active.Close()
	if err := <-done; err != nil || ctx.Err() != nil {
		t.Fatal("standby failed to take ownership")
	}
	if err := syscall.Flock(int(open().Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err == nil {
		t.Fatal("standby lost lock")
	}
}

func TestStackTemplate(t *testing.T) {
	sock := os.Getenv("SHOAL_TEST_SOCKET")
	if sock == "" {
		t.Skip("make integration")
	}
	s := testServer(t)
	s.agents["node"] = connect("node", sock)
	spec := map[string]any{"project": "default", "name": "batch", "nodes": []any{map[string]any{"count": 2, "name": "web", "network": "lan", "image": "harbor.bin", "flavor": "t1.small"}}}
	w := request(s, s.admin, "POST", "stacks", spec)
	check(t, w, 201)
	var st stack
	if json.Unmarshal(w.Body.Bytes(), &st) != nil || len(st.Members) != 2 || st.State != "ready" {
		t.Fatal(w.Body.String())
	}
	check(t, request(s, s.admin, "DELETE", "stacks/default/batch", nil), 409)
	for _, id := range st.Members {
		check(t, request(s, s.admin, "POST", "instances/"+id+"/stop", nil), 200)
	}
	check(t, request(s, s.admin, "DELETE", "stacks/default/batch", nil), 200)
}
