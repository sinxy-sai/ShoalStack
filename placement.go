package main

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"slices"
)

type placementPolicy struct {
	Visibility map[string][]string `json:"visibility"`
	Catalog    string              `json:"catalogSHA256"`
	CPU        map[string]int      `json:"vcpuLimits"`
	Digests    map[string]string   `json:"images"`
}

func (s *server) readPolicy(path string) error {
	b, e := os.ReadFile(path)
	if e != nil {
		return e
	}
	var p placementPolicy
	if e = json.Unmarshal(b, &p); e != nil {
		return e
	}
	for id, n := range p.CPU {
		if !slug.MatchString(id) || n < 1 {
			return errors.New("invalid CPU quota")
		}
	}
	for img, sum := range p.Digests {
		if !imageName.MatchString(img) || !validDigest(sum) {
			return errors.New("invalid image pin")
		}
	}
	if p.Catalog != "" && !validDigest(p.Catalog) {
		return errors.New("invalid catalog digest")
	}
	for image, projects := range p.Visibility {
		if !imageName.MatchString(image) {
			return errors.New("invalid image grant")
		}
		for _, id := range projects {
			if !slug.MatchString(id) {
				return errors.New("invalid image project")
			}
		}
	}
	s.placement = p
	return nil
}
func validDigest(s string) bool {
	b, e := hex.DecodeString(s)
	return e == nil && len(b) == 32 && hex.EncodeToString(b) == s
}
func (s *server) candidates(v, quota inventory, m *machine, c launchRequest) (inventory, error) {
	if !s.visibleImage(m.Project, m.Image) {
		return v, errors.New("unavailable project image")
	}
	used := 0
	for _, d := range quota.Instances {
		if d.Project == m.Project {
			used += max(1, d.CPUs)
		}
	}
	if n := s.placement.CPU[m.Project]; n > 0 && used+m.CPUs > n {
		return v, errors.New("project vCPU limit exceeded")
	}
	m.ImageDigest = s.placement.Digests[m.Image]
	if c.ImageDigest != "" {
		if !validDigest(c.ImageDigest) || m.ImageDigest != "" && c.ImageDigest != m.ImageDigest {
			return v, errors.New("image digest differs from catalog")
		}
		m.ImageDigest = c.ImageDigest
	}
	m.RequireKVM = c.RequireKVM
	if c.RequireKVM && !x86(m.Image) {
		return v, errors.New("KVM requires x86")
	}
	v.Hosts = slices.DeleteFunc(slices.Clone(v.Hosts), func(h host) bool {
		if !s.eligibleCatalog(h) || c.Zone != "" && c.Zone != h.Zone || c.RequireKVM && !h.KVM || m.ImageDigest != "" && !h.DigestCheck {
			return true
		}
		if c.Avoid != "" {
			return slices.ContainsFunc(quota.Instances, func(d instance) bool { return d.Host == h.Name && d.Project == m.Project && d.ID == c.Avoid })
		}
		return false
	})
	return v, nil
}
func (s *server) setAddress(h host, m *machine) error {
	if !h.LocalDHCP && !h.PortFilter {
		return nil
	}
	for _, l := range s.db.Leases {
		if l.ID == m.ID && l.Project == m.Project {
			m.FixedIP = l.IP
			if h.LocalDHCP {
				for _, n := range s.db.Subnets {
					if n.Project == m.Project && n.Name == m.Network {
						m.LAN = &lanSpec{n.CIDR, n.Gateway, n.DNS}
						break
					}
				}
			}
			return nil
		}
	}
	if h.PortFilter {
		return errors.New("filtered network requires a managed address")
	}
	return nil
}

type lanSpec struct{ CIDR, Gateway, DNS string }
