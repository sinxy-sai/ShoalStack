package main

import (
	"errors"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
)

func x86(image string) bool {
	switch filepath.Ext(image) {
	case ".qcow2", ".raw", ".iso", ".x86":
		return true
	}
	return false
}

func (s *server) catalog() []flavor { return append(slices.Clone(flavors), s.db.Flavors...) }
func (s *server) flavorRoute(r *http.Request, b []byte, scope string) (any, int, error) {
	if r.Method == "GET" || r.Method == "HEAD" {
		return s.catalog(), 200, nil
	}
	if scope != "" {
		return nil, 403, errors.New("administrator required")
	}
	old := s.db.Flavors
	status := 200
	if r.Method == "POST" {
		var f flavor
		name := func() string { return strings.TrimSuffix(f.Name, ".x86") }
		if !decode(b, &f) || !strings.HasSuffix(f.Name, ".x86") || !slug.MatchString(name()) || f.CPUs < 1 || f.CPUs > 16 || f.Memory < 128 || f.Memory > 16384 || f.Disk < 1 || f.Disk > 2097152 {
			return nil, 400, errors.New("expected NAME.x86, 1-16 CPUs, 128-16384 MiB RAM, 1-2097152 MiB disk")
		}
		if slices.ContainsFunc(s.catalog(), func(x flavor) bool { return strings.EqualFold(x.Name, f.Name) }) {
			return nil, 409, errors.New("duplicate flavor")
		}
		s.db.Flavors = append(slices.Clone(old), f)
		status = 201
	} else {
		n := r.PathValue("flavor")
		s.db.Flavors = slices.DeleteFunc(slices.Clone(old), func(x flavor) bool { return x.Name == n })
		if len(old) == len(s.db.Flavors) {
			return nil, 404, errors.New("custom flavor not found")
		}
	}
	if err := s.save(); err != nil {
		s.db.Flavors = old
		return nil, 500, err
	}
	return s.catalog(), status, nil
}
