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
type tariff struct {
	At     int64  `json:"effectiveAt"`
	Before prices `json:"previous"`
	After  prices `json:"rates"`
}
type archive struct {
	At   int64     `json:"archivedAt"`
	Bill statement `json:"bill"`
}
type statement struct {
	Gaps    int64  `json:"unmeteredSeconds"`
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
	invalid := s.db.SampleInvalid
	if at <= prev {
		return nil
	}
	s.db.SampleAt = at
	s.db.SampleInvalid = !v.complete()
	start := prev
	if prev > 0 {
		bills := slices.Clone(old)
		for start < at {
			boundary := time.Unix(start, 0).UTC()
			end := min(at, time.Date(boundary.Year(), boundary.Month()+1, 1, 0, 0, 0, 0, time.UTC).Unix())
			month := boundary.Format("2006-01")
			rates := s.db.Rates
			for _, r := range s.db.Tariffs {
				if r.At > start && r.At <= at {
					end = min(end, r.At)
					rates = r.Before
					break
				}
			}
			for _, a := range s.db.Projects {
				p := a.Project.Name
				i := slices.IndexFunc(bills, func(x statement) bool { return x.Project == p && x.Month == month })
				if i < 0 {
					i = len(bills)
					bills = append(bills, statement{Project: p, Month: month})
				}
				r := &bills[i]
				seconds := end - start
				if invalid || s.db.SampleInvalid || at-prev > 45 {
					r.Gaps += seconds
					continue
				}
				var cpu, mem, disk int64
				for _, d := range v.Instances {
					if d.Project != p {
						continue
					}
					elapsed := min(seconds, max(int64(0), end-d.Created))
					if d.State == "running" || d.State == "paused" {
						run := min(elapsed, max(int64(0), end-d.Started))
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
			start = end
		}
		s.db.Bills = bills
	}
	if e := s.save(); e != nil {
		s.db.Bills = old
		s.db.SampleAt = prev
		s.db.SampleInvalid = invalid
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
		history := s.db.Tariffs
		s.db.Tariffs = append(slices.Clone(history), tariff{time.Now().Unix(), old, rate})
		s.db.Rates = rate
		if err := s.save(); err != nil {
			s.db.Rates = old
			s.db.Tariffs = history
			return nil, 500, err
		}
	}
	rows := slices.DeleteFunc(slices.Clone(s.db.Bills), func(x statement) bool { return scope != "" && x.Project != scope })
	response := map[string]any{"rates": s.db.Rates, "statements": rows, "lastSample": s.db.SampleAt, "tariffs": slices.Clone(s.db.Tariffs)}
	if scope == "" {
		response["archives"] = slices.Clone(s.db.Archives)
	}
	return response, 200, nil
}
func (s *server) measure(v inventory, at int64) {
	s.sample(v, at)
	if e := s.meter(v, at); e != nil {
		log.Printf("metering: %v", e)
	}
}
