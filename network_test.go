package main

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestAddressAndGroupScope(t *testing.T) {
	s := testServer(t)
	token, _ := s.add(project{"red", 1, 32, 16})
	other, _ := s.add(project{"green", 1, 32, 16})
	if err := s.addIPs("127.0.0.2"); err != nil {
		t.Fatal(err)
	}
	if s.addIPs("0.0.0.0") == nil {
		t.Fatal("wildcard binding")
	}
	s.agents["a"] = agent{"a", &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("{}"))}, nil
	})}}
	allocate := map[string]string{"project": "red"}
	check(t, request(s, other, "POST", "floating-ips", allocate), 403)
	check(t, request(s, token, "POST", "floating-ips", allocate), 201)
	check(t, request(s, token, "POST", "floating-ips", allocate), 409)
	group := securityGroup{"red", "test-allow", []rule{{"tcp", 1024, 80}}}
	check(t, request(s, other, "POST", "security-groups", group), 403)
	check(t, request(s, token, "POST", "security-groups", group), 201)
	group.Rules = append(group.Rules, rule{"tcp", 1024, 8080})
	check(t, request(s, token, "POST", "security-groups", group), 400)
	s.db = registry{}
	if err := s.load(); err != nil {
		t.Fatal(err)
	}
	visible := request(s, other, "GET", "overview", nil).Body.String()
	if strings.Contains(visible, "test-allow") || strings.Contains(visible, "127.0.0.2") {
		t.Fatal("network leaked")
	}
	check(t, request(s, other, "DELETE", "floating-ips/127.0.0.2", nil), 404)
	check(t, request(s, s.admin, "DELETE", "projects/red", nil), 409)
	check(t, request(s, token, "DELETE", "floating-ips/127.0.0.2", nil), 200)
	check(t, request(s, token, "DELETE", "security-groups/red/test-allow", nil), 200)
	check(t, request(s, s.admin, "DELETE", "projects/red", nil), 200)
}

func testPublicIngress(t *testing.T, s *server, token, vm string, post func(string, any, int)) {
	const ip = "127.0.0.3"
	if err := s.addIPs(ip); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", ip+":0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	addr := ln.Addr().String()
	ln.Close()
	post("console", map[string]string{"text": "mkdir /tmp/www; echo test-ingress >/tmp/www/index.html; httpd -h /tmp/www -p 8080 && echo service-ready\r"}, 200)
	waitText(t, s, token, vm, "\r\nservice-ready")
	check(t, request(s, token, "POST", "floating-ips", map[string]string{"project": "pc"}), 201)
	for _, g := range []securityGroup{{"pc", "deny", []rule{}}, {"pc", "web", []rule{{"tcp", port, 8080}}}} {
		check(t, request(s, token, "POST", "security-groups", g), 201)
	}
	bind := func(group string) { post("associate", map[string]string{"ip": ip, "group": group}, 200) }
	denied := func() {
		if c, err := net.DialTimeout("tcp", addr, time.Second); err == nil {
			c.Close()
			t.Fatal("unexpected open port")
		}
	}
	bind("deny")
	denied()
	post("disassociate", nil, 200)
	// A busy second port must refuse the policy and release the first one
	// without killing the running guest.
	busy, err := net.Listen("tcp", ip+":0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	occupied := busy.Addr().(*net.TCPAddr).Port
	conflict := securityGroup{"pc", "busy", []rule{{"tcp", port, 8080}, {"tcp", occupied, 8080}}}
	check(t, request(s, token, "POST", "security-groups", conflict), 201)
	post("associate", map[string]string{"ip": ip, "group": "busy"}, 409)
	denied()
	bind("web")
	check(t, request(s, token, "DELETE", "floating-ips/"+ip, nil), 409)
	check(t, request(s, token, "DELETE", "security-groups/pc/web", nil), 409)
	client := http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	res, err := client.Get("http://" + addr + "/")
	if err != nil {
		t.Fatal(err)
	}
	buf, err := io.ReadAll(res.Body)
	res.Body.Close()
	if err != nil || strings.TrimSpace(string(buf)) != "test-ingress" {
		t.Fatal("no guest response", err, string(buf))
	}
	post("disassociate", nil, 200)
	denied()
	check(t, request(s, token, "DELETE", "floating-ips/"+ip, nil), 200)
}

func testPeerLinux(t *testing.T, s *server, token, first string) {
	w := request(s, token, "POST", "instances", create{"peer", "pc", "other", "lan", "debian.x86", "t1.x86"})
	check(t, w, 201)
	second := ""
	for _, d := range s.scan(context.Background()).Instances {
		if d.Name == "other" && d.Project == "pc" {
			second = "instances/" + d.ID
		}
	}
	if second == "" {
		t.Fatal("missing peer")
	}
	waitText(t, s, token, second, "GUEST-READY x86_64 CPUs=2")
	run := func(vm, cmd string) {
		check(t, request(s, token, "POST", vm+"/console", map[string]string{"text": cmd + "\r"}), 200)
	}
	for i, id := range []string{first, second} {
		run(id, fmt.Sprintf("ip addr add 192.168.91.%d/24 dev eth0 && echo addr-ok", i+1))
		waitText(t, s, token, id, "\r\naddr-ok")
	}
	run(first, "ping -c 2 -W 3 192.168.91.2")
	waitText(t, s, token, first, "2 packets received, 0% packet loss")
	check(t, request(s, token, "POST", second+"/stop", nil), 200)
	check(t, request(s, token, "DELETE", second, nil), 200)
}
