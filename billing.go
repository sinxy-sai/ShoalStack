package main

import (
	"errors"
	"log"
	"net/http"
	"slices"
	"time"
)

// Prices use millionths of an operator-selected unit per hour. Preserve
// fractional amounts across samples and price changes without floating point.
type prices struct {
	CPU  int64 `json:"vcpuMicroPerHour"`
	RAM  int64 `json:"ramGiBMicroPerHour"`
	Disk int64 `json:"diskGiBMicroPerHour"`
}
type statement struct {
	Project string `json:"project"`
	Month   string `json:"month"`
	Seconds int64  `json:"coveredSeconds"`
	CPU     int64  `json:"vcpuSeconds"`
	RAM     int64  `json:"memoryMiBSeconds"`
	Disk    int64  `json:"diskMiBSeconds"`
	Cost    int64  `json:"costMicro"`
	Carry   int64  `json:"fraction"`
}

func (s *server) meter(v inventory, at int64) error {
	prev := s.db.SampleAt
	old := s.db.Bills
	s.db.SampleAt = at
	if !v.complete() {
		s.db.SampleAt = 0
	}
	if prev > 0 && at > prev && at-prev <= 45 && v.complete() {
		bills := slices.Clone(old)
		month := time.Unix(at, 0).UTC().Format("2006-01")
		rates := s.db.Rates
		for _, a := range s.db.Projects {
			p := a.Project.Name
			i := slices.IndexFunc(bills, func(x statement) bool { return x.Project == p && x.Month == month })
			if i < 0 {
				i = len(bills)
				bills = append(bills, statement{Project: p, Month: month})
			}
			r := &bills[i]
			seconds := at - prev
			var cpu, mem, disk int64
			for _, d := range v.Instances {
				if d.Project != p {
					continue
				}
				elapsed := min(seconds, max(int64(0), at-d.Created))
				if d.State == "running" || d.State == "paused" {
					run := min(elapsed, max(int64(0), at-d.Started))
					cpu += int64(d.CPUs) * run
					mem += int64(d.Memory) * run
				}
				disk += int64(d.Disk) * elapsed
				if d.Snapshot {
					disk += int64(d.Disk) * elapsed
				}
			}
			for _, vol := range v.Volumes {
				if vol.Project == p {
					disk += int64(vol.Disk) * seconds
				}
			}
			r.Seconds += seconds
			r.CPU += cpu
			r.RAM += mem
			r.Disk += disk
			units := r.Carry + cpu*1024*rates.CPU + mem*rates.RAM + disk*rates.Disk
			r.Cost += units / (3600 * 1024)
			r.Carry = units % (3600 * 1024)
		}
		s.db.Bills = bills
	}
	if e := s.save(); e != nil {
		s.db.Bills = old
		s.db.SampleAt = prev
		return e
	}
	return nil
}
func (s *server) billRoute(r *http.Request, b []byte, scope string) (any, int, error) {
	if r.Method == "PUT" {
		if scope != "" {
			return nil, 403, errors.New("admin required")
		}
		var rate prices
		if !decode(b, &rate) || min(rate.CPU, rate.RAM, rate.Disk) < 0 || max(rate.CPU, rate.RAM, rate.Disk) > 100000000 {
			return nil, 400, errors.New("invalid rate")
		}
		old := s.db.Rates
		s.db.Rates = rate
		if err := s.save(); err != nil {
			s.db.Rates = old
			return nil, 500, err
		}
	}
	rows := slices.DeleteFunc(slices.Clone(s.db.Bills), func(x statement) bool { return scope != "" && x.Project != scope })
	return map[string]any{"rates": s.db.Rates, "statements": rows, "lastSample": s.db.SampleAt}, 200, nil
}
func (s *server) measure(v inventory, at int64) {
	s.sample(v, at)
	if e := s.meter(v, at); e != nil {
		log.Printf("metering: %v", e)
	}
}
