// SPDX-License-Identifier: GPL-2.0-or-later

package pack

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestBuildFSCheck(t *testing.T) {
	for _, fs := range []string{"exfat", "ExFAT", "msdos", "ntfs", "smbfs"} {
		err := buildFSCheck("/Volumes/T5/home/X/build", fs, false)
		if err == nil || !strings.Contains(err.Error(), "APFS") || !strings.Contains(err.Error(), BuildFSAllowEnv) {
			t.Errorf("%s: want a refusal naming APFS and %s, got %v", fs, BuildFSAllowEnv, err)
		}
		if err := buildFSCheck("/x", fs, true); err != nil {
			t.Errorf("%s with allow: want nil, got %v", fs, err)
		}
	}
	for _, fs := range []string{"apfs", "hfs", ""} {
		if err := buildFSCheck("/x", fs, false); err != nil {
			t.Errorf("%s: want nil, got %v", fs, err)
		}
	}
}

// The runtime build never compiles AppleDouble "._*" files (exFAT/FAT/SMB metadata) nor tier1_cache/ fragments.
func TestNativeBuildListSourcesSkipsAppleDouble(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("bash script")
	}
	dir := t.TempDir()
	for _, f := range []string{"code_001.c", "._code_001.c", "code_001.s", "._code_001.s", "sub/x.mm", "sub/._x.mm",
		"tier1_cache/frag.c", "a.h", "._a.h", "notes.txt"} {
		p := filepath.Join(dir, f)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	out, err := exec.Command("bash", filepath.Join("..", "..", "tools", "m1_native_build.sh"), "--list-sources", dir).CombinedOutput()
	if err != nil {
		t.Fatalf("list-sources: %v\n%s", err, out)
	}
	got := strings.Fields(string(out))
	want := []string{"code_001.c", "code_001.s", "sub/x.mm"}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("sources = %v, want %v", got, want)
	}
}
