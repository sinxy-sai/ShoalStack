package main

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
)

func TestSeed(t *testing.T) {
	raw := append([]byte("\x00\x00\x00\x0bssh-ed25519\x00\x00\x00\x20"), make([]byte, 32)...)
	key := "ssh-ed25519 " + base64.StdEncoding.EncodeToString(raw)
	for _, bad := range []string{key + "\n" + key, "-----BEGIN PRIVATE KEY-----", "ssh-rsa abc"} {
		if validKey(bad) {
			t.Fatal("invalid key")
		}
	}
	var req launchRequest
	if !decode([]byte(`{"name":"vm","image":"cloud.qcow2","sshKey":"`+key+`","uefi":true}`), &req) {
		t.Fatal("parse")
	}
	var m machine
	if req.prepare(&m) == nil {
		t.Fatal("allowed on RV")
	}
	m.Image = req.Image
	if req.prepare(&m) != nil || !m.UEFI || m.Seed.SSHKey != key {
		t.Fatal(m)
	}
	b, _ := json.Marshal(m)
	if !strings.Contains(string(b), "#cloud-config") {
		t.Fatal(string(b))
	}
}
