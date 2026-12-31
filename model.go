// ShoalStack is the control plane. Hosts are the source of truth for domains,
// including after a control-plane restart or out-of-band reefctl operation.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"
)

type machine struct {
	ImageDigest string    `json:"imageSHA256,omitempty"`
	FixedIP     string    `json:"fixedIP,omitempty"`
	LAN         *lanSpec  `json:"lan,omitempty"`
	RequireKVM  bool      `json:"requireKVM,omitempty"`
	Seed        *initSpec `json:"seed,omitempty"`
	UEFI        bool      `json:"uefi,omitempty"`
	CPUs        int       `json:"cpus,omitempty"`
	ID          string    `json:"id"`
	Project     string    `json:"project"`
	Name        string    `json:"name"`
	Image       string    `json:"image"`
	Network     string    `json:"network"`
	Memory      int       `json:"memoryMiB"`
	Disk        int       `json:"diskMiB"`
}
type instance struct {
	Ingress     *ingress `json:"ingress,omitempty"`
	AutoRecover bool     `json:"autoRecover,omitempty"`
	Desired     bool     `json:"desiredRunning,omitempty"`
	Accelerator string   `json:"accelerator,omitempty"`
	machine
	Host     string `json:"host"`
	State    string `json:"state"`
	Created  int64  `json:"created"`
	Started  int64  `json:"started,omitempty"`
	Snapshot bool   `json:"snapshot"`
	Error    string `json:"error,omitempty"`
	CPU      uint64 `json:"cpuNs"`
	Tx       uint64 `json:"txBytes"`
	Rx       uint64 `json:"rxBytes"`
}
type host struct {
	CatalogID   string   `json:"catalogSHA256,omitempty"`
	PoolID      string   `json:"poolId,omitempty"`
	Zone        string   `json:"zone,omitempty"`
	KVM         bool     `json:"kvm,omitempty"`
	CPU         int      `json:"vcpus,omitempty"`
	UsedCPU     int      `json:"usedVcpus,omitempty"`
	PortFilter  bool     `json:"portFilter,omitempty"`
	LocalDHCP   bool     `json:"localDHCP,omitempty"`
	DigestCheck bool     `json:"digestCheck,omitempty"`
	Maintenance bool     `json:"maintenance,omitempty"`
	Faults      []string `json:"faults,omitempty"`
	LastSeen    int64    `json:"lastSeen,omitempty"`
	reserved    []instance
	held        []volume
	Fabric      string   `json:"fabric,omitempty"`
	Name        string   `json:"name"`
	Online      bool     `json:"online"`
	Memory      int      `json:"memoryMiB"`
	UsedRAM     int      `json:"usedMiB"`
	Slots       int      `json:"slots"`
	UsedSlots   int      `json:"usedSlots"`
	Storage     int      `json:"storageMiB"`
	UsedDisk    int      `json:"usedDiskMiB"`
	Images      []string `json:"images"`
}
type report struct {
	Volumes []volume `json:"volumes"`
	host
	Domains []instance `json:"domains"`
}
type flavor struct {
	CPUs   int    `json:"cpus"`
	Name   string `json:"name"`
	Memory int    `json:"memoryMiB"`
	Disk   int    `json:"diskMiB"`
}

var flavors = []flavor{{1, "t1.nano", 16, 4}, {1, "t1.small", 64, 16}, {1, "t1.medium", 128, 32}, {1, "t1.large", 256, 64}, {2, "t1.x86", 256, 32}}

type agent struct {
	name string
	http *http.Client
}

// A rejected start is different from a lost reply: a timed-out guest may
// have run and saved data before the control plane regained contact.
type rejected struct{ error }

