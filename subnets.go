package main

import (
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
)

type subnet struct {
	Project string `json:"project"`
	VPC     string `json:"vpc"`
	Name    string `json:"name"`
	CIDR    string `json:"cidr"`
	Gateway string `json:"gateway,omitempty"`
	DNS     string `json:"dns,omitempty"`
}
type lease struct {
	Pending string `json:"pendingHost,omitempty"`
	Project string `json:"project"`
	Network string `json:"network"`
	ID      string `json:"id"`
	IP      string `json:"ip"`
	MAC     string `json:"mac"`
}

func (n subnet) valid() bool {
	p, e := netip.ParsePrefix(n.CIDR)
	if e != nil || !p.Addr().Is4() || !p.Addr().IsPrivate() || p != p.Masked() || p.Bits() < 16 || p.Bits() > 29 || !slug.MatchString(n.Name) || !slug.MatchString(n.Project) || !slug.MatchString(n.VPC) {
		return false
	}
	if n.Gateway != "" && n.Gateway != p.Addr().Next().String() {
		return false
	}
	if n.DNS != "" {
		ip, e := netip.ParseAddr(n.DNS)
		if e != nil || !ip.Is4() || !ip.IsGlobalUnicast() {
			return false
		}
	}
	return true
}
func (s *server) subnets(r *http.Request, b []byte, scope string) (any, int, error) {
	old := s.db.Subnets
	allowed := func(p string) bool { return scope == "" || p == scope }
	var n subnet
	status := 200
	switch r.Method {
	case "POST":
		if !decode(b, &n) || !n.valid() {
			return nil, 400, errors.New("invalid subnet, use a private /16 to /29 and optional first-host gateway")
		}
		if !allowed(n.Project) || s.project(n.Project) == nil {
			return nil, 403, errors.New("project denied")
		}
		for _, other := range old {
			if other.Project == n.Project && (other.Name == n.Name || other.VPC == n.VPC && netip.MustParsePrefix(other.CIDR).Overlaps(netip.MustParsePrefix(n.CIDR))) {
				return nil, 409, errors.New("duplicate name or overlapping subnet")
			}
		}
		s.db.Subnets = append(slices.Clone(old), n)
		status = 201
	case "DELETE":
		p, name := r.PathValue("tenant"), r.PathValue("subnet")
		if !allowed(p) {
			return nil, 403, errors.New("project denied")
		}
		for _, l := range s.db.Leases {
			if l.Project == p && l.Network == name {
				return nil, 409, errors.New("subnet in use")
			}
		}
		i := slices.IndexFunc(old, func(x subnet) bool { return x.Project == p && x.Name == name })
		if i < 0 {
			return nil, 404, errors.New("unknown subnet")
		}
		n = old[i]
		s.db.Subnets = slices.Delete(slices.Clone(old), i, i+1)
	default:
		ns := slices.DeleteFunc(slices.Clone(old), func(n subnet) bool { return !allowed(n.Project) })
		leases := slices.DeleteFunc(slices.Clone(s.db.Leases), func(l lease) bool { return !allowed(l.Project) })
		return map[string]any{"subnets": ns, "leases": leases}, 200, nil
	}
	if err := s.save(); err != nil {
		s.db.Subnets = old
		return nil, 500, err
	}
	return n, status, nil
}
func (s *server) reserve(m *machine) error { return s.reserveOn(m, "") }
func (s *server) reserveOn(m *machine, dest string) error {
	for _, n := range s.db.Subnets {
		if n.Project != m.Project || n.Name != m.Network {
			continue
		}
		if !x86(m.Image) {
			return errors.New("managed subnets require x86")
		}
		used := map[string]bool{}
		for _, l := range s.db.Leases {
			if l.Project == m.Project && l.Network == m.Network {
				used[l.IP] = true
			}
		}
		p := netip.MustParsePrefix(n.CIDR)
		for a := p.Addr().Next().Next(); p.Contains(a.Next()); a = a.Next() {
			if used[a.String()] {
				continue
			}
			h := sha256.Sum256([]byte(m.Project + "/" + m.ID))
			mac := net.HardwareAddr{0x52, 0x54, 0x00, h[0], h[1], h[2]}.String()
			if m.Seed != nil {
				if m.Seed.NetworkConfig != "" && !strings.Contains(m.Seed.NetworkConfig, "52:54:00:12:34:56") {
					return errors.New("use automatic network settings on managed subnet")
				}
				m.Seed.NetworkConfig += fmt.Sprintf("  lan:\n    match:\n      macaddress: '%s'\n    dhcp4: true\n", mac)
			}
			old := s.db.Leases
			s.db.Leases = append(slices.Clone(old), lease{dest, m.Project, m.Network, m.ID, a.String(), mac})
			if e := s.save(); e != nil {
				s.db.Leases = old
				return e
			}
			return nil
		}
		return errors.New("no available IP addresses")
	}
	return nil
}
func (s *server) release(id string) {
	old := s.db.Leases
	s.db.Leases = slices.DeleteFunc(slices.Clone(old), func(l lease) bool { return l.ID == id })
	if len(s.db.Leases) != len(old) && s.save() != nil {
		s.db.Leases = old
	}
}

