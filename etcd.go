package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type kv map[string]any
type store struct {
	epoch                       string
	urls                        []string
	current                     atomic.Uint32
	staging                     sync.Mutex
	client                      *http.Client
	lease, owner, leader, state string
}

func encoded(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
func openStore(addr, ns string) (*store, error) {
	addrs := strings.Split(addr, ",")
	if len(addrs) > 5 {
		return nil, errors.New("too many endpoints")
	}
	var primary *store
	for _, endpoint := range addrs {
		peer, e := singleStore(endpoint, ns)
		if e != nil {
			return nil, e
		}
		if primary == nil {
			primary = peer
			continue
		}
		if strings.HasPrefix(addrs[0], "https:") != strings.HasPrefix(endpoint, "https:") {
			return nil, errors.New("mixed etcd transports")
		}
		primary.urls = append(primary.urls, endpoint)
	}
	return primary, nil
}
func singleStore(addr, ns string) (*store, error) {
	u, e := url.Parse(addr)
	if e != nil || u.User != nil || u.Host == "" || !slug.MatchString(ns) || u.RawQuery != "" || u.Fragment != "" || u.Path != "" {
		return nil, errors.New("invalid etcd endpoint or namespace")
	}
	tr := &http.Transport{}
	if u.Scheme == "https" {
		cert, e := tls.LoadX509KeyPair(os.Getenv("SHOAL_ETCD_CERT"), os.Getenv("SHOAL_ETCD_KEY"))
		if e != nil {
			return nil, e
		}
		pem, e := os.ReadFile(os.Getenv("SHOAL_ETCD_CA"))
		if e != nil {
			return nil, e
		}
		roots := x509.NewCertPool()
		if !roots.AppendCertsFromPEM(pem) {
			return nil, errors.New("invalid etcd CA")
		}
		tr.TLSClientConfig = &tls.Config{Certificates: []tls.Certificate{cert}, RootCAs: roots, MinVersion: tls.VersionTLS12}
	} else if u.Scheme != "http" || u.Hostname() != "127.0.0.1" && u.Hostname() != "::1" {
		return nil, errors.New("remote etcd requires HTTPS")
	}
	prefix := "/shoal/" + ns + "/"
	return &store{urls: []string{addr}, owner: encoded(random(32)), leader: encoded(prefix + "leader"), state: encoded(prefix + "state"), client: &http.Client{Transport: tr, Timeout: 3 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}
func (k *store) post(ctx context.Context, path string, in, out any) error {
	b, e := json.Marshal(in)
	if e != nil {
		return e
	}
	start := int(k.current.Load())
	for offset := range k.urls {
		idx := (start + offset) % len(k.urls)
		e = k.send(ctx, k.urls[idx], path, b, out)
		if e == nil {
			k.current.Store(uint32(idx))
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		k.current.CompareAndSwap(uint32(start), uint32((idx+1)%len(k.urls)))
		var op *net.OpError
		// A sent mutation can succeed even if its reply was lost.
		if path != "kv/range" && path != "lease/keepalive" && (!errors.As(e, &op) || op.Op != "dial") {
			break
		}
	}
	return e
}
func (k *store) send(ctx context.Context, addr, path string, b []byte, out any) error {
	req, e := http.NewRequestWithContext(ctx, "POST", addr+"/v3/"+path, bytes.NewReader(b))
	if e != nil {
		return e
	}
	req.Header.Set("Content-Type", "application/json")
	res, e := k.client.Do(req)
	if e != nil {
		return e
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return errors.New("etcd request failed: " + res.Status)
	}
	return json.NewDecoder(io.LimitReader(res.Body, 3<<20)).Decode(out)
}
func (k *store) acquire(ctx context.Context, wait bool) error {
	for {
		var lease struct{ ID string }
		if e := k.post(ctx, "lease/grant", kv{"TTL": "15"}, &lease); e != nil {
			return e
		}
		if lease.ID == "" {
			return errors.New("missing lease")
		}
		k.lease = lease.ID
		var r struct {
			Succeeded bool
			Header    struct{ Revision string }
		}
		e := k.post(ctx, "kv/txn", kv{"compare": []kv{{"target": "VERSION", "key": k.leader, "version": "0"}}, "success": []kv{{"request_put": kv{"key": k.leader, "value": k.owner, "lease": k.lease}}}}, &r)
		if e != nil {
			return e
		}
		if r.Succeeded {
			k.epoch = r.Header.Revision
			return nil
		}
		k.close()
		if !wait {
			return errors.New("another controller owns namespace")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
}
func (k *store) close() {
	k.post(context.Background(), "lease/revoke", kv{"ID": k.lease}, &kv{})
}
func (k *store) renew(ctx context.Context) error {
	var response struct{ Result struct{ TTL, ID string } }
	if e := k.post(ctx, "lease/keepalive", kv{"ID": k.lease}, &response); e != nil {
		return e
	}
	if response.Result.ID != k.lease || response.Result.TTL == "" || response.Result.TTL == "0" {
		return errors.New("lost lease")
	}
	return nil
}
func (k *store) maintain(ctx context.Context, stop context.CancelFunc) {
	t := time.NewTicker(4 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if k.renew(ctx) != nil {
				stop()
				return
			}
		}
	}
}
func (k *store) readKey(key string) ([]byte, error) {
	var r struct{ KVs []struct{ Value string } }
	if e := k.post(context.Background(), "kv/range", kv{"key": key}, &r); e != nil {
		return nil, e
	}
	if len(r.KVs) == 0 {
		return nil, os.ErrNotExist
	}
	return base64.StdEncoding.DecodeString(r.KVs[0].Value)
}

// A delayed controller cannot overwrite newer state after lease expiry.
func (k *store) put(key string, data []byte) error {
	ops := []kv{}
	if data != nil {
		ops = append(ops, kv{"request_put": kv{"key": key, "value": encoded(string(data))}})
	}
	var reply struct{ Succeeded bool }
	e := k.post(context.Background(), "kv/txn", kv{"compare": []kv{{"key": k.leader, "target": "VALUE", "value": k.owner}}, "success": ops}, &reply)
	if e != nil {
		return e
	}
	if !reply.Succeeded {
		return errors.New("stale controller lease")
	}
	return nil
}
func (s *server) gate(next http.Handler) http.Handler {
	if s.store == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") && s.store.transaction(nil) != nil {
			http.Error(w, "controller unavailable", 503)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// A lease ID is opaque, but the transaction creating the leader key has
// a monotonically increasing revision within one etcd cluster.
type epochTransport struct {
	base  http.RoundTripper
	store *store
}

func (e epochTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Method != "GET" && r.Method != "HEAD" && e.store.transaction(nil) != nil {
		return nil, errors.New("inactive controller")
	}
	req := r.Clone(r.Context())
	req.Header.Set("X-Shoal-Epoch", e.store.epoch)
	return e.base.RoundTrip(req)
}
func (s *server) fenceAgents() error {
	if s.store == nil || s.store.epoch == "" || s.store.epoch == "0" {
		return errors.New("-fence requires an acquired etcd revision")
	}
	for _, a := range s.agents {
		a.http.Transport = epochTransport{a.http.Transport, s.store}
	}
	return nil
}