func connect(name, sock string) agent {
	return agent{name, &http.Client{Timeout: 45 * time.Second, Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{Timeout: 2 * time.Second}).DialContext(ctx, "unix", sock)
		}, IdleConnTimeout: time.Minute,
	}}}
}
func (a agent) call(ctx context.Context, method, path string, input, output any) error {
	var body io.Reader
	if input != nil {
		b, err := json.Marshal(input)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://reef/v1/"+path, body)
	if err != nil {
		return err
	}
	if method == "POST" && (path == "domains" || strings.HasSuffix(path, "/backup") || strings.HasSuffix(path, "/migrate")) {
		client := *a.http
		client.Timeout = 20 * time.Minute
		a.http = &client
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := a.http.Do(req)
	if err != nil {
		return fmt.Errorf("host %s unavailable", a.name)
	}
	defer res.Body.Close()
	dec := json.NewDecoder(io.LimitReader(res.Body, 16<<20))
	if res.StatusCode >= 300 {
		var e struct{ Error string }
		if dec.Decode(&e) == nil && e.Error != "" {
			if res.StatusCode == http.StatusConflict {
				return rejected{errors.New(e.Error)}
			}
			return errors.New(e.Error)
		}
		return fmt.Errorf("host rejected request (%d)", res.StatusCode)
	}
	if err = dec.Decode(output); err != nil {
		return fmt.Errorf("invalid host response: %w", err)
	}
	return nil
}

type inventory struct {
	Volumes   []volume   `json:"volumes"`
	Hosts     []host     `json:"hosts"`
	Instances []instance `json:"instances"`
}

func (s *server) scan(ctx context.Context) inventory {
	ch := make(chan report, len(s.agents))
	for _, a := range s.agents {
		go func() {
			var r report
			ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
			defer cancel()
			if !a.alive(ctx) || a.call(ctx, "GET", "host", nil, &r) != nil {
				r = report{}
			} else {
				r.Online = true
			}
			r.Name = a.name
			ch <- s.observe(r)
		}()
	}
	v := inventory{Volumes: []volume{}, Hosts: []host{}, Instances: []instance{}}
	for range s.agents {
		r := <-ch
		v.Hosts = append(v.Hosts, r.host)
		for _, vol := range r.Volumes {
			vol.Host = r.Name
			v.Volumes = append(v.Volumes, vol)
		}
		for _, d := range r.Domains {
			d.Host = r.Name
			v.Instances = append(v.Instances, d)
		}
	}
	sort.Slice(v.Volumes, func(i, j int) bool { return v.Volumes[i].ID < v.Volumes[j].ID })
	sort.Slice(v.Hosts, func(i, j int) bool { return v.Hosts[i].Name < v.Hosts[j].Name })
	sort.Slice(v.Instances, func(i, j int) bool {
		a, b := v.Instances[i], v.Instances[j]
		if a.Created == b.Created {
			return a.ID < b.ID
		}
		return a.Created > b.Created
	})
	return v
}
func (v inventory) complete() bool {
	for _, h := range v.Hosts {
		if !h.Online || len(h.Faults) > 0 {
			return false
		}
	}
	return len(v.Hosts) > 0
}
func (v inventory) place(m machine, requested string) string {
	// Choose the lowest projected RAM utilization after filtering hard limits.
	var best string
	score := 2.0
	for _, h := range v.Hosts {
		if requested != "" && requested != h.Name {
			continue
		}
		if h.CPU > 0 && h.CPU-h.UsedCPU < m.CPUs || m.RequireKVM && !h.KVM || m.LAN != nil && !h.LocalDHCP || !h.Online || h.Maintenance || len(h.Faults) > 0 || !v.compatible(m, h) || h.Slots <= h.UsedSlots || h.Memory-h.UsedRAM < m.Memory || h.Storage-h.UsedDisk < m.Disk {
			continue
		}
		privateDisk := requested != "" && (strings.HasSuffix(m.Image, ".qcow2") || strings.HasSuffix(m.Image, ".raw")) && slices.ContainsFunc(v.Instances, func(x instance) bool { return x.ID == m.ID && x.ID != "" })
		if !privateDisk && !slices.Contains(h.Images, m.Image) {
			continue
		}
		ratio := float64(h.UsedRAM+m.Memory) / float64(h.Memory)
		if ratio < score {
			score = ratio
			best = h.Name
		}
	}
	return best
}
