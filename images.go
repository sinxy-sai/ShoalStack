package main

import (
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
)

var imageName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,80}\.(bin|linux|x86|initrd|qcow2|iso|raw)$`)

func (s *server) importImage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	s.mu.RLock()
	scope, ok := s.authenticate(r.Header.Get("Authorization"))
	s.mu.RUnlock()
	if !ok || scope != "" {
		http.Error(w, `{"error":"administrator access required"}`, 403)
		return
	}
	a, ok := s.agents[r.PathValue("host")]
	name := r.PathValue("name")
	if !ok || !imageName.MatchString(name) {
		http.Error(w, `{"error":"invalid node or image name"}`, 400)
		return
	}
	limit := int64(64 << 20)
	if x86(name) && !strings.HasSuffix(name, ".x86") {
		limit = 64 << 30
	}
	if r.ContentLength < 4 || r.ContentLength > limit {
		http.Error(w, `{"error":"invalid image size"}`, 400)
		return
	}
	req, err := http.NewRequestWithContext(r.Context(), "PUT", "http://reef/v1/images/"+name, http.MaxBytesReader(w, r.Body, limit))
	if err != nil {
		http.Error(w, `{"error":"invalid request"}`, 400)
		return
	}
	req.ContentLength = r.ContentLength
	client := *a.http
	client.Timeout = 30 * time.Minute
	res, err := client.Do(req)
	if err != nil {
		http.Error(w, `{"error":"upload failed"}`, 502)
		return
	}
	defer res.Body.Close()
	var reply json.RawMessage
	if json.NewDecoder(io.LimitReader(res.Body, 4096)).Decode(&reply) != nil {
		http.Error(w, `{"error":"invalid reply from image store"}`, 502)
		return
	}
	w.WriteHeader(res.StatusCode)
	w.Write(reply)
}
