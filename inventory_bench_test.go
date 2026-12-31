package main

import (
	"encoding/json"
	"fmt"
	"testing"
)

// A repeatable CPU/allocation baseline for a scoped API response.
// It excludes RPCs, so do not use these numbers as API latency.
func BenchmarkInventory(b *testing.B) {
	for _, count := range []int{100, 1000, 10000} {
		b.Run(fmt.Sprintf("%d", count), func(b *testing.B) {
			s := &server{}
			v := inventory{}
			for i := range 50 {
				v.Hosts = append(v.Hosts, host{Name: fmt.Sprintf("host-%d", i), Online: true, Images: []string{"linux.raw"}})
			}
			for i := range count {
				v.Instances = append(v.Instances, instance{machine: machine{ID: fmt.Sprintf("vm%d", i), Project: fmt.Sprintf("team%d", i%10), Image: "linux.raw", Memory: 512, Disk: 128}, Host: v.Hosts[i%len(v.Hosts)].Name, State: "running"})
			}
			b.ResetTimer()
			for range b.N {
				o := s.summary(v, "team0")
				if len(o.Instances) != count/10 {
					b.Fatal("scope mismatch")
				}
				if _, err := json.Marshal(o); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
