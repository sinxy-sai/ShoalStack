package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
)

type task struct {
	Stage    string `json:"stage,omitempty"`
	Node     string `json:"node,omitempty"`
	Project  string `json:"project,omitempty"`
	ID       string `json:"id"`
	Path     string `json:"path"`
	State    string `json:"state"`
	Created  int64  `json:"created"`
	Updated  int64  `json:"updated"`
	Status   int    `json:"status,omitempty"`
	Resource string `json:"resource,omitempty"`
}
type taskRecord struct {
	Task                task
	Owner, Key, Payload [32]byte
}
type writerHeld struct{}

// Only release the registry lock for RPCs where the outer writer token
// still serializes quota checks, host mutations, and the final commit.
func (s *server) remoteCall(ctx context.Context, a agent, method, path string, in, out any) error {
	if ctx.Value(writerHeld{}) == true {
		s.mu.Unlock()
		defer s.mu.Lock()
	}
	return a.call(ctx, method, path, in, out)
}
func (s *server) recoverTasks() error {
	changed := false
	for i := range s.db.Tasks {
		t := &s.db.Tasks[i].Task
		switch t.State {
		case "running", "cancelling":
			t.State = "inspect"
		case "queued":
			t.State = "interrupted"
		default:
			continue
		}
		t.Updated = time.Now().Unix()
		changed = true
	}
	if changed {
		return s.save()
	}
	return nil
}
func (s *server) taskRoute(r *http.Request, b []byte) (any, int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	auth := r.Header.Get("Authorization")
	who, ok := s.requestUser(r)
	if !ok {
		return nil, 401, errors.New("invalid access token")
	}
	own := ownerID(who, auth)
	key := sha256.Sum256([]byte(r.Header.Get("Idempotency-Key")))
	digest := sha256.Sum256(append([]byte(r.Method+" "+r.URL.Path+"\n"), b...))
	id := r.PathValue("task")
	submit := r.Method == "POST"
	evacuation := who.Role == "admin" && r.Pattern == "POST /api/v1/hosts/{node}/{mode}" && r.PathValue("mode") == "evacuate"
	if submit && !evacuation && (!who.permits(r) || !strings.HasPrefix(r.Pattern, "POST /api/v1/instances") && r.Pattern != "POST /api/v1/stacks" || r.PathValue("action") == "console") {
		return nil, 403, errors.New("operation not supported as a task")
	}
	if submit && !slug.MatchString(r.Header.Get("Idempotency-Key")) {
		return nil, 400, errors.New("provide Idempotency-Key (1..40 letters, digits, dash or underscore)")
	}
	var list = []task{}
	for i := range s.db.Tasks {
		record := &s.db.Tasks[i]
		if record.Owner != own && (who.Role != "admin" || submit) {
			continue
		}
		t := record.Task
		if submit {
			if record.Key != key {
				continue
			}
			if record.Payload != digest {
				return nil, 409, errors.New("different request for idempotency key")
			}
			return t, 202, nil
		}
		if id == "" {
			list = append(list, t)
			continue
		}
		if id != t.ID {
			continue
		}
		if r.Method == "DELETE" {
			if t.State != "queued" && t.State != "running" {
				return nil, 409, errors.New("task no longer cancellable")
			}
			t.Updated = time.Now().Unix()
			if t.State == "queued" {
				t.State = "cancelled"
			} else {
				t.State = "cancelling"
			}
			old := record.Task
			record.Task = t
			if err := s.save(); err != nil {
				record.Task = old
				return nil, 503, err
			}
			if cancel := s.cancels[t.ID]; cancel != nil {
				cancel()
			}
		}
		return t, 200, nil
	}
	if !submit {
		if id == "" {
			return list, 200, nil
		}
		return nil, 404, errors.New("unknown task")
	}
	now := time.Now().Unix()
	records := slices.DeleteFunc(slices.Clone(s.db.Tasks), func(j taskRecord) bool {
		return j.Task.Updated < now-86400 && slices.Contains([]string{"done", "cancelled", "failed", "interrupted"}, j.Task.State)
	})
	if len(records) >= 512 {
		return nil, 429, errors.New("task history full")
	}
	t := task{ID: "job-" + random(10), Path: r.URL.Path, State: "queued", Created: now, Updated: now}
	if r.Pattern == "POST /api/v1/instances" {
		t.Resource = "vm-" + random(8)
		t.Stage = "scheduled"
	}
	old := s.db.Tasks
	s.db.Tasks = append(records, taskRecord{t, own, key, digest})
	if err := s.save(); err != nil {
		s.db.Tasks = old
		return nil, 503, err
	}
	if s.cancels == nil {
		s.cancels = map[string]context.CancelFunc{}
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 31*time.Minute)
	s.cancels[t.ID] = cancel
	req := r.Clone(ctx)
	req.Body = http.NoBody
	req.Header.Del("Prefer")
	go s.runTask(req, b, t.ID)
	return t, 202, nil
}
func (s *server) findTask(id string) *task {
	for i := range s.db.Tasks {
		if s.db.Tasks[i].Task.ID == id {
			return &s.db.Tasks[i].Task
		}
	}
	return nil
}
func (s *server) runTask(r *http.Request, b []byte, id string) {
	s.writer.Lock()
	defer s.writer.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	defer func() { s.cancels[id](); delete(s.cancels, id) }()
	t := s.findTask(id)
	if t == nil || t.State != "queued" {
		return
	}
	if r.Context().Err() != nil {
		t.State = "interrupted"
		_ = s.save()
		return
	}
	t.State = "running"
	t.Updated = time.Now().Unix()
	if s.save() != nil {
		t.State = "interrupted"
		return
	}
	r = r.WithContext(context.WithValue(r.Context(), writerHeld{}, true))
	if r.Pattern == "POST /api/v1/instances" {
		r = r.WithContext(context.WithValue(r.Context(), launchTask{}, t.ID))
	}
	who, _ := s.requestUser(r)
	res, status, err := s.dispatch(r, b)
	t = s.findTask(id)
	t.Updated = time.Now().Unix()
	t.Status = status
	t.State = "done"
	if err != nil {
		t.State = "failed"
		if status >= 500 || r.Context().Err() != nil || strings.Contains(err.Error(), "unconfirmed") || strings.Contains(err.Error(), "unavailable") {
			t.State = "inspect"
		}
	}
	if t.Path == "/api/v1/instances" {
		if t.State == "done" {
			t.Stage = "started"
		} else if t.Stage == "defining" || t.Stage == "starting" {
			t.State = "inspect"
		}
	}
	if report, ok := res.(drainReport); ok {
		t.Resource = fmt.Sprintf("moved %d, remaining %d", len(report.Moves), len(report.Remaining))
		if len(report.Remaining) > 0 {
			t.State = "inspect"
		}
	}
	if d, ok := res.(instance); ok && t.Resource == "" {
		t.Resource = d.ID
	}
	if report, ok := res.(json.RawMessage); ok {
		var obj struct{ ID string }
		if json.Unmarshal(report, &obj) == nil {
			t.Resource = obj.ID
		}
	}
	s.logged(who, r, status)
	if s.save() != nil {
		t.State = "inspect"
	}
}
func (s *server) taskHTTP(w http.ResponseWriter, r *http.Request, b []byte) {
	res, status, err := s.taskRoute(r, b)
	if err != nil {
		res = map[string]string{"error": err.Error()}
	}
	if item, ok := res.(task); ok {
		w.Header().Set("Location", "/api/v1/tasks/"+item.ID)
	}
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(res)
}
