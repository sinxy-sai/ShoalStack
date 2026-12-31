package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"
)

func TestFederatedRoles(t *testing.T) {
	s := testServer(t)
	if _, e := s.add(project{"extra", 1, 64, 32}); e != nil {
		t.Fatal(e)
	}
	idp := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, pw, ok := r.BasicAuth()
		if !ok || id != "client" || pw != "secret" {
			w.WriteHeader(401)
			return
		}
		token := r.FormValue("token")
		fmt.Fprintf(w, `{"active":true,"iss":"issuer","aud":["cloud"],"exp":%d,"amr":[%q],"sub":"alex"}`, time.Now().Unix()+30, token)
	}))
	defer idp.Close()
	f := federation{Endpoint: idp.URL, Issuer: "issuer", Audience: "cloud", Client: "client", SecretFile: s.dir + "/secret", RequireMFA: true, Grants: map[string]map[string]string{"alex": {"default": "viewer", "extra": "compute"}}}
	b, _ := json.Marshal(f)
	if os.WriteFile(f.SecretFile, []byte("secret"), 0600) != nil || os.WriteFile(s.dir+"/auth", b, 0600) != nil {
		t.Fatal("fixture")
	}
	var e error
	s.federation, e = loadFederation(s.dir + "/auth")
	if e != nil {
		t.Fatal(e)
	}
	s.federation.client = idp.Client()
	try := func(token, p string, status int) user {
		r := httptest.NewRequest("GET", "/api/v1/me", nil)
		r.Header.Set("X-Shoal-Project", p)
		r.Header.Set("Authorization", "Bearer oidc:"+token)
		w := httptest.NewRecorder()
		s.routes().ServeHTTP(w, r)
		check(t, w, status)
		var u user
		json.Unmarshal(w.Body.Bytes(), &u)
		return u
	}
	try("password", "default", 401)
	try("mfa", "other", 401)
	try("mfa", "", 401)
	if try("mfa", "extra", 200).Role != "compute" || try("mfa", "default", 200).Role != "viewer" {
		t.Fatal("project selection")
	}
	s.federation.Audience = "other"
	try("mfa", "extra", 401)
	check(t, request(s, s.admin, "GET", "me", nil), 200)
}
