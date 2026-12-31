package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
)

type server struct {
	notices    chan []byte
	placement  placementPolicy
	federation *federation
	writer     sync.Mutex
	cancels    map[string]context.CancelFunc
	services   []*service
	telemetry  telemetry
	store      *store
	cache      nodeCache
	pool       []string
	// Serialize mutating calls across the quota check and host reservation.
	mu         sync.RWMutex
	agents     map[string]agent
	sockets    map[string]string
	db         registry
	dir, admin string
}
type overview struct {
	Stacks     []stack         `json:"stacks"`
	Statements []statement     `json:"statements"`
	Groups     []securityGroup `json:"securityGroups"`
	Addresses  []address       `json:"floatingIPs"`
	inventory
	Admin    bool      `json:"admin"`
	Projects []project `json:"projects"`
	Flavors  []flavor  `json:"flavors"`
	Events   []event   `json:"events"`
}
type create struct {
	Host    string `json:"host,omitempty"`
	Project string `json:"project"`
	Name    string `json:"name"`
	Network string `json:"network"`
	Image   string `json:"image"`
	Flavor  string `json:"flavor"`
}

func (s *server) project(name string) *project {
	for _, a := range s.db.Projects {
		if a.Project.Name == name {
			return &a.Project
		}
	}
	return nil
}
func (s *server) summary(v inventory, scope string) overview {
	o := overview{Admin: scope == "", inventory: v.display(), Flavors: s.catalog(), Events: []event{}}
	o.Stacks = []stack{}
	for _, x := range s.db.Stacks {
		if scope == "" || x.Project == scope {
			x.Fingerprints = nil
			if x.State == "ready" {
				if !v.complete() {
					x.State = "unknown"
				} else {
					for _, id := range x.Members {
						if !slices.ContainsFunc(v.Instances, func(d instance) bool { return d.Project == x.Project && d.ID == id }) {
							x.State = "degraded"
							break
						}
					}
				}
			}
			o.Stacks = append(o.Stacks, x)
		}
	}
	o.Statements = []statement{}
	for _, x := range s.db.Bills {
		if scope == "" || x.Project == scope {
			o.Statements = append(o.Statements, x)
		}
	}
	o.Groups = []securityGroup{}
	o.Addresses = []address{}
	for _, g := range s.db.Groups {
		if scope == "" || g.Project == scope {
			o.Groups = append(o.Groups, g)
		}
	}
	for _, a := range s.db.Addresses {
		if scope == "" || a.Project == scope {
			o.Addresses = append(o.Addresses, a)
		}
	}
	for _, p := range s.db.Projects {
		if scope == "" || scope == p.Project.Name {
			o.Projects = append(o.Projects, p.Project)
		}
	}
	for _, e := range s.db.Events {
		if scope == "" || scope == e.Project {
			o.Events = append(o.Events, e)
		}
	}
	if scope != "" {
		o.Hosts = slices.Clone(o.Hosts)
		o.Volumes = slices.DeleteFunc(slices.Clone(o.Volumes), func(v volume) bool { return v.Project != scope })
		o.Instances = slices.DeleteFunc(o.Instances, func(d instance) bool { return d.Project != scope })
		// Expose image names, not other tenants' allocation counters.
		for i, h := range o.Hosts {
			o.Hosts[i] = host{Name: h.Name, Fabric: h.Fabric, Online: h.Online, LastSeen: h.LastSeen, Images: slices.DeleteFunc(slices.Clone(h.Images), func(name string) bool { return !s.visibleImage(scope, name) || !s.eligibleCatalog(h) })}
		}
	}
	return o
}

