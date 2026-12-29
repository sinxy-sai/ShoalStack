package main

import (
	"context"
	"errors"
	"net/http"
	"net/netip"
	"slices"
	"strings"
)

type address struct {
	Project string `json:"project"`
	IP      string `json:"ip"`
}
type rule struct {
	Protocol string `json:"protocol"`
	Port     int    `json:"port"`
	Guest    int    `json:"guestPort"`
}
type securityGroup struct {
	Project string `json:"project"`
	Name    string `json:"name"`
	Rules   []rule `json:"rules"`
}
type ingress struct {
	IP    string `json:"ip"`
	Group string `json:"group"`
	Rules []rule `json:"rules"`
}

func (s *server) addIPs(csv string) error {
	for _, val := range strings.Split(csv, ",") {
		ip, err := netip.ParseAddr(strings.TrimSpace(val))
		if err != nil || !ip.Is4() || !(ip.IsLoopback() || ip.IsGlobalUnicast()) || slices.Contains(s.pool, ip.String()) {
			return errors.New("expected distinct unicast IPv4 addresses")
		}
		s.pool = append(s.pool, ip.String())
	}
	return nil
}
func (g securityGroup) valid() bool {
	if !slug.MatchString(g.Name) || len(g.Rules) > 16 {
		return false
	}
	seen := map[rule]bool{}
	for _, r := range g.Rules {
		if r.Protocol != "tcp" && r.Protocol != "udp" || r.Port < 1024 || r.Port > 65535 || r.Guest < 1 || r.Guest > 65535 {
			return false
		}
		r.Guest = 0
		if seen[r] {
			return false
		}
		seen[r] = true
	}
	return true
}
func (v inventory) usesIP(ip string) bool {
	return slices.ContainsFunc(v.Instances, func(d instance) bool { return d.Ingress != nil && d.Ingress.IP == ip })
}
func (s *server) networkRoute(r *http.Request, b []byte, v inventory, scope string) (any, int, error) {
	allowed := func(p string) bool { return (scope == "" || p == scope) && s.project(p) != nil }
	bad := errors.New("invalid network request")
	denied := errors.New("insufficient permissions")
	if !v.complete() {
		return nil, 409, errors.New("inventory incomplete")
	}
	old := s.db
	var project, name, action string
	var out any = struct{}{}
	status := 200
	switch r.Pattern {
	case "POST /api/v1/security-groups":
		var g securityGroup
		if !decode(b, &g) || !g.valid() {
			return nil, 400, bad
		}
		if !allowed(g.Project) {
			return nil, 403, denied
		}
		count := 0
		for _, existing := range s.db.Groups {
			if g.Project != existing.Project {
				continue
			}
			count++
			if g.Name == existing.Name {
				return nil, 409, errors.New("group already exists")
			}
		}
		if count >= 64 {
			return nil, 409, errors.New("group limit reached")
		}
		if g.Rules == nil {
			g.Rules = []rule{}
		}
		s.db.Groups = append(slices.Clone(old.Groups), g)
		project, name, action, out, status = g.Project, g.Name, "group-create", g, 201
	case "DELETE /api/v1/security-groups/{tenant}/{group}":
		project, name, action = r.PathValue("tenant"), r.PathValue("group"), "group-delete"
		if !allowed(project) {
			return nil, 403, denied
		}
		i := slices.IndexFunc(old.Groups, func(g securityGroup) bool { return g.Project == project && g.Name == name })
		if i < 0 {
			return nil, 404, errors.New("unknown group")
		}
		for _, d := range v.Instances {
			if d.Project == project && d.Ingress != nil && d.Ingress.Group == name {
				return nil, 409, errors.New("group in use")
			}
		}
		s.db.Groups = slices.Delete(slices.Clone(old.Groups), i, i+1)
	case "POST /api/v1/floating-ips":
		var req struct {
			Project string `json:"project"`
		}
		if !decode(b, &req) {
			return nil, 400, bad
		}
		if !allowed(req.Project) {
			return nil, 403, denied
		}
		for _, ip := range s.pool {
			if !v.usesIP(ip) && !slices.ContainsFunc(old.Addresses, func(a address) bool { return a.IP == ip }) {
				a := address{req.Project, ip}
				s.db.Addresses = append(slices.Clone(old.Addresses), a)
				project, name, action, out, status = req.Project, ip, "ip-allocate", a, 201
				break
			}
		}
		if name == "" {
			return nil, 409, errors.New("no free address in -floating-ips pool")
		}
	case "DELETE /api/v1/floating-ips/{ip}":
		name, action = r.PathValue("ip"), "ip-release"
		i := slices.IndexFunc(old.Addresses, func(a address) bool { return a.IP == name && allowed(a.Project) })
		if i < 0 {
			return nil, 404, errors.New("unknown address")
		}
		if v.usesIP(name) {
			return nil, 409, errors.New("address in use")
		}
		project = old.Addresses[i].Project
		s.db.Addresses = slices.Delete(slices.Clone(old.Addresses), i, i+1)
	default:
		return nil, 400, bad
	}
	s.record(project, name, action)
	if err := s.save(); err != nil {
		s.db = old
		return nil, 500, errors.New("cannot save network configuration")
	}
	return out, status, nil
}
func (s *server) associate(ctx context.Context, d instance, v inventory, action string, b []byte) (any, int, error) {
	var policy *ingress
	if action == "associate" {
		var req struct {
			IP    string `json:"ip"`
			Group string `json:"group"`
		}
		if !decode(b, &req) {
			return nil, 400, errors.New("expected ip and group")
		}
		if !v.complete() || d.Ingress != nil || v.usesIP(req.IP) || !slices.Contains(s.pool, req.IP) || !slices.Contains(s.db.Addresses, address{d.Project, req.IP}) {
			return nil, 409, errors.New("address unavailable")
		}
		for _, g := range s.db.Groups {
			if g.Project == d.Project && g.Name == req.Group {
				policy = &ingress{req.IP, g.Name, g.Rules}
				break
			}
		}
		if policy == nil {
			return nil, 404, errors.New("unknown group")
		}
	} else if d.Ingress == nil {
		return nil, 409, errors.New("no floating address")
	}
	var out instance
	if err := s.agents[d.Host].call(ctx, "POST", "domains/"+d.ID+"/ingress", map[string]any{"ingress": policy}, &out); err != nil {
		return nil, 409, err
	}
	out.Host = d.Host
	s.audit(d, action)
	return out, 200, nil
}
