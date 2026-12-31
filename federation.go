package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"
)

type federation struct {
	Endpoint, Issuer, Audience, Client, SecretFile string
	RequireMFA                                     bool
	Grants                                         map[string]map[string]string
	client                                         *http.Client
}
type claimsKey struct{}
type extClaims struct {
	subject string
	expires int64
}

func loadFederation(file string) (*federation, error) {
	b, e := os.ReadFile(file)
	if e != nil {
		return nil, e
	}
	f := new(federation)
	if e = json.Unmarshal(b, f); e != nil {
		return nil, e
	}
	u, e := url.Parse(f.Endpoint)
	if e != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.Fragment != "" || f.Issuer == "" || f.Audience == "" || f.Client == "" || f.SecretFile == "" || len(f.Grants) == 0 {
		return nil, errors.New("invalid federation settings")
	}
	for sub, projects := range f.Grants {
		if sub == "" || len(sub) > 256 || len(projects) == 0 {
			return nil, errors.New("invalid subject")
		}
		for p, role := range projects {
			if !slug.MatchString(p) || !slices.Contains([]string{"viewer", "operator", "compute"}, role) {
				return nil, errors.New("invalid role mapping")
			}
		}
	}
	f.client = &http.Client{Timeout: 4 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return f, nil
}

// Only explicitly prefixed access tokens are sent to the configured
// authorization server. Local and platform administrator keys stay local.
func (f *federation) resolve(ctx context.Context, token string) (extClaims, bool) {
	var none extClaims
	if f == nil || len(token) == 0 || len(token) > 8192 {
		return none, false
	}
	secret, e := os.ReadFile(f.SecretFile)
	if e != nil || strings.TrimSpace(string(secret)) == "" {
		return none, false
	}
	form := url.Values{"token": {token}, "token_type_hint": {"access_token"}}
	req, e := http.NewRequestWithContext(ctx, "POST", f.Endpoint, strings.NewReader(form.Encode()))
	if e != nil {
		return none, false
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetBasicAuth(f.Client, strings.TrimSpace(string(secret)))
	res, e := f.client.Do(req)
	if e != nil {
		return none, false
	}
	defer res.Body.Close()
	var v struct {
		Active   bool
		Iss, Sub string
		Aud      json.RawMessage
		Exp, Nbf int64
		Amr      []string
	}
	now := time.Now().Unix()
	if res.StatusCode != 200 || json.NewDecoder(io.LimitReader(res.Body, 32<<10)).Decode(&v) != nil || !v.Active || v.Exp <= now || v.Nbf > now || v.Iss != f.Issuer || len(f.Grants[v.Sub]) == 0 || f.RequireMFA && !slices.Contains(v.Amr, "mfa") {
		return none, false
	}
	var aud []string
	var one string
	if json.Unmarshal(v.Aud, &aud) != nil && json.Unmarshal(v.Aud, &one) == nil {
		aud = []string{one}
	}
	if !slices.Contains(aud, f.Audience) {
		return none, false
	}
	return extClaims{v.Sub, v.Exp}, true
}
func (s *server) federationMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if token, ext := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer oidc:"); ext {
			c, ok := s.federation.resolve(r.Context(), token)
			if ok {
				r = r.WithContext(context.WithValue(r.Context(), claimsKey{}, c))
			}
		}
		next.ServeHTTP(w, r)
	})
}
func (s *server) requestUser(r *http.Request) (user, bool) {
	c, ok := r.Context().Value(claimsKey{}).(extClaims)
	if !ok {
		return s.identity(r.Header.Get("Authorization"))
	}
	projects := s.federation.Grants[c.subject]
	project := r.Header.Get("X-Shoal-Project")
	if project == "" && len(projects) == 1 {
		for p := range projects {
			project = p
		}
	}
	if c.expires <= time.Now().Unix() || projects[project] == "" || s.project(project) == nil {
		return user{}, false
	}
	return user{Name: "oidc/" + c.subject, Project: project, Role: projects[project], Expires: c.expires}, true
}
func ownerID(who user, auth string) [32]byte {
	if strings.HasPrefix(who.Name, "oidc/") {
		return sha256.Sum256([]byte(who.Project + "\x00" + who.Name))
	}
	return sha256.Sum256([]byte(auth))
}
