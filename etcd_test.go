package main

import (
	"context"
	"encoding/json"
	"os"
	"testing"
)

func TestEtcdAuth(t *testing.T) {
	for _, addr := range []string{"http://host:2379", "http://127.0.0.1:2379/path", "http://a:b@127.0.0.1"} {
		if _, err := openStore(addr, "cluster"); err == nil {
			t.Fatal(addr)
		}
	}
}
func TestEtcdTakeover(t *testing.T) {
	url := os.Getenv("SHOAL_TEST_ETCD")
	if url == "" {
		t.Skip("set SHOAL_TEST_ETCD to a disposable v3 gateway")
	}
	ns := random(8)
	a, e := openStore(url, ns)
	if e != nil {
		t.Fatal(e)
	}
	b, _ := openStore(url, ns)
	ctx := context.Background()
	if e = a.acquire(ctx, false); e != nil {
		t.Fatal(e)
	}
	defer a.close()
	if a.epoch == "" {
		t.Fatal("missing transaction revision")
	}
	if e = a.renew(ctx); e != nil {
		t.Fatal(e)
	}
	if b.acquire(ctx, false) == nil {
		t.Fatal("split brain")
	}
	s := testServer(t)
	s.store = a
	token, e := s.add(project{"team", 4, 1024, 2048})
	if e != nil {
		t.Fatal(e)
	}
	a.close()
	if e = b.acquire(ctx, false); e != nil {
		t.Fatal(e)
	}
	defer b.close()
	if a.epoch == b.epoch {
		t.Fatal("reused revision")
	}
	if a.transaction([]byte("{}")) == nil {
		t.Fatal("stale write")
	}
	s2 := testServer(t)
	s2.store = b
	if e = s2.load(); e != nil {
		t.Fatal(e)
	}
	if project, ok := s2.authenticate("Bearer " + token); !ok || project != "team" {
		t.Fatal("lost project")
	}
	data, e := b.read()
	if e != nil || !json.Valid(data) {
		t.Fatal(e)
	}
}
