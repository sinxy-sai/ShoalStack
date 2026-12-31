package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

const partSize = 384 << 10
const maxState = 32 << 20
const signature = "SHOAL2\n"

type pointer struct {
	Size   int
	Bank   int
	SHA256 string
}

func checksum(b []byte) string { sum := sha256.Sum256(b); return hex.EncodeToString(sum[:]) }
func manifest(data []byte) (pointer, error) {
	var p pointer
	if !bytes.HasPrefix(data, []byte(signature)) {
		return p, nil
	}
	if json.Unmarshal(data[len(signature):], &p) != nil || p.Size <= 0 || p.Size > maxState || p.Bank < 0 || p.Bank > 1 || len(p.SHA256) != 64 {
		return p, errors.New("invalid state manifest")
	}
	return p, nil
}
func (k *store) partKey(bank, i int) string {
	raw, _ := base64.StdEncoding.DecodeString(k.state)
	return encoded(fmt.Sprintf("%s/v2/%d/%04d", raw, bank, i))
}
func (k *store) read() ([]byte, error) {
	data, e := k.readKey(k.state)
	if e != nil {
		return nil, e
	}
	p, e := manifest(data)
	if e != nil || p.Size == 0 {
		return data, e
	}
	state := make([]byte, 0, p.Size)
	for i := 0; len(state) < p.Size; i++ {
		b, e := k.readKey(k.partKey(p.Bank, i))
		// Do not propagate ErrNotExist. An incomplete cluster is not a new one.
		if e != nil || len(b) != min(partSize, p.Size-len(state)) {
			return nil, errors.New("missing or incomplete state part")
		}
		state = append(state, b...)
	}
	if checksum(state) != p.SHA256 {
		return nil, errors.New("state checksum mismatch")
	}
	return state, nil
}

// Only the leader can stage or publish. Failed writes leave the previous
// manifest visible. Re-read the bank after an ambiguous acknowledgement.
func (k *store) transaction(data []byte) error {
	if len(data) <= partSize {
		return k.put(k.state, data)
	}
	if len(data) > maxState {
		return errors.New("state exceeds 32 MiB")
	}
	k.staging.Lock()
	defer k.staging.Unlock()
	prior, e := k.readKey(k.state)
	if e != nil && !os.IsNotExist(e) {
		return e
	}
	p, e := manifest(prior)
	if e != nil {
		return e
	}
	p = pointer{len(data), 1 - p.Bank, checksum(data)}
	for i, start := 0, 0; start < len(data); i, start = i+1, start+partSize {
		if e = k.put(k.partKey(p.Bank, i), data[start:min(start+partSize, len(data))]); e != nil {
			return e
		}
	}
	b, _ := json.Marshal(p)
	return k.put(k.state, append([]byte(signature), b...))
}

type registryBackup struct {
	Version int
	SHA256  string
	State   []byte
}

func verifyRegistry(data []byte) error {
	if len(data) == 0 || len(data) > maxState {
		return errors.New("invalid state size")
	}
	var db registry
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if !json.Valid(data) || dec.Decode(&db) != nil || len(db.Projects) == 0 {
		return errors.New("invalid or unsupported registry")
	}
	projects := map[string]bool{}
	for _, a := range db.Projects {
		name := a.Project.Name
		if !slug.MatchString(name) || projects[name] {
			return errors.New("invalid project")
		}
		projects[name] = true
	}
	if !projects["default"] {
		return errors.New("missing default project")
	}
	return nil
}
func publishNew(path string, data []byte) error {
	f, e := os.CreateTemp(filepath.Dir(path), ".registry-*")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	if _, e = f.Write(data); e == nil {
		e = f.Sync()
	}
	closed := f.Close()
	if e != nil {
		return e
	}
	if closed != nil {
		return closed
	}
	return os.Link(f.Name(), path)
}
func (s *server) registryCopy(from, to string) error {
	local := filepath.Join(s.dir, "state.json")
	read := func() ([]byte, error) {
		if s.store != nil {
			return s.store.read()
		}
		return os.ReadFile(local)
	}
	if to != "" {
		if from != "" {
			return errors.New("select import or export")
		}
		b, e := read()
		if e != nil {
			return e
		}
		if e = verifyRegistry(b); e != nil {
			return e
		}
		data, e := json.Marshal(registryBackup{1, checksum(b), b})
		if e != nil {
			return e
		}
		return publishNew(to, data)
	}
	data, e := os.ReadFile(from)
	if e != nil {
		return e
	}
	var backup registryBackup
	if json.Unmarshal(data, &backup) != nil || backup.Version != 1 || checksum(backup.State) != backup.SHA256 {
		return errors.New("invalid registry backup")
	}
	if e = verifyRegistry(backup.State); e != nil {
		return e
	}
	if _, e = read(); !os.IsNotExist(e) {
		return errors.New("destination registry must be empty and readable")
	}
	if s.store != nil {
		return s.store.transaction(backup.State)
	}
	return publishNew(local, backup.State)
}
