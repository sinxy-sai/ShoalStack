package main

import (
	"encoding/base64"
	"encoding/binary"
	"errors"
	"strings"
)

type initSpec struct {
	SSHKey        string `json:"sshKey,omitempty"`
	UserData      string `json:"userData,omitempty"`
	NetworkConfig string `json:"networkConfig,omitempty"`
}
type launchRequest struct {
	Zone        string `json:"zone,omitempty"`
	Avoid       string `json:"avoidInstance,omitempty"`
	RequireKVM  bool   `json:"requireKVM,omitempty"`
	ImageDigest string `json:"imageSHA256,omitempty"`
	create
	initSpec
	UEFI bool `json:"uefi,omitempty"`
}

func validKey(key string) bool {
	parts := strings.Fields(key)
	if len(parts) < 2 || strings.ContainsAny(key, "\r\n") || len(key) > 2048 {
		return false
	}
	b, e := base64.StdEncoding.DecodeString(parts[1])
	if e != nil || len(b) < 4+len(parts[0])+4 || int(binary.BigEndian.Uint32(b)) != len(parts[0]) || string(b[4:4+len(parts[0])]) != parts[0] {
		return false
	}
	switch parts[0] {
	case "ssh-ed25519":
		return len(b) == 51 && binary.BigEndian.Uint32(b[15:]) == 32
	case "ssh-rsa", "ecdsa-sha2-nistp256", "ecdsa-sha2-nistp384", "ecdsa-sha2-nistp521":
		return len(b) > 64
	}
	return false
}
func (r launchRequest) prepare(m *machine) error {
	if r.initSpec == (initSpec{}) && !r.UEFI {
		return nil
	}
	if !x86(m.Image) || r.SSHKey != "" && !validKey(r.SSHKey) {
		return errors.New("expected x86 image and a single OpenSSH public key")
	}
	m.UEFI = r.UEFI
	if r.initSpec != (initSpec{}) {
		if r.UserData == "" {
			r.UserData = "#cloud-config\n"
		}
		// The secondary slirp NIC uses QEMU's default MAC. Keep the tenant LAN separate.
		if r.NetworkConfig == "" {
			r.NetworkConfig = "version: 2\nethernets:\n  wan:\n    match:\n      macaddress: '52:54:00:12:34:56'\n    dhcp4: true\n"
		}
		m.Seed = &r.initSpec
	}
	return nil
}
