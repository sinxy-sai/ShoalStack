package main

import (
	"errors"
	"net/http"
	"slices"
	"strings"
)

type diskOp struct {
	ID      string `json:"id,omitempty"`
	Name    string `json:"name,omitempty"`
	Source  string `json:"source,omitempty"`
	Target  string `json:"target,omitempty"`
	Project string `json:"project,omitempty"`
	PoolID  string `json:"poolID,omitempty"`
	Disk    int    `json:"diskMiB,omitempty"`
}

func (s *server) diskAction(r *http.Request, b []byte, v inventory, d volume, action string) (any, int, error) {
	var q diskOp
	if !v.complete() || d.Attached != "" || !decode(b, &q) {
		return nil, 409, errors.New("require detached volume and complete inventory")
	}
	p := s.project(d.Project)
	if p == nil {
		return nil, 404, errors.New("unknown project")
	}
	req := diskOp{Project: d.Project}
	extra := 0
	switch action {
	case "move":
		if !slug.MatchString(q.Target) || q.Target == d.Host {
			return nil, 400, errors.New("invalid target")
		}
		var source, target host
		for _, n := range v.Hosts {
			if n.Name == d.Host {
				source = n
			}
			if n.Name == q.Target {
				target = n
			}
		}
		if source.PoolID == "" || source.PoolID != target.PoolID || target.Maintenance || target.Storage-target.UsedDisk < d.Disk {
			return nil, 409, errors.New("target must have space and share a pool")
		}
		req.Source = d.Host
		req.Target = q.Target
		req.PoolID = source.PoolID
	case "snapshot", "clone":
		if !slug.MatchString(q.Name) || slices.ContainsFunc(v.Volumes, func(x volume) bool { return x.Project == d.Project && strings.EqualFold(x.Name, q.Name) }) {
			return nil, 409, errors.New("check new name")
		}
		req.Name = q.Name
		req.ID = "vol-" + random(8)
		extra = d.Disk
	case "grow":
		if q.Disk <= d.Disk || q.Disk > 2097152 || d.ReadOnly {
			return nil, 400, errors.New("invalid growth")
		}
		req.Disk = q.Disk
		extra = q.Disk - d.Disk
	case "cancel-move":
	default:
		return nil, 400, errors.New("unknown action")
	}
	if extra > 0 {
		if e := p.allows(v, machine{Disk: extra}, true); e != nil {
			return nil, 409, e
		}
	}
	s.invalidate()
	defer s.scan(r.Context())
	var out volume
	dest := d.Host
	send := func(op string) error {
		return s.remoteCall(r.Context(), s.agents[dest], "POST", "volumes/"+d.ID+"/"+op, req, &out)
	}
	if action == "move" {
		if e := send("prepare"); e != nil {
			return nil, 409, e
		}
		dest = req.Target
		if e := send("claim"); e != nil {
			return nil, 409, errors.New("transfer unconfirmed, inspect both nodes before retry or cancel-move")
		}
	} else if e := send(action); e != nil {
		return nil, 409, e
	}
	out.Host = dest
	s.audit(instance{machine: machine{Project: d.Project, Name: d.Name}}, "volume-"+action)
	return out, 200, nil
}
