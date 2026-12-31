package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func testRestic(t *testing.T, root, source, original string) (string, string) {
	t.Helper()
	password := filepath.Join(root, "password")
	if e := os.WriteFile(password, []byte(random(32)), 0600); e != nil {
		t.Fatal(e)
	}
	run := func(tool string, args ...string) []byte {
		c := exec.Command(tool, args...)
		tmp := root
		c.Env = []string{"PATH=" + os.Getenv("PATH"), "RESTIC_PASSWORD_FILE=" + password, "RESTIC_REPOSITORY=" + root + "/repo", "SHOAL_CLUSTER=dr", "HOME=" + root, "TMPDIR=" + tmp, "REEF=" + os.Getenv("REEF")}
		b, e := c.CombinedOutput()
		if e != nil {
			t.Fatalf("%s %s: %s %v", tool, args[0], b, e)
		}
		return b
	}
	run("restic", "init")
	const tool = "scripts/cold-backup.sh"
	run(tool, "save", source, original)
	run(tool, "check")
	run(tool, "retention-plan")
	var snapshots []struct{ ID string }
	if b := run("restic", "snapshots", "--json"); json.Unmarshal(b, &snapshots) != nil || len(snapshots) != 1 || len(snapshots[0].ID) != 64 {
		t.Fatal("missing snapshot", string(b))
	}
	dest := filepath.Join(root, "decrypted")
	run(tool, "restore", snapshots[0].ID, dest)
	return filepath.Join(dest, "control"), filepath.Join(dest, "nodes", filepath.Base(original))
}
