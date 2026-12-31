package main

import (
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"
)

type user struct {
	Name    string `json:"name"`
	Project string `json:"project"`
	Role    string `json:"role"`
	Expires int64  `json:"expires"`
}
type principal struct {
	User user
	Hash [32]byte
}

func (s *server) identity(header string) (user, bool) {
	if scope, ok := s.authenticate(header); ok {
		if scope == "" {
			return user{Name: "admin", Role: "admin"}, true
		}
		return user{Name: "project-token", Project: scope, Role: "operator"}, true
	}
	token, ok := strings.CutPrefix(header, "Bearer ")
	if !ok || len(token) != 64 {
		return user{}, false
	}
	hash := sha256.Sum256([]byte(token))
	for _, p := range s.db.Users {
		if subtle.ConstantTimeCompare(hash[:], p.Hash[:]) == 1 && p.User.Expires > time.Now().Unix() && s.project(p.User.Project) != nil {
			return p.User, true
		}
	}
	return user{}, false
}
func (u user) permits(r *http.Request) bool {
	if u.Role == "admin" {
		return true
	}
	if strings.HasPrefix(r.URL.Path, "/api/v1/users") {
		return false
	}
	if u.Role == "operator" {
		return true
	}
	if r.Method == "GET" || r.Method == "HEAD" {
		return r.Pattern != "GET /api/v1/instances/{id}/console"
	}
	if u.Role == "compute" {
		if r.Pattern == "POST /api/v1/instances" {
			return true
		}
		if r.Pattern == "POST /api/v1/instances/{id}/{action}" {
			switch r.PathValue("action") {
			case "start", "shutdown", "pause", "resume", "restart", "stop":
				return true
			}
		}
	}
	return false
}
func (s *server) users(r *http.Request, b []byte) (any, int, error) {
	old := s.db.Users
	var out any
	status := 200
	id := r.PathValue("username")
	i := slices.IndexFunc(old, func(p principal) bool { return p.User.Name == id })
	switch r.Method {
	case "POST":
		var u user
		if !decode(b, &u) || !slug.MatchString(u.Name) || u.Name == "admin" || u.Name == "project-token" || s.project(u.Project) == nil || !slices.Contains([]string{"viewer", "operator", "compute"}, u.Role) {
			return nil, 400, errors.New("invalid user, project or role")
		}
		now := time.Now().Unix()
		if u.Expires == 0 {
			u.Expires = now + 86400
		}
		if u.Expires <= now || u.Expires > now+90*86400 {
			return nil, 400, errors.New("expiry must be within 90 days")
		}
		if slices.ContainsFunc(old, func(p principal) bool { return strings.EqualFold(p.User.Name, u.Name) }) {
			return nil, 409, errors.New("username in use")
		}
		token := random(32)
		s.db.Users = append(slices.Clone(old), principal{u, sha256.Sum256([]byte(token))})
		out = map[string]any{"user": u, "token": token}
		status = 201
	case "DELETE":
		if i < 0 {
			return nil, 404, errors.New("unknown user")
		}
		s.db.Users = slices.Delete(slices.Clone(old), i, i+1)
		out = struct{}{}
	default:
		list := []user{}
		for _, p := range old {
			list = append(list, p.User)
		}
		return list, 200, nil
	}
	if e := s.save(); e != nil {
		s.db.Users = old
		return nil, 500, e
	}
	return out, status, nil
}