func (s *server) launch(ctx context.Context, v inventory, c create) (instance, error) {
	return s.launchConfigured(ctx, v, launchRequest{create: c})
}
func (s *server) launchConfigured(ctx context.Context, v inventory, c launchRequest) (instance, error) {
	if id, ok := ctx.Value(launchTask{}).(string); ok {
		t := s.findTask(id)
		if t == nil || t.Resource == "" {
			return instance{}, errors.New("missing launch record")
		}
		return s.launchID(ctx, v, c, t.Resource)
	}
	return s.launchID(ctx, v, c, "vm-"+random(8))
}
func (s *server) launchID(ctx context.Context, v inventory, c launchRequest, id string) (instance, error) {
	var out instance
	quota, known := v.reservedInventory()
	if !known {
		return out, errors.New("inventory incomplete, creation suspended")
	}
	p := s.project(c.Project)
	if p == nil || !slug.MatchString(c.Name) || !slug.MatchString(c.Network) {
		return out, errors.New("invalid project, instance or network")
	}
	m := machine{ID: id, Project: c.Project, Name: c.Name, Image: c.Image, Network: c.Network}
	if err := c.prepare(&m); err != nil {
		return out, err
	}
	for _, f := range s.catalog() {
		if f.Name == c.Flavor {
			m.CPUs = f.CPUs
			m.Memory = f.Memory
			m.Disk = f.Disk
		}
	}
	if strings.HasSuffix(c.Flavor, ".x86") != x86(m.Image) {
		return out, errors.New("image and flavor architectures differ")
	}
	if m.Memory == 0 {
		return out, errors.New("unknown flavor")
	}
	if err := p.allows(quota, m, false); err != nil {
		return out, err
	}
	choices, err := s.candidates(v, quota, &m, c)
	if err != nil {
		return out, err
	}
	dest := choices.place(m, c.Host)
	if dest == "" {
		return out, errors.New("no available host with this image and capacity")
	}
	if err := s.reserveOn(&m, dest); err != nil {
		return out, err
	}
	for _, h := range choices.Hosts {
		if h.Name == dest {
			if e := s.setAddress(h, &m); e != nil {
				s.release(m.ID)
				return out, e
			}
		}
	}
	if err := s.markLaunch(ctx, m, dest, "defining"); err != nil {
		s.release(m.ID)
		return out, err
	}
	a := s.agents[dest]
	// Invalidate before reservation. A lost acknowledgement must fail closed.
	s.cache.mu.Lock()
	delete(s.cache.recent, dest)
	s.cache.mu.Unlock()
	defer s.scanFor(ctx)
	if err := s.remoteCall(ctx, a, "POST", "domains", m, &out); err != nil {
		var refused rejected
		if errors.As(err, &refused) {
			_ = s.markLaunch(ctx, m, dest, "rejected")
			s.release(m.ID)
		}
		return out, err
	}
	s.confirm(m.ID)
	if err := s.markLaunch(ctx, m, dest, "starting"); err != nil {
		return out, err
	}
	if err := s.remoteCall(ctx, a, "POST", "domains/"+m.ID+"/start", nil, &out); err != nil {
		var refusal rejected
		if !errors.As(err, &refusal) {
			return out, fmt.Errorf("start unconfirmed, inspect %s on %s: %w", m.ID, dest, err)
		}
		// Only remove the new definition. The host refuses to delete a live guest.
		cleanup, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		if e := a.call(cleanup, "DELETE", "domains/"+m.ID, nil, &struct{}{}); e != nil {
			return out, fmt.Errorf("verify %s after start error: %w", m.ID, err)
		}
		s.release(m.ID)
		_ = s.markLaunch(ctx, m, dest, "removed")
		return out, err
	}
	out.Host = dest
	return out, nil
}

