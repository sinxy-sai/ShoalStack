package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
)

// Persist the plan (including instance IDs) before submitting host changes.
// Never save keys or user-data in the registry or adopt an unrelated guest.
type stack struct {
	Project string   `json:"project"`
	Name    string   `json:"name"`
	State   string   `json:"state"`
	Members []string `json:"members"`
}
type template struct {
	Project string `json:"project"`
	Name    string `json:"name"`
	Nodes   []struct {
		launchRequest
		Count int `json:"count"`
	} `json:"nodes"`
}

func (t template) expand() ([]launchRequest, error) {
	if !slug.MatchString(t.Name) || !slug.MatchString(t.Project) || len(t.Nodes) == 0 {
		return nil, errors.New("invalid stack identity")
	}
	var plan []launchRequest
	names := map[string]bool{}
	for _, node := range t.Nodes {
		if node.Project != "" && node.Project != t.Project || !slug.MatchString(node.Name) || node.Count < 1 || node.Count+len(plan) > 16 || node.Count > 16 {
			return nil, errors.New("expected 1..16 members in one project")
		}
		for n := 1; n <= node.Count; n++ {
			spec := node.launchRequest
			spec.Project = t.Project
			spec.Name = fmt.Sprintf("%s-%s-%d", t.Name, node.Name, n)
			if names[spec.Name] || !slug.MatchString(spec.Name) {
				return nil, errors.New("duplicate or invalid instance name")
			}
			names[spec.Name] = true
			plan = append(plan, spec)
		}
	}
	return plan, nil
}
func (s *server) stackRoute(r *http.Request, b []byte, scope string) (any, int, error) {
	allowed := func(p string) bool { return scope == "" || p == scope }
	old := s.db.Stacks
	if r.Method == "GET" || r.Method == "HEAD" {
		return slices.DeleteFunc(slices.Clone(old), func(x stack) bool { return !allowed(x.Project) }), 200, nil
	}
	if r.Method == "DELETE" {
		project, name := r.PathValue("tenant"), r.PathValue("stack")
		if !allowed(project) {
			return nil, 403, errors.New("project denied")
		}
		i := slices.IndexFunc(old, func(x stack) bool { return x.Project == project && x.Name == name })
		if i < 0 {
			return nil, 404, errors.New("unknown stack")
		}
		if e := s.removeStack(r.Context(), old[i]); e != nil {
			return nil, 409, e
		}
		s.db.Stacks = slices.Delete(slices.Clone(old), i, i+1)
		if e := s.save(); e != nil {
			s.db.Stacks = old
			return nil, 500, e
		}
		return struct{}{}, 200, nil
	}
	var t template
	if !decode(b, &t) {
		return nil, 400, errors.New("invalid template")
	}
	if !allowed(t.Project) || s.project(t.Project) == nil {
		return nil, 403, errors.New("project denied")
	}
	plan, e := t.expand()
	if e != nil {
		return nil, 400, e
	}
	if slices.ContainsFunc(old, func(x stack) bool { return x.Project == t.Project && x.Name == t.Name }) {
		return nil, 409, errors.New("stack already exists")
	}
	v := s.scan(r.Context())
	if !v.complete() {
		return nil, 409, errors.New("incomplete inventory")
	}
	st := stack{Project: t.Project, Name: t.Name, State: "creating"}
	for range plan {
		st.Members = append(st.Members, "vm-"+random(8))
	}
	i := len(old)
	s.db.Stacks = append(slices.Clone(old), st)
	if e = s.save(); e != nil {
		s.db.Stacks = old
		return nil, 500, e
	}
	for n, spec := range plan {
		d, err := s.launchID(r.Context(), v, spec, st.Members[n])
		if err != nil {
			s.db.Stacks[i].State = "partial"
			if e = s.save(); e != nil {
				return nil, 500, e
			}
			return nil, 409, fmt.Errorf("inspect stack %s, failed at %s: %w", t.Name, spec.Name, err)
		}
		s.audit(d, "stack-create")
		v = s.scan(r.Context())
	}
	s.db.Stacks[i].State = "ready"
	if e = s.save(); e != nil {
		return nil, 500, e
	}
	return s.db.Stacks[i], 201, nil
}
func (s *server) removeStack(ctx context.Context, st stack) error {
	v := s.scan(ctx)
	if !v.complete() {
		return errors.New("incomplete inventory")
	}
	var targets []instance
	for _, d := range v.Instances {
		if !slices.Contains(st.Members, d.ID) {
			continue
		}
		if d.Project != st.Project || d.State != "stopped" || d.Ingress != nil || slices.ContainsFunc(v.Volumes, func(x volume) bool { return x.Attached == d.ID }) {
			return errors.New("stop members and release addresses and volumes first")
		}
		targets = append(targets, d)
	}
	for _, d := range targets {
		if e := s.agents[d.Host].call(ctx, "DELETE", "domains/"+d.ID, nil, &struct{}{}); e != nil {
			return e
		}
		s.release(d.ID)
		s.audit(d, "stack-delete")
	}
	return nil
}
