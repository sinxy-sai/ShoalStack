package router

import (
	"strings"
	"testing"
)

func TestPolicy(t *testing.T) {
	c := Config{"p", "app", "10.50.0.0/24", "tap1", "eth0", true, []Rule{{"egress", "tcp", "10.50.0.0/24", "0.0.0.0/0", 443}}}
	rules, gw, e := c.Compile()
	if e != nil || gw != "10.50.0.1/24" || !strings.Contains(rules, "masquerade") || !strings.Contains(rules, "dport 443 accept") || !strings.Contains(rules, "drop") {
		t.Fatal(rules, gw, e)
	}
	c.Rules[0].Source = "any"
	if _, _, e = c.Compile(); e == nil {
		t.Fatal("unvalidated address")
	}
	c.Tap = "tap1;flush"
	if _, _, e = c.Compile(); e == nil {
		t.Fatal("unvalidated interface")
	}
}
