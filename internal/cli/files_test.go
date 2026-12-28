package cli

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCreateReport_ReplacesASymlinkWithoutFollowingIt(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "victim.txt")
	if err := os.WriteFile(target, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "scan-1.json")
	if err := os.Symlink(target, link); err != nil {
		t.Skip("symlinks unavailable:", err)
	}

	if err := writePrivateFile(link, []byte("report")); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(target); string(got) != "keep" {
		t.Errorf("symlink target = %q, want it untouched", got)
	}
	info, err := os.Lstat(link)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 {
		t.Errorf("report = %v, %v, want a regular 0600 file", info, err)
	}
}

func TestCreateReport_DropsLooserPermissionsOfAPlantedFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "plan-1.json")
	if err := os.WriteFile(path, []byte("planted"), 0o666); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o666); err != nil {
		t.Fatal(err)
	}
	if err := writePrivateFile(path, []byte("plan")); err != nil {
		t.Fatal(err)
	}
	info, _ := os.Stat(path)
	if got, _ := os.ReadFile(path); string(got) != "plan" || info.Mode().Perm() != 0o600 {
		t.Errorf("file = %q mode %v, want the plan with 0600", got, info.Mode().Perm())
	}
}

func TestFindLatestPlanInDir_SkipsSymlinks(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "plan-20260101-000000.json")
	if err := os.WriteFile(real, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	elsewhere := filepath.Join(t.TempDir(), "evil.json")
	if err := os.WriteFile(elsewhere, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(time.Hour)
	if err := os.Chtimes(elsewhere, future, future); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, filepath.Join(dir, "plan-zzz.json")); err != nil {
		t.Skip("symlinks unavailable:", err)
	}

	got, err := FindLatestPlanInDir(dir)
	if err != nil || got != real {
		t.Errorf("FindLatestPlanInDir() = %q, %v, want %q", got, err, real)
	}
}

func TestRunInit_RefusesADanglingSymlink(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	if err := os.Symlink(filepath.Join(dir, "elsewhere.yaml"), "tagctl.yaml"); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	run := execute(t, "init")
	if run.err == nil {
		t.Fatalf("init over a dangling symlink succeeded:\n%s%s", run.stdout, run.stderr)
	}
	if _, err := os.Stat(filepath.Join(dir, "elsewhere.yaml")); err == nil {
		t.Error("init wrote through the symlink")
	}
}
