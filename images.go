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
	if pin := s.placement.Digests[name]; pin != "" {
		var caps report
		if a.call(r.Context(), "GET", "host", nil, &caps) != nil || !caps.DigestCheck {
			http.Error(w, `{"error":"host cannot verify image digest"}`, 409)
			return
		}
		req.Header.Set("X-Shoal-Image-SHA256", pin)
	}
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

// Stream between preconfigured agents. A digest is mandatory and the
// destination must verify it before publishing the immutable filename.
func (s *server) replicate(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	fail := func(status int, msg string) {
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(map[string]string{"error": msg})
	}
	s.mu.RLock()
	who, ok := s.requestUser(r)
	s.mu.RUnlock()
	if !ok || who.Role != "admin" {
		fail(403, "administrator required")
		return
	}
	var spec struct{ Source, Target, SHA256 string }
	b, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 2048))
	name := r.PathValue("name")
	if e != nil || !decode(b, &spec) || spec.Source == spec.Target || !imageName.MatchString(name) {
		fail(400, "invalid copy")
		return
	}
	src, a := s.agents[spec.Source]
	dst, d := s.agents[spec.Target]
	pin := s.placement.Digests[name]
	if spec.SHA256 == "" {
		spec.SHA256 = pin
	}
	if !a || !d || !validDigest(spec.SHA256) || pin != "" && pin != spec.SHA256 {
		fail(400, "check digest and nodes")
		return
	}
	var capabilities report
	if !src.alive(r.Context()) || !dst.alive(r.Context()) || dst.call(r.Context(), "GET", "host", nil, &capabilities) != nil || !capabilities.DigestCheck {
		fail(409, "require a verifying destination")
		return
	}
	address := "http://reef/v1/images/" + name
	from, to := *src.http, *dst.http
	from.Timeout = 30 * time.Minute
	to.Timeout = from.Timeout
	req, _ := http.NewRequestWithContext(r.Context(), "GET", address, nil)
	res, e := from.Do(req)
	if e != nil {
		fail(502, "source not available")
		return
	}
	defer res.Body.Close()
	if res.StatusCode != 200 || res.ContentLength < 4 || res.ContentLength > 64<<30 {
		fail(409, "source not ready")
		return
	}
	put, _ := http.NewRequestWithContext(r.Context(), "PUT", address, res.Body)
	put.ContentLength = res.ContentLength
	put.Header.Set("X-Shoal-Image-SHA256", spec.SHA256)
	resp, e := to.Do(put)
	if e != nil {
		fail(502, "inspect destination for completion")
		return
	}
	defer resp.Body.Close()
	var out struct {
		Name   string `json:"name"`
		Bytes  int64  `json:"bytes"`
		SHA256 string `json:"sha256"`
	}
	if resp.StatusCode != 201 || json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&out) != nil || out.Name != name || out.Bytes != res.ContentLength || out.SHA256 != spec.SHA256 {
		fail(409, "check digest or existing image")
		return
	}
	w.WriteHeader(201)
	json.NewEncoder(w).Encode(out)
}
