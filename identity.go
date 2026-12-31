package main

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

var slug = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,39}$`)

type project struct {
	Name    string `json:"name"`
	Limit   int    `json:"limit"`
	Memory  int    `json:"memoryMiB"`
	Storage int    `json:"storageMiB"`
}
type account struct {
	Project project
	Hash    [32]byte
}
type event struct {
	Project string `json:"project"`
	Name    string `json:"name"`
	Action  string `json:"action"`
	At      int64  `json:"at"`
}
type registry struct {
	SampleInvalid bool
	Tariffs       []tariff
	Archives      []archive
	Tasks         []taskRecord
	SampleAt      int64
	Bills         []statement
	Rates         prices
	Stacks        []stack
	Users         []principal
	Subnets       []subnet
	Leases        []lease
	Flavors       []flavor
	Groups        []securityGroup
	Addresses     []address
	Projects      []account
	Events        []event
}

func random(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}
func writeFile(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".tmp-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	closed := f.Close()
	if err != nil {
		return err
	}
	if closed != nil {
		return closed
	}
	return os.Rename(f.Name(), path)
}
func (s *server) load() error {
	f := filepath.Join(s.dir, "admin.token")
	key, err := os.ReadFile(f)
	if errors.Is(err, os.ErrNotExist) && s.store == nil {
		key = []byte(random(32) + "\n")
		err = writeFile(f, key)
	}
	if err != nil {
		return err
	}
	s.admin = strings.TrimSpace(string(key))
	if len(s.admin) < 32 {
		return errors.New("invalid admin token file")
	}
	var data []byte
	if s.store != nil {
		data, err = s.store.read()
	} else {
		data, err = os.ReadFile(filepath.Join(s.dir, "state.json"))
	}
	if errors.Is(err, os.ErrNotExist) {
		s.db.Projects = []account{{Project: project{"default", 8, 512, 1024}}}
		return s.save()
	}
	if err != nil {
		return err
	}
	return json.Unmarshal(data, &s.db)
}
func (s *server) save() error {
	b, err := json.MarshalIndent(s.db, "", "  ")
	if err != nil {
		return err
	}
	if s.store != nil {
		return s.store.transaction(b)
	}
	return writeFile(filepath.Join(s.dir, "state.json"), b)
}
func (s *server) authenticate(header string) (string, bool) {
	token, ok := strings.CutPrefix(header, "Bearer ")
	if !ok || token == "" {
		return "", false
	}
	if subtle.ConstantTimeCompare([]byte(token), []byte(s.admin)) == 1 {
		return "", true
	}
	hash := sha256.Sum256([]byte(token))
	for _, p := range s.db.Projects {
		if subtle.ConstantTimeCompare(hash[:], p.Hash[:]) == 1 {
			return p.Project.Name, true
		}
	}
	return "", false
}
func (s *server) record(project, name, action string) {
	s.db.Events = append([]event{{project, name, action, time.Now().Unix()}}, s.db.Events...)
	if len(s.db.Events) > 200 {
		s.db.Events = s.db.Events[:200]
	}
}
func (s *server) add(p project) (string, error) {
	if !slug.MatchString(p.Name) || p.Limit < 1 || p.Limit > 1024 || p.Memory < 16 || p.Memory > 524288 || p.Storage < 4 || p.Storage > 2097152 {
		return "", errors.New("invalid project name or quotas")
	}
	for _, a := range s.db.Projects {
		if strings.EqualFold(a.Project.Name, p.Name) {
			return "", errors.New("project already exists")
		}
	}
	token := random(32)
	prev := s.db
	s.db.Projects = append(s.db.Projects, account{p, sha256.Sum256([]byte(token))})
	s.record(p.Name, p.Name, "project")
	if err := s.save(); err != nil {
		s.db = prev
		return "", err
	}
	return token, nil
}
func (p project) allows(v inventory, m machine, extraDiskOnly bool) error {
	count, mem, disk := 1, m.Memory, m.Disk
	if extraDiskOnly {
		count = 0
		mem = 0
	}
	for _, d := range v.Instances {
		if d.Project != p.Name {
			continue
		}
		if !extraDiskOnly && strings.EqualFold(d.Name, m.Name) {
			return errors.New("instance name already in use")
		}
		count++
		mem += d.Memory
		disk += d.Disk
		if d.Snapshot {
			disk += d.Disk
		}
	}
	for _, vol := range v.Volumes {
		if vol.Project == p.Name {
			disk += vol.Disk
		}
	}
	if count > p.Limit || mem > p.Memory || disk > p.Storage {
		return errors.New("project quota exceeded")
	}
	return nil
}
