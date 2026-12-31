package main

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"time"
)

type launchTask struct{}

func (s *server) markLaunch(ctx context.Context, m machine, node, stage string) error {
	id, _ := ctx.Value(launchTask{}).(string)
	if id == "" {
		return nil
	}
	t := s.findTask(id)
	if t == nil || t.Resource != m.ID {
		return errors.New("missing launch record")
	}
	if t.State == "cancelling" || ctx.Err() != nil {
		return errors.New("launch cancelled, inspect node")
	}
	t.Stage = stage
	t.Node = node
	t.Project = m.Project
	t.Updated = time.Now().Unix()
	return s.save()
}
func (s *server) scanFor(ctx context.Context) inventory {
	if ctx.Value(writerHeld{}) == true {
		s.mu.Unlock()
		defer s.mu.Lock()
	}
	return s.scan(ctx)
}

// Hold the existing mutation token throughout reconciliation. Do not recreate
// an unconfirmed guest or free its address on the strength of an empty scan.
func (s *server) resolveCreate(r *http.Request, who user) (any, int, error) {
	if who.Role != "admin" {
		return nil, 403, errors.New("administrator required")
	}
	id := r.PathValue("task")
	item := s.findTask(id)
	if item == nil {
		return nil, 404, errors.New("unknown task")
	}
	if item.Path != "/api/v1/instances" || item.State != "inspect" || item.Node == "" || item.Resource == "" || item.Project == "" {
		return nil, 409, errors.New("need an unresolved creation with a recorded destination")
	}
	old := *item
	a, ok := s.agents[old.Node]
	if !ok {
		return nil, 409, errors.New("original node unavailable")
	}
	ctx := r.Context()
	v := s.scanFor(ctx)
	if !v.complete() {
		return nil, 503, errors.New("incomplete inventory")
	}
	found := false
	for _, d := range v.Instances {
		if d.ID != old.Resource {
			continue
		}
		if found || d.Host != old.Node || d.Project != old.Project || d.State != "running" {
			return nil, 409, errors.New("verify guest ownership and startup")
		}
		found = true
	}
	if !found {
		var ack struct{ Cancelled string }
		if e := s.remoteCall(ctx, a, "POST", "reservations/"+old.Resource+"/cancel", nil, &ack); e != nil || ack.Cancelled != old.Resource {
			return nil, 409, errors.New("node did not confirm cancellation")
		}
	}
	item = s.findTask(id)
	if item == nil || *item != old {
		return nil, 409, errors.New("task changed during reconciliation")
	}
	leases := s.db.Leases
	if found {
		s.db.Leases = slices.Clone(leases)
		for i, l := range s.db.Leases {
			if l.ID == old.Resource {
				s.db.Leases[i].Pending = ""
			}
		}
		item.State = "done"
		item.Status = 201
	} else {
		s.db.Leases = slices.DeleteFunc(slices.Clone(leases), func(l lease) bool { return l.ID == old.Resource })
		item.State = "cancelled"
		item.Status = 409
	}
	item.Stage = "reconciled"
	item.Updated = time.Now().Unix()
	if err := s.save(); err != nil {
		*item = old
		s.db.Leases = leases
		return nil, 503, err
	}
	return *item, 200, nil
}
