package main

import (
	"errors"
	"net/http"
	"strings"
)

type volume struct {
	Target   string `json:"movingTo,omitempty"`
	ReadOnly bool   `json:"snapshot,omitempty"`
	ID       string `json:"id"`
	Name     string `json:"name"`
	Project  string `json:"project"`
	Disk     int    `json:"diskMiB"`
	Host     string `json:"host,omitempty"`
	Attached string `json:"attachedTo,omitempty"`
}

func (s *server) volumeRoute(r *http.Request, b []byte, v inventory, scope string) (any, int, error) {
	id := r.PathValue("id")
	var vol volume
	var in any
	path, op, code := "volumes", "create", 201
	if id == "" {
		if !decode(b, &vol) || vol.ReadOnly || vol.Target != "" || vol.ID != "" || vol.Attached != "" || !slug.MatchString(vol.Name) || vol.Disk < 1 || vol.Disk > 2097152 {
			return nil, 400, errors.New("invalid volume")
		}
		if scope != "" && vol.Project != scope {
			return nil, 403, errors.New("project mismatch")
		}
		p := s.project(vol.Project)
		if p == nil || !v.complete() || !slug.MatchString(vol.Host) || s.agents[vol.Host].http == nil {
			return nil, 409, errors.New("check project and hosts")
		}
		for _, old := range v.Volumes {
			if old.Project == vol.Project && strings.EqualFold(old.Name, vol.Name) {
				return nil, 409, errors.New("volume name already in use")
			}
		}
		if err := p.allows(v, machine{Disk: vol.Disk}, true); err != nil {
			return nil, 409, err
		}
		vol.ID = "vol-" + random(8)
		spec := vol
		spec.Host = ""
		in = spec
	} else {
		for _, old := range v.Volumes {
			if old.ID == id && (scope == "" || scope == old.Project) {
				if vol.ID != "" {
					return nil, 409, errors.New("ambiguous volume")
				}
				vol = old
			}
		}
		if vol.ID == "" || !slug.MatchString(id) {
			return nil, 404, errors.New("volume not found")
		}
		path += "/" + id
		code = 200
		op = "delete"
		if r.Method == "POST" {
			op = r.PathValue("action")
			switch op {
			case "move", "cancel-move", "clone", "snapshot", "grow":
				return s.diskAction(r, b, v, vol, op)
			}
			var req struct {
				Instance string `json:"instance"`
			}
			if (op != "hot-attach" && op != "hot-detach" && op != "attach" && op != "detach") || !decode(b, &req) || !slug.MatchString(req.Instance) {
				return nil, 400, errors.New("invalid attachment")
			}
			found := false
			for _, d := range v.Instances {
				if d.ID == req.Instance && d.Host == vol.Host && d.Project == vol.Project {
					found = true
				}
			}
			if !found {
				return nil, 409, errors.New("require an instance on the same host and project")
			}
			path += "/" + op
			in = req
		}
	}
	var out volume
	if r.Pattern == "POST /api/v1/volumes" {
		s.invalidate()
		defer s.scan(r.Context())
	}
	if err := s.agents[vol.Host].call(r.Context(), r.Method, path, in, &out); err != nil {
		return nil, 409, err
	}
	s.audit(instance{machine: machine{Name: vol.Name, Project: vol.Project}}, "volume-"+op)
	if op == "delete" {
		return struct{}{}, 200, nil
	}
	out.Host = vol.Host
	return out, code, nil
}
