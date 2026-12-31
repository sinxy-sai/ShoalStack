package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestRoles(t *testing.T) {
	s := testServer(t)
	for _, role := range []string{"viewer", "compute", "operator"} {
		w := request(s, s.admin, "POST", "users", user{role, "default", role, 0})
		check(t, w, 201)
		var cred struct{ Token string }
		json.Unmarshal(w.Body.Bytes(), &cred)
		token := cred.Token
		check(t, request(s, token, "GET", "overview", nil), 200)
		check(t, request(s, token, "GET", "users", nil), 403)
		check(t, request(s, token, "POST", "instances", create{Project: "other"}), 403)
		if role != "operator" {
			check(t, request(s, token, "POST", "instances/vm/console", nil), 403)
			check(t, request(s, token, "DELETE", "instances/vm", nil), 403)
		}
		if role == "viewer" {
			check(t, request(s, token, "POST", "instances/vm/start", nil), 403)
		}
		body := request(s, s.admin, "GET", "users", nil).Body.String()
		if strings.Contains(body, "Hash") || strings.Contains(body, token) {
			t.Fatal("credential leak")
		}
		check(t, request(s, s.admin, "DELETE", "users/"+role, nil), 200)
		check(t, request(s, token, "GET", "overview", nil), 401)
	}
	check(t, request(s, s.admin, "POST", "users", user{"bad", "default", "admin", 0}), 400)
}
