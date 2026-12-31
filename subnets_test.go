package main

import (
	"bytes"
	"net"
	"testing"
)

func TestDHCP(t *testing.T) {
	s := testServer(t)
	n := subnet{"default", "prod", "lan", "192.168.8.0/29", "192.168.8.1", ""}
	check(t, request(s, s.admin, "POST", "subnets", n), 201)
	n.Name = "other"
	check(t, request(s, s.admin, "POST", "subnets", n), 409)
	m := machine{ID: "test", Project: "default", Network: "lan", Image: "os.raw"}
	if s.reserve(&m) != nil {
		t.Fatal("cannot allocate")
	}
	l := s.db.Leases[0]
	if l.IP != "192.168.8.2" {
		t.Fatal(l)
	}
	packet := make([]byte, 286)
	mac, _ := net.ParseMAC(l.MAC)
	copy(packet[6:], mac)
	copy(packet[70:], mac)
	packet[12] = 8
	packet[14] = 0x45
	packet[23] = 17
	packet[35] = 68
	packet[37] = 67
	copy(packet[42:], []byte{1, 1, 6})
	copy(packet[278:], []byte{99, 130, 83, 99, 53, 1, 1, 255})
	for _, kind := range []byte{1, 3} {
		packet[284] = kind
		reply := s.dhcp("default/lan", packet)
		if len(reply) != 342 || !bytes.Equal(reply[58:62], net.ParseIP(l.IP).To4()) || s.dhcp("other/lan", packet) != nil {
			t.Fatal("wrong DHCP response")
		}
	}
	check(t, request(s, s.admin, "DELETE", "subnets/default/lan", nil), 409)
	s.release("test")
	check(t, request(s, s.admin, "DELETE", "subnets/default/lan", nil), 200)
}
