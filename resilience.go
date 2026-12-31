package main

import (
	"context"
	"slices"
	"time"
)

// Keep uncertain creations allocated until the original agent has durably
// refused future definitions of the same random ID.
func (s *server) reclaim(ctx context.Context, v inventory) {
	if !v.complete() {
		return
	}
	for _, l := range slices.Clone(s.db.Leases) {
		if l.Pending == "" {
			continue
		}
		if slices.ContainsFunc(v.Instances, func(d instance) bool { return d.ID == l.ID }) {
			s.confirm(l.ID)
			continue
		}
		a, ok := s.agents[l.Pending]
		if !ok {
			continue
		}
		var ack struct{ Cancelled string }
		child, cancel := context.WithTimeout(ctx, 2*time.Second)
		err := a.call(child, "POST", "reservations/"+l.ID+"/cancel", nil, &ack)
		cancel()
		if err == nil && ack.Cancelled == l.ID {
			s.release(l.ID)
			s.record(l.Project, l.ID, "reservation-reclaimed")
			_ = s.save()
		}
	}
}
func (s *server) confirm(id string) {
	for i, l := range s.db.Leases {
		if l.ID == id && l.Pending != "" {
			s.db.Leases[i].Pending = ""
			if s.save() != nil {
				s.db.Leases[i] = l
			}
			return
		}
	}
}

func (v inventory) compatible(m machine, h host) bool {
	for _, d := range v.Instances {
		if d.Project != m.Project || d.Network != m.Network || d.ID == m.ID || d.Host == h.Name {
			continue
		}
		if h.Fabric == "" || !slices.ContainsFunc(v.Hosts, func(n host) bool { return n.Name == d.Host && n.Fabric == h.Fabric }) {
			return false
		}
	}
	return true
}
func (v inventory) stale(id, scope string) bool {
	for _, h := range v.Hosts {
		for _, d := range h.reserved {
			if d.ID == id && (scope == "" || scope == d.Project) {
				return true
			}
		}
	}
	return false
}
func (v inventory) display() inventory {
	v.Instances = slices.Clone(v.Instances)
	for _, h := range v.Hosts {
		for _, d := range h.reserved {
			if slices.ContainsFunc(v.Instances, func(x instance) bool { return x.ID == d.ID }) {
				continue
			}
			d.State = "unknown"
			d.Host = h.Name
			d.Error = "last known state, host offline"
			v.Instances = append(v.Instances, d)
		}
	}
	return v
}