func (s *server) routes() http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("POST /api/v1/hosts/{node}/{mode}", s.handle)
	m.HandleFunc("POST /api/v1/tasks/{task}/reconcile", s.handle)
	m.HandleFunc("GET /api/v1/metrics", s.metrics)
	for _, pattern := range []string{"GET /api/v1/tasks", "GET /api/v1/tasks/{task}", "DELETE /api/v1/tasks/{task}"} {
		m.HandleFunc(pattern, s.handle)
	}
	for _, pattern := range []string{"PUT /api/v1/stacks/{tenant}/{stack}", "GET /api/v1/stacks", "POST /api/v1/stacks", "DELETE /api/v1/stacks/{tenant}/{stack}", "GET /api/v1/billing", "PUT /api/v1/rates"} {
		m.HandleFunc(pattern, s.handle)
	}
	m.HandleFunc("GET /api/v1/services", s.handle)
	m.HandleFunc("GET /api/v1/monitoring", s.handle)
	m.HandleFunc("POST /api/v1/replicas/{name}", s.replicate)
	m.HandleFunc("GET /api/v1/images", s.handle)
	m.HandleFunc("PUT /api/v1/images/{host}/{name}", s.importImage)
	for _, path := range []string{"GET /api/v1/users", "POST /api/v1/users", "DELETE /api/v1/users/{username}", "GET /api/v1/me", "GET /api/v1/subnets", "POST /api/v1/subnets", "DELETE /api/v1/subnets/{tenant}/{subnet}", "GET /api/v1/flavors", "POST /api/v1/flavors", "DELETE /api/v1/flavors/{flavor}", "POST /api/v1/security-groups", "DELETE /api/v1/security-groups/{tenant}/{group}", "POST /api/v1/floating-ips", "DELETE /api/v1/floating-ips/{ip}", "POST /api/v1/volumes", "POST /api/v1/volumes/{id}/{action}", "DELETE /api/v1/volumes/{id}", "GET /api/v1/overview", "POST /api/v1/projects", "POST /api/v1/projects/{project}/rotate",
		"DELETE /api/v1/projects/{project}", "POST /api/v1/instances", "GET /api/v1/instances/{id}/metadata", "GET /api/v1/instances/{id}/console",
		"POST /api/v1/instances/{id}/{action}", "DELETE /api/v1/instances/{id}"} {
		m.HandleFunc(path, s.handle)
	}
	return s.federationMiddleware(s.instrument(m))
}
func (s *server) handle(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 8192))
	if err != nil {
		http.Error(w, "payload too large", 413)
		return
	}
	// Never hold locks while receiving a request or writing to a slow client.
	if strings.HasPrefix(r.URL.Path, "/api/v1/tasks") && r.Method != "POST" || r.Method == "POST" && r.Header.Get("Prefer") == "respond-async" {
		s.taskHTTP(w, r, body)
		return
	}
	readOnly := r.Method == "GET"
	if readOnly {
		s.mu.RLock()
	} else {
		s.writer.Lock()
		defer s.writer.Unlock()
		r = r.WithContext(context.WithValue(r.Context(), writerHeld{}, true))
		s.mu.Lock()
	}
	var res any
	var status int
	if !readOnly && s.store != nil && s.store.transaction(nil) != nil {
		status, err = 503, errors.New("expired controller lease")
	} else {
		res, status, err = s.dispatch(r, body)
	}
	if readOnly {
		s.mu.RUnlock()
	} else {
		s.mu.Unlock()
	}
	if err != nil {
		res = map[string]string{"error": err.Error()}
	}
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(res)
}
func decode(b []byte, dst any) bool {
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	return d.Decode(dst) == nil && d.Decode(&struct{}{}) == io.EOF
}
func (s *server) dispatch(r *http.Request, b []byte) (any, int, error) {
	who, ok := s.requestUser(r)
	scope := who.Project
	if !ok {
		return nil, 401, errors.New("invalid access token")
	}
	if r.Pattern == "POST /api/v1/tasks/{task}/reconcile" {
		return s.resolveCreate(r, who)
	}
	if r.Pattern == "POST /api/v1/hosts/{node}/{mode}" {
		return s.maintenance(r, who)
	}
	if r.Pattern == "GET /api/v1/services" {
		return s.serviceStatus(scope), 200, nil
	}
	if r.Pattern == "GET /api/v1/monitoring" {
		return s.monitor(who)
	}
	if !who.permits(r) {
		return nil, 403, errors.New("role denied")
	}
	if r.Pattern == "GET /api/v1/billing" || r.Pattern == "PUT /api/v1/rates" {
		return s.billRoute(r, b, scope)
	}
	if strings.HasPrefix(r.URL.Path, "/api/v1/stacks") {
		return s.stackRoute(r, b, scope)
	}
	if r.Pattern == "GET /api/v1/me" {
		return who, 200, nil
	}
	if strings.HasPrefix(r.URL.Path, "/api/v1/users") {
		return s.users(r, b)
	}
	if strings.HasPrefix(r.URL.Path, "/api/v1/subnets") {
		return s.subnets(r, b, scope)
	}
	if strings.HasPrefix(r.URL.Path, "/api/v1/flavors") {
		return s.flavorRoute(r, b, scope)
	}
	denied := errors.New("insufficient permissions")
	bad := errors.New("invalid request")
	ctx := r.Context()
	if r.Pattern == "POST /api/v1/projects" {
		if scope != "" {
			return nil, 403, denied
		}
		var p project
		if !decode(b, &p) {
			return nil, 400, bad
		}
		key, err := s.add(p)
		if err != nil {
			return nil, 409, err
		}
		return map[string]string{"token": key}, 201, nil
	}
	if name := r.PathValue("project"); name != "" {
		if scope != "" {
			return nil, 403, denied
		}
		return s.manage(ctx, name, r.Method == "DELETE")
	}
	v := s.scanFor(ctx)
	if strings.HasPrefix(r.URL.Path, "/api/v1/security-groups") || strings.HasPrefix(r.URL.Path, "/api/v1/floating-ips") {
		return s.networkRoute(r, b, v, scope)
	}
	if strings.HasPrefix(r.URL.Path, "/api/v1/volumes") {
		return s.volumeRoute(r, b, v, scope)
	}
	if r.Pattern == "GET /api/v1/images" {
		return s.imageList(v, scope), 200, nil
	}
	if r.Pattern == "GET /api/v1/overview" {
		return s.summary(v, scope), 200, nil
	}
	if r.Pattern == "POST /api/v1/instances" {
		var c launchRequest
		if !decode(b, &c) {
			return nil, 400, bad
		}
		if scope != "" && scope != c.Project {
			return nil, 403, denied
		}
		d, err := s.launchConfigured(ctx, v, c)
		if err != nil {
			return nil, 409, err
		}
		s.audit(d, "create")
		return d, 201, nil
	}
	id := r.PathValue("id")
	var found *instance
	for _, d := range v.Instances {
		if d.ID == id && (scope == "" || d.Project == scope) {
			if found != nil {
				return nil, 409, errors.New("ambiguous domain ID")
			}
			found = &d
		}
	}
	if found == nil && v.stale(id, scope) {
		return nil, 503, errors.New("host offline, instance status unknown")
	}
	if found == nil || !slug.MatchString(id) {
		return nil, 404, errors.New("instance not found")
	}
	d := *found
	if r.Pattern == "GET /api/v1/instances/{id}/metadata" {
		return map[string]string{"instance-id": d.ID, "local-hostname": d.Name, "project": d.Project, "network": d.Network, "image": d.Image}, 200, nil
	}
	path := "domains/" + id
	action := r.PathValue("action")
	if r.Method == "GET" || r.Method == "HEAD" {
		action = "console"
	} else if r.Method == "DELETE" {
		action = "delete"
	}
	var in any
	switch action {
	case "console":
		if r.Method == "POST" {
			var req struct {
				Text string `json:"text"`
			}
			if !decode(b, &req) || len(req.Text) == 0 || len(req.Text) > 1024 {
				return nil, 400, bad
			}
			in = req
		}
	case "backup":
		if scope != "" {
			return nil, 403, denied
		}
	case "shutdown", "guest-ping", "guest-os", "guest-network", "eject", "enable-recovery", "disable-recovery", "start", "stop", "restart", "resume", "pause", "restore", "discard-snapshot":
	case "associate", "disassociate":
		return s.associate(ctx, d, v, action, b)
	case "migrate":
		var req struct {
			Host string `json:"host"`
		}
		if !decode(b, &req) || req.Host == d.Host || s.sockets[req.Host] == "" {
			return nil, 400, errors.New("invalid migration target")
		}
		if !slices.ContainsFunc(v.Hosts, func(n host) bool { return n.Name == req.Host && s.eligibleCatalog(n) }) {
			return nil, 409, errors.New("incompatible catalog")
		}
		if !v.complete() || d.State != "running" || !x86(d.Image) || v.place(d.machine, req.Host) == "" || slices.ContainsFunc(v.Volumes, func(vol volume) bool { return vol.Attached == d.ID }) {
			return nil, 409, errors.New("require running x86 without a volume and a compatible destination")
		}
		target := s.sockets[req.Host]
		if strings.HasPrefix(s.sockets[d.Host], "peer:") || strings.HasPrefix(target, "peer:") {
			target = "peer:" + req.Host
		}
		in = map[string]string{"target": target}
	case "snapshot":
		if !v.complete() {
			return nil, 409, errors.New("inventory incomplete")
		}
		if !d.Snapshot {
			p := s.project(d.Project)
			if p == nil {
				return nil, 409, bad
			}
			if err := p.allows(v, d.machine, true); err != nil {
				return nil, 409, err
			}
		}
	case "delete":
		if r.Method != "DELETE" {
			return nil, 405, bad
		}
	default:
		return nil, 400, bad
	}
	if action != "delete" {
		path += "/" + action
	}
	var res json.RawMessage
	if action == "migrate" || action == "snapshot" {
		s.invalidate()
		defer s.scanFor(ctx)
	}
	if err := s.remoteCall(ctx, s.agents[d.Host], r.Method, path, in, &res); err != nil {
		return nil, 409, err
	}
	if action == "delete" {
		s.release(id)
	}
	if action != "console" {
		s.audit(d, action)
	}
	return res, 200, nil
}
func (s *server) audit(d instance, action string) {
	s.record(d.Project, d.Name, action)
	if err := s.save(); err != nil {
		log.Printf("save event: %v", err)
	}
}
func (s *server) manage(ctx context.Context, name string, remove bool) (any, int, error) {
	i := slices.IndexFunc(s.db.Projects, func(a account) bool { return a.Project.Name == name })
	if i < 0 {
		return nil, 404, errors.New("project not found")
	}
	old := s.db
	s.db.Projects = slices.Clone(old.Projects)
	out := map[string]string{}
	if remove {
		v := s.scan(ctx)
		if name == "default" || slices.ContainsFunc(s.db.Stacks, func(x stack) bool { return x.Project == name }) || slices.ContainsFunc(s.db.Users, func(p principal) bool { return p.User.Project == name }) || slices.ContainsFunc(s.db.Subnets, func(n subnet) bool { return n.Project == name }) || slices.ContainsFunc(s.db.Addresses, func(a address) bool { return a.Project == name }) || slices.ContainsFunc(s.db.Groups, func(g securityGroup) bool { return g.Project == name }) || !v.complete() || slices.ContainsFunc(v.Volumes, func(v volume) bool { return v.Project == name }) || slices.ContainsFunc(v.Instances, func(d instance) bool { return d.Project == name }) {
			return nil, 409, errors.New("require complete inventory and an empty non-default project")
		}
		s.db.Projects = slices.Delete(s.db.Projects, i, i+1)
		s.db.Archives = slices.Clone(old.Archives)
		for _, row := range old.Bills {
			if row.Project == name {
				s.db.Archives = append(s.db.Archives, archive{time.Now().Unix(), row})
			}
		}
		s.db.Bills = slices.DeleteFunc(slices.Clone(old.Bills), func(x statement) bool { return x.Project == name })
		s.db.Events = slices.DeleteFunc(slices.Clone(old.Events), func(e event) bool { return e.Project == name })
	} else {
		out["token"] = random(32)
		s.db.Projects[i].Hash = sha256.Sum256([]byte(out["token"]))
		s.record(name, name, "rotate")
	}
	if err := s.save(); err != nil {
		s.db = old
		return nil, 500, errors.New("cannot save registry")
	}
	return out, 200, nil
}
