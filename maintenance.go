package main

import (
	"errors"
	"net/http"
	"slices"
	"strings"
)

type relocation struct {
	ID     string `json:"id"`
	To     string `json:"target,omitempty"`
	Reason string `json:"blocked,omitempty"`
}
type drainReport struct {
	Maintenance bool         `json:"maintenance"`
	Moves       []relocation `json:"moves"`
	Remaining   []relocation `json:"remaining"`
}

func (v inventory) destination(d instance, source host) relocation {
	choice := relocation{ID: d.ID}
	switch {
	case d.State != "running" || !x86(d.Image):
		choice.Reason = "requires running x86"
	case d.Ingress != nil:
		choice.Reason = "move public address separately"
	case slices.ContainsFunc(v.Volumes, func(vol volume) bool { return vol.Attached == d.ID }):
		choice.Reason = "local volume attached"
	case source.Fabric == "":
		choice.Reason = "network continuity unknown"
	default:
		for _, h := range v.Hosts {
			if h.Name == source.Name || source.Fabric != h.Fabric || source.PoolID != h.PoolID || source.Zone != h.Zone || d.Accelerator == "kvm" && !h.KVM || source.PortFilter && !h.PortFilter {
				continue
			}
			if d.Snapshot && h.Storage-h.UsedDisk < 2*d.Disk {
				continue
			}
			if v.place(d.machine, h.Name) != "" {
				choice.To = h.Name
				return choice
			}
		}
		choice.Reason = "no compatible destination"
	}
	return choice
}
func (s *server) maintenance(r *http.Request, who user) (any, int, error) {
	if who.Role != "admin" {
		return nil, 403, errors.New("administrator required")
	}
	id, mode := r.PathValue("node"), r.PathValue("mode")
	a, ok := s.agents[id]
	if !ok {
		return nil, 404, errors.New("unknown node")
	}
	if mode != "drain" && mode != "activate" && mode != "evacuate" {
		return nil, 400, errors.New("expected drain, evacuate or activate")
	}
	ctx := r.Context()
	var result drainReport
	if mode != "evacuate" {
		var reply report
		if err := s.remoteCall(ctx, a, "POST", "maintenance/"+mode, nil, &reply); err != nil {
			return nil, 503, err
		}
		if reply.Maintenance != (mode == "drain") {
			return nil, 409, errors.New("check host maintenance status")
		}
		result.Maintenance = reply.Maintenance
		return result, 200, nil
	}
	result.Maintenance = true
	// Rescan each time, never reuse a previous capacity decision after ownership changes.
	moved := map[string]bool{}
	for {
		v := s.scanFor(ctx)
		i := slices.IndexFunc(v.Hosts, func(h host) bool { return h.Name == id })
		if i < 0 || !v.complete() || !v.Hosts[i].Maintenance {
			return nil, 409, errors.New("drain node first and verify inventory")
		}
		var next relocation
		result.Remaining = nil
		for _, d := range v.Instances {
			if d.Host != id {
				continue
			}
			if moved[d.ID] || slices.ContainsFunc(v.Instances, func(x instance) bool { return x.ID == d.ID && x.Host != id }) {
				return nil, 503, errors.New("verify ownership before continuing")
			}
			eligible := v
			eligible.Hosts = slices.Clone(v.Hosts)
			for index, h := range eligible.Hosts {
				if !s.eligibleCatalog(h) {
					eligible.Hosts[index].Maintenance = true
				}
			}
			plan := eligible.destination(d, v.Hosts[i])
			if plan.To == "" {
				result.Remaining = append(result.Remaining, plan)
				continue
			}
			if next.ID == "" {
				next = plan
			}
		}
		if next.ID == "" {
			return result, 200, nil
		}
		if ctx.Err() != nil || s.store != nil && s.store.transaction(nil) != nil {
			return nil, 503, errors.New("lost evacuation lease")
		}
		target := s.sockets[next.To]
		if target == "" || s.sockets[id] == "" {
			return nil, 409, errors.New("missing migration endpoint")
		}
		if strings.HasPrefix(target, "peer:") || strings.HasPrefix(s.sockets[id], "peer:") {
			target = "peer:" + next.To
		}
		s.invalidate()
		var out any
		err := s.remoteCall(ctx, a, "POST", "domains/"+next.ID+"/migrate", map[string]string{"target": target}, &out)
		if err != nil {
			return nil, 503, errors.New("verify ownership of " + next.ID + " before retry: " + err.Error())
		}
		after := s.scanFor(ctx)
		if !after.complete() || !slices.ContainsFunc(after.Instances, func(x instance) bool { return x.ID == next.ID && x.Host == next.To && x.State == "running" }) {
			return nil, 503, errors.New("unconfirmed transfer of " + next.ID)
		}
		moved[next.ID] = true
		result.Moves = append(result.Moves, next)
		s.record("", next.ID, "evacuate-"+id+"-"+next.To)
		if s.save() != nil {
			return nil, 503, errors.New("could not save evacuation history")
		}
	}
}
