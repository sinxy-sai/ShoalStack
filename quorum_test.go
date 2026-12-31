package main

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// Run only when explicitly requested, always creating a private local cluster.
func TestEtcdQuorum(t *testing.T) {
	binary := os.Getenv("SHOAL_TEST_ETCD_BINARY")
	if binary == "" {
		t.Skip("set SHOAL_TEST_ETCD_BINARY to etcd")
	}
	var listeners []net.Listener
	addr := func() string {
		l, e := net.Listen("tcp4", "127.0.0.1:0")
		if e != nil {
			t.Fatal(e)
		}
		listeners = append(listeners, l)
		return "http://" + l.Addr().String()
	}
	var peers, urls, cluster []string
	for i := range 3 {
		peers = append(peers, addr())
		urls = append(urls, addr())
		cluster = append(cluster, fmt.Sprintf("node%d=%s", i, peers[i]))
	}
	for _, l := range listeners {
		l.Close()
	}
	token := random(6)
	var procs []*exec.Cmd
	for i := range 3 {
		p := exec.Command(binary, "--name", fmt.Sprintf("node%d", i), "--data-dir", t.TempDir(), "--listen-client-urls", urls[i], "--advertise-client-urls", urls[i], "--listen-peer-urls", peers[i], "--initial-advertise-peer-urls", peers[i], "--initial-cluster", strings.Join(cluster, ","), "--initial-cluster-token", token)
		var log bytes.Buffer
		p.Stderr = &log
		if e := p.Start(); e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() {
			if p.ProcessState == nil {
				p.Process.Kill()
				p.Wait()
			}
			if t.Failed() {
				t.Log(log.String())
			}
		})
		procs = append(procs, p)
	}
	k, e := openStore(strings.Join(urls, ","), token)
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	var leader int
	for {
		leader = -1
		ready := 0
		for i, addr := range urls {
			var state struct {
				Header struct {
					Member string `json:"member_id"`
				}
				Leader string
			}
			if k.send(ctx, addr, "maintenance/status", []byte("{}"), &state) == nil && state.Leader != "" && state.Leader != "0" {
				ready++
				if state.Header.Member == state.Leader {
					leader = i
				}
			}
		}
		if ready == 3 && leader >= 0 {
			break
		}
		if ctx.Err() != nil {
			t.Fatal("cluster not ready")
		}
		time.Sleep(100 * time.Millisecond)
	}
	k.current.Store(uint32(leader))
	if e = k.acquire(ctx, false); e != nil {
		t.Fatal(e)
	}
	defer k.close()
	if e = k.transaction([]byte("before")); e != nil {
		t.Fatal(e)
	}
	stopped := procs[leader]
	if e = stopped.Process.Kill(); e != nil {
		t.Fatal(e)
	}
	stopped.Wait()
	t.Logf("stopped local etcd leader %d", leader)
	if e = k.renew(ctx); e != nil {
		t.Fatal(e)
	}
	if int(k.current.Load()) == leader {
		t.Fatal("did not change gateway")
	}
	b, e := k.read()
	if e != nil || string(b) != "before" {
		t.Fatal("read after leader change", e)
	}
	if e = k.transaction([]byte("after")); e != nil {
		t.Fatal(e)
	}
	b, e = k.read()
	if e != nil || string(b) != "after" {
		t.Fatal("lost majority write", e)
	}
}
