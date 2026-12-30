package main

import (
	"bytes"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestStackFailover(t *testing.T) {
	sock := os.Getenv("SHOAL_TEST_SOCKET")
	if sock == "" {
		t.Skip("use make integration")
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	dir := t.TempDir()
	start := func(extra ...string) *exec.Cmd {
		args := []string{"-host", "a=" + sock, "-state", dir, "-listen", addr}
		cmd := exec.Command("./bin/shoalstack", append(args, extra...)...)
		cmd.Stderr = os.Stderr
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if cmd.ProcessState == nil {
				cmd.Process.Kill()
				cmd.Wait()
			}
		})
		return cmd
	}
	client := http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	call := func(token, method, path, body string, out any) bool {
		req, _ := http.NewRequest(method, "http://"+addr+"/api/v1/"+path, bytes.NewBufferString(body))
		req.Header.Set("Authorization", "Bearer "+token)
		res, err := client.Do(req)
		if err != nil {
			return false
		}
		defer res.Body.Close()
		return res.StatusCode < 300 && json.NewDecoder(res.Body).Decode(out) == nil
	}
	active := start()
	var created struct{ Token string }
	wait := func(check func() bool) {
		end := time.Now().Add(8 * time.Second)
		for time.Now().Before(end) {
			if check() {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatal("service did not become available")
	}
	wait(func() bool {
		admin, err := os.ReadFile(filepath.Join(dir, "admin.token"))
		return err == nil && call(strings.TrimSpace(string(admin)), "POST", "projects", `{"name":"failover","limit":2,"memoryMiB":128,"storageMiB":64}`, &created)
	})
	start("-standby")
	time.Sleep(350 * time.Millisecond)
	if err := active.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	active.Wait()
	wait(func() bool {
		var o overview
		return call(created.Token, "GET", "overview", "", &o) && !o.Admin && len(o.Projects) == 1 && o.Projects[0].Name == "failover"
	})
}
