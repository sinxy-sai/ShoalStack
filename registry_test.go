package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestRegistryCopy(t *testing.T) {
	s := testServer(t)
	token, e := s.add(project{"owner", 3, 128, 64})
	if e != nil {
		t.Fatal(e)
	}
	archive := filepath.Join(t.TempDir(), "backup")
	if e = s.registryCopy("", archive); e != nil {
		t.Fatal(e)
	}
	if s.registryCopy("", archive) == nil {
		t.Fatal("overwrote previous export")
	}
	out := server{dir: t.TempDir()}
	if e = out.registryCopy(archive, ""); e != nil {
		t.Fatal(e)
	}
	if out.registryCopy(archive, "") == nil {
		t.Fatal("overwrote destination")
	}
	if e = out.load(); e != nil {
		t.Fatal(e)
	}
	if project, ok := out.authenticate("Bearer " + token); !ok || project != "owner" {
		t.Fatal("lost owner")
	}
	b, e := os.ReadFile(archive)
	if e != nil {
		t.Fatal(e)
	}
	b[len(b)-8] ^= 1
	if e = os.WriteFile(archive, b, 0600); e != nil {
		t.Fatal(e)
	}
	out.dir = t.TempDir()
	if out.registryCopy(archive, "") == nil {
		t.Fatal("accepted corruption")
	}
}
func TestEtcdParts(t *testing.T) {
	url := os.Getenv("SHOAL_TEST_ETCD")
	if url == "" {
		t.Skip("set SHOAL_TEST_ETCD")
	}
	k, e := openStore("http://127.0.0.1:1,"+url, random(6))
	if e != nil {
		t.Fatal(e)
	}
	if e = k.acquire(context.Background(), false); e != nil {
		t.Fatal(e)
	}
	defer k.close()
	if k.current.Load() != 1 {
		t.Fatal("endpoint did not switch")
	}
	for i := range 2 {
		data := bytes.Repeat([]byte{byte(i + 1)}, 2<<20)
		if e = k.transaction(data); e != nil {
			t.Fatal(e)
		}
		got, e := k.read()
		if e != nil || !bytes.Equal(got, data) {
			t.Fatal("readback", e)
		}
		// Simulate interrupted publication to the other bank.
		if e = k.put(k.partKey(i, 0), []byte("bad")); e != nil {
			t.Fatal(e)
		}
		got, e = k.read()
		if e != nil || !bytes.Equal(got, data) {
			t.Fatal("lost active version", e)
		}
	}
	if e = k.put(k.partKey(0, 0), bytes.Repeat([]byte("x"), partSize)); e != nil {
		t.Fatal(e)
	}
	if _, e = k.read(); e == nil || os.IsNotExist(e) {
		t.Fatal("bad part mistaken for fresh cluster", e)
	}
}