// Return a broadcast IPv4 DHCP reply only to a registered MAC on its segment.
func (s *server) dhcp(segment string, in []byte) []byte {
	b := binary.BigEndian
	if len(in) < 282 || b.Uint16(in[12:]) != 0x800 || in[14] != 0x45 || in[23] != 17 || b.Uint16(in[34:]) != 68 || b.Uint16(in[36:]) != 67 {
		return nil
	}
	req := in[42:]
	if req[0] != 1 || req[1] != 1 || req[2] != 6 || b.Uint32(req[236:]) != 0x63825363 || string(in[6:12]) != string(req[28:34]) {
		return nil
	}
	var kind byte
	var requested, server []byte
	for opts := req[240:]; len(opts) > 0; {
		if opts[0] == 255 {
			break
		}
		if opts[0] == 0 {
			opts = opts[1:]
			continue
		}
		if len(opts) < 2 || int(opts[1])+2 > len(opts) {
			return nil
		}
		data := opts[2 : 2+int(opts[1])]
		switch opts[0] {
		case 53:
			if len(data) == 1 {
				kind = data[0]
			}
		case 50:
			requested = data
		case 54:
			server = data
		}
		opts = opts[2+len(data):]
	}
	if kind != 1 && kind != 3 {
		return nil
	}
	for _, l := range s.db.Leases {
		if l.Project+"/"+l.Network != segment || l.MAC != net.HardwareAddr(in[6:12]).String() {
			continue
		}
		for _, n := range s.db.Subnets {
			if n.Name != l.Network || n.Project != l.Project {
				continue
			}
			p := netip.MustParsePrefix(n.CIDR)
			ip := netip.MustParseAddr(l.IP).AsSlice()
			gw := p.Addr().Next().AsSlice()
			if len(server) > 0 && string(server) != string(gw) || len(requested) > 0 && kind == 3 && string(requested) != string(ip) {
				return nil
			}
			reply := make([]byte, 342)
			copy(reply[:6], []byte{255, 255, 255, 255, 255, 255})
			copy(reply[6:], []byte{2, 0, 0, 0, 0, 1, 8, 0})
			hdr := reply[14:34]
			hdr[0] = 0x45
			b.PutUint16(hdr[2:], 328)
			hdr[8] = 64
			hdr[9] = 17
			copy(hdr[12:], gw)
			copy(hdr[16:], reply[:4])
			var sum uint32
			for i := 0; i < 20; i += 2 {
				sum += uint32(b.Uint16(hdr[i:]))
			}
			for sum > 65535 {
				sum = (sum & 65535) + (sum >> 16)
			}
			b.PutUint16(hdr[10:], ^uint16(sum))
			copy(reply[34:], []byte{0, 67, 0, 68, 1, 52})
			out := reply[42:]
			copy(out, req[:44])
			out[0] = 2
			clear(out[12:28])
			copy(out[16:], ip)
			copy(out[20:], gw)
			msg := byte(2)
			if kind == 3 {
				msg = 5
			}
			opts := []byte{99, 130, 83, 99, 53, 1, msg, 54, 4}
			opts = append(opts, gw...)
			opts = append(opts, 51, 4, 0, 0, 14, 16, 1, 4)
			opts = append(opts, net.CIDRMask(p.Bits(), 32)...)
			if n.Gateway != "" {
				opts = append(opts, 3, 4)
				opts = append(opts, gw...)
			}
			if n.DNS != "" {
				opts = append(opts, 6, 4)
				opts = append(opts, netip.MustParseAddr(n.DNS).AsSlice()...)
			}
			copy(out[236:], append(opts, 255))
			return reply
		}
	}
	return nil
}
