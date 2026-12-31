package router

import (
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"strings"
)

type Rule struct {
	Direction   string `json:"direction"`
	Protocol    string `json:"protocol"`
	Source      string `json:"source"`
	Destination string `json:"destination"`
	Port        int    `json:"port,omitempty"`
}
type Config struct {
	Project string `json:"project"`
	Network string `json:"network"`
	CIDR    string `json:"cidr"`
	Tap     string `json:"tap"`
	Uplink  string `json:"uplink"`
	NAT     bool   `json:"nat"`
	Rules   []Rule `json:"rules"`
}

var iface = regexp.MustCompile("^[a-zA-Z][a-zA-Z0-9_]{0,14}$")
var slug = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9_-]{0,39}$")

func (c Config) Compile() (string, string, error) {
	bad := errors.New("invalid network, interface or policy")
	p, e := netip.ParsePrefix(c.CIDR)
	if e != nil || !p.Addr().IsPrivate() || !p.Addr().Is4() || p.Masked() != p || p.Bits() < 16 || p.Bits() > 29 || !iface.MatchString(c.Tap) || !iface.MatchString(c.Uplink) || c.Tap == c.Uplink || !slug.MatchString(c.Project) || !slug.MatchString(c.Network) || len(c.Rules) > 128 {
		return "", "", bad
	}
	var b strings.Builder
	fmt.Fprintf(&b, "add table ip shoal_%s\ndelete table ip shoal_%s\ntable ip shoal_%s {\n", c.Tap, c.Tap, c.Tap)
	fmt.Fprintf(&b, "chain input { type filter hook input priority -5; iifname \"%s\" drop; }\n", c.Tap)
	fmt.Fprintf(&b, "chain forward { type filter hook forward priority -5;\niifname \"%s\" ip saddr != %s drop\niifname \"%s\" ct state established,related accept\noifname \"%s\" ct state established,related accept\n", c.Tap, c.CIDR, c.Tap, c.Tap)
	for _, r := range c.Rules {
		src, e := netip.ParsePrefix(r.Source)
		dst, f := netip.ParsePrefix(r.Destination)
		if e != nil || f != nil || !src.Addr().Is4() || !dst.Addr().Is4() || src != src.Masked() || dst != dst.Masked() {
			return "", "", bad
		}
		in, out := c.Tap, c.Uplink
		if r.Direction == "ingress" {
			in, out = out, in
		} else if r.Direction != "egress" {
			return "", "", bad
		}
		proto := "ip protocol icmp"
		if r.Protocol == "tcp" || r.Protocol == "udp" {
			if r.Port < 1 || r.Port > 65535 {
				return "", "", bad
			}
			proto = fmt.Sprintf("%s dport %d", r.Protocol, r.Port)
		} else if r.Protocol != "icmp" || r.Port != 0 {
			return "", "", bad
		}
		fmt.Fprintf(&b, "iifname \"%s\" oifname \"%s\" ip saddr %s ip daddr %s %s accept\n", in, out, src, dst, proto)
	}
	fmt.Fprintf(&b, "iifname \"%s\" drop\noifname \"%s\" drop\n}\n", c.Tap, c.Tap)
	if c.NAT {
		fmt.Fprintf(&b, "chain postrouting { type nat hook postrouting priority srcnat; iifname \"%s\" oifname \"%s\" ip saddr %s masquerade; }\n", c.Tap, c.Uplink, c.CIDR)
	}
	b.WriteString("}\n")
	return b.String(), fmt.Sprintf("%s/%d", p.Addr().Next(), p.Bits()), nil
}
