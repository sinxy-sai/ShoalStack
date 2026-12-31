package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// A real Harbor process writes to the volume, both planes are restored into
// empty directories, and a new process reads the original sector.
func TestColdRecovery(t *testing.T) {
	if os.Getenv("SHOAL_RECOVERY_TEST") != "1" {
		t.Skip("run make recovery")
	}
	root, err := os.MkdirTemp("", "shoal-dr-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(root) })
	reef := os.Getenv("REEF")
	hostBin := filepath.Join(reef, "bin", "reefvirtd")
	archive := func(args ...string) {
		b, e := exec.Command(filepath.Join(reef, "bin", "reef-archive"), args...).CombinedOutput()
		if e != nil {
			t.Fatalf("archive %s %v %s", args[0], e, b)
		}
	}
	launch := func(s *server, path string) func() {
		proc := exec.Command(hostBin, "-vm", os.Getenv("MINNOWVM"), "-images", os.Getenv("IMAGES"), "-state", path)
		proc.Stderr = os.Stderr
		if e := proc.Start(); e != nil {
			t.Fatal(e)
		}
		stop := func() {
			if proc.ProcessState == nil {
				proc.Process.Signal(os.Interrupt)
				if e := proc.Wait(); e != nil {
					t.Error(e)
				}
			}
		}
		t.Cleanup(stop)
		s.agents = map[string]agent{"reef": connect("reef", filepath.Join(path, "reef.sock"))}
		for range 120 {
			if s.scan(context.Background()).complete() {
				return stop
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatal("runtime did not start")
		return nil
	}
	original := filepath.Join(root, "old")
	s := testServer(t)
	stop := launch(s, original)
	key, e := s.add(project{"recovery", 2, 512, 128})
	if e != nil {
		t.Fatal(e)
	}
	post := func(path string, body any, code int, out any) {
		res := request(s, key, "POST", path, body)
		check(t, res, code)
		if out != nil {
			if e := json.Unmarshal(res.Body.Bytes(), out); e != nil {
				t.Fatal(e)
			}
		}
	}
	var vol volume
	var d instance
	post("volumes", volume{Name: "records", Project: "recovery", Disk: 2, Host: "reef"}, 201, &vol)
	post("instances", create{"reef", "recovery", "db", "net", "harbor.bin", "t1.small"}, 201, &d)
	prefix := "instances/" + d.ID + "/"
	post(prefix+"stop", nil, 200, nil)
	post("volumes/"+vol.ID+"/attach", map[string]string{"instance": d.ID}, 200, nil)
	post(prefix+"start", nil, 200, nil)
	waitText(t, s, key, "instances/"+d.ID, "Data disk online")
	post(prefix+"console", map[string]string{"text": "+"}, 200, nil)
	waitText(t, s, key, "instances/"+d.ID, "volume=1")
	post(prefix+"stop", nil, 200, nil)
	post(prefix+"snapshot", nil, 200, nil)
	stop()
	file := filepath.Join(root, "registry")
	if err = s.registryCopy("", file); err != nil {
		t.Fatal(err)
	}
	backup := filepath.Join(root, "archive")
	archive("save", original, backup)
	archive("verify", backup)
	restored := filepath.Join(root, "new")
	archive("restore", backup, restored)
	oldControl := s.dir
	s = &server{dir: t.TempDir()}
	if e = s.registryCopy(file, ""); e != nil {
		t.Fatal(e)
	}
	if os.Getenv("SHOAL_TEST_RESTIC") == "1" {
		control, copyPath := testRestic(t, root, oldControl, original)
		s = &server{dir: control}
		restored = copyPath
	}
	if e = s.load(); e != nil {
		t.Fatal(e)
	}
	launch(s, restored)
	v := s.scan(context.Background())
	if len(v.Instances) != 1 || v.Instances[0].ID != d.ID || !v.Instances[0].Snapshot || len(v.Volumes) != 1 || v.Volumes[0].Attached != d.ID {
		t.Fatal("missing restored guest, snapshot or volume")
	}
	post(prefix+"start", nil, 200, nil)
	waitText(t, s, key, "instances/"+d.ID, "Data disk online")
	post(prefix+"console", map[string]string{"text": "?"}, 200, nil)
	waitText(t, s, key, "instances/"+d.ID, "volume=1")
	post(prefix+"stop", nil, 200, nil)
}
