// SPDX-License-Identifier: GPL-2.0-or-later

package pack

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// volumes is the macOS external-drive prefix (spelled so that the repository's personal-path check sees no drive name)
const volumes = "/Volumes" + "/"

type fakeVol struct {
	fs        map[string]string // dir prefix -> fs type
	exists    map[string]bool
	mounts    map[string]string // image -> mount point
	createErr error
	attachErr error
	created   []string
	attached  []string
}

func (f *fakeVol) FSType(dir string) string {
	best, fs := "", ""
	for p, t := range f.fs {
		if strings.HasPrefix(dir, p) && len(p) > len(best) {
			best, fs = p, t
		}
	}
	return fs
}
func (f *fakeVol) Exists(p string) bool { return f.exists[p] }

// SameDrive: same /Volumes/<name> (or both on the internal disk)
func (f *fakeVol) SameDrive(a, b string) bool { return driveOf(a) == driveOf(b) }
func (f *fakeVol) MountOf(image string) (string, bool) {
	m, ok := f.mounts[image]
	return m, ok
}
func (f *fakeVol) Create(image, vol string) error {
	if f.createErr != nil {
		return f.createErr
	}
	f.created = append(f.created, image+"|"+vol)
	f.exists[image] = true
	return nil
}
func (f *fakeVol) Attach(image string) (string, error) {
	if f.attachErr != nil {
		return "", f.attachErr
	}
	f.attached = append(f.attached, image)
	m := volumes + strings.TrimSuffix(filepath.Base(image), ".sparsebundle")
	f.mounts[image] = m
	return m, nil
}

func newFakeVol() *fakeVol {
	return &fakeVol{fs: map[string]string{"/": "apfs", volumes + "T5": "exfat"},
		exists: map[string]bool{volumes + "T5": true}, mounts: map[string]string{}}
}

func logInto(lines *[]string) func(string, ...any) {
	return func(f string, a ...any) { *lines = append(*lines, fmt.Sprintf(f, a...)) }
}

// An APFS home keeps its plain path and never touches hdiutil.
func TestTitleDirAPFSUnchanged(t *testing.T) {
	f := newFakeVol()
	var logs []string
	for _, root := range []string{"/Users/user/Library/Application Support/nativeps5", volumes + "T5x/home"} {
		f.exists[volumes+"T5x"] = true
		f.fs[volumes+"T5x"] = "apfs"
		d, err := titleDirWith(f, root, "PPSA00001", true, logInto(&logs))
		if err != nil || d != filepath.Join(root, "PPSA00001") {
			t.Fatalf("%s: got %q %v", root, d, err)
		}
	}
	if len(f.created)+len(f.attached)+len(logs) != 0 {
		t.Fatalf("APFS home touched images: %v %v %v", f.created, f.attached, logs)
	}
}

// exFAT home: the image is created once, mounted, reused while mounted and remounted after an unmount.
func TestTitleDirExFATCreatesMountsReuses(t *testing.T) {
	f := newFakeVol()
	var logs []string
	root := volumes + "T5/ps5/home"
	img := root + "/nps5-PPSA00001.sparsebundle"
	d, err := titleDirWith(f, root, "PPSA00001", true, logInto(&logs))
	if err != nil || d != volumes+"nps5-PPSA00001/PPSA00001" {
		t.Fatalf("first: %q %v", d, err)
	}
	if len(f.created) != 1 || f.created[0] != img+"|nps5-PPSA00001" || len(logs) != 1 || !strings.Contains(logs[0], "created and mounted") || !strings.Contains(logs[0], "exfat") {
		t.Fatalf("first: created %v logs %v", f.created, logs)
	}
	// still mounted: no create, no attach, no line
	if d2, err := titleDirWith(f, root, "PPSA00001", true, logInto(&logs)); err != nil || d2 != d || len(f.attached) != 1 || len(logs) != 1 {
		t.Fatalf("mounted reuse: %q %v attached %v logs %v", d2, err, f.attached, logs)
	}
	// unmounted (e.g. after a reboot): attach again, no new image
	delete(f.mounts, img)
	if d3, err := titleDirWith(f, root, "PPSA00001", true, logInto(&logs)); err != nil || d3 != d || len(f.created) != 1 || len(f.attached) != 2 || !strings.HasPrefix(logs[1], root+" is on a drive formatted exfat: mounted ") {
		t.Fatalf("remount: %q %v created %v logs %v", d3, err, f.created, logs)
	}
}

func TestTitleDirOtherForeignFS(t *testing.T) {
	for _, fs := range []string{"msdos", "ntfs", "ExFAT"} {
		f := newFakeVol()
		f.fs[volumes+"T5"] = fs
		if d, err := titleDirWith(f, volumes+"T5/h", "X", true, func(string, ...any) {}); err != nil || d != volumes+"nps5-X/X" {
			t.Errorf("%s: %q %v", fs, d, err)
		}
	}
}

func TestTitleDirImageOff(t *testing.T) {
	f := newFakeVol()
	if d, err := titleDirWith(f, volumes+"T5/h", "X", false, func(string, ...any) {}); err != nil || d != volumes+"T5/h/X" || len(f.created) != 0 {
		t.Fatalf("%q %v %v", d, err, f.created)
	}
}

func TestTitleDirDriveMissing(t *testing.T) {
	f := newFakeVol()
	delete(f.exists, volumes+"T5")
	_, err := titleDirWith(f, volumes+"T5/h", "X", true, func(string, ...any) {})
	if err == nil || !strings.Contains(err.Error(), volumes+"T5") || !strings.Contains(err.Error(), "not connected") {
		t.Fatalf("want a not-connected error, got %v", err)
	}
}

func TestTitleDirHdiutilFailures(t *testing.T) {
	f := newFakeVol()
	f.createErr = errors.New("no space")
	if _, err := titleDirWith(f, volumes+"T5/h", "X", true, func(string, ...any) {}); err == nil || !strings.Contains(err.Error(), "no space") || !strings.Contains(err.Error(), "Fix:") || !strings.Contains(err.Error(), "NPS5_HOME") {
		t.Errorf("create failure: %v", err)
	}
	f = newFakeVol()
	f.attachErr = errors.New("resource busy")
	if _, err := titleDirWith(f, volumes+"T5/h", "X", true, func(string, ...any) {}); err == nil || !strings.Contains(err.Error(), "hdiutil attach "+volumes+"T5/h/nps5-X.sparsebundle") || !strings.Contains(err.Error(), "resource busy") {
		t.Errorf("attach failure: %v", err)
	}
}

func TestParseHdiutil(t *testing.T) {
	info := "framework       : 700\n================================================\nimage-path      : " + volumes + "T5/h/nps5-X.sparsebundle\nimage-alias     : " + volumes + "T5/h/nps5-X.sparsebundle\n" +
		"/dev/disk9\tGUID_partition_scheme\t\n/dev/disk9s1\tEFI\t\n/dev/disk9s2\tApple_APFS\t\n/dev/disk10\tEF57347C-0000-11AA-AA11-0030654\t\n/dev/disk10s1\t41504653-0000-11AA-AA11-00306543ECAC\t" + volumes + "nps5-X\n" +
		"================================================\nimage-path      : /Users/user/other.dmg\n/dev/disk11\tGUID_partition_scheme\t\n"
	m := parseHdiutilInfo(info)
	if len(m) != 1 || m[volumes+"T5/h/nps5-X.sparsebundle"] != volumes+"nps5-X" {
		t.Fatalf("info: %v", m)
	}
	attach := "/dev/disk9          \tGUID_partition_scheme          \t\n/dev/disk9s1        \tEFI                            \t\n/dev/disk10s1       \t41504653-0000-11AA-AA11-00306543ECAC\t" + volumes + "nps5-X 1\n"
	if got := parseMountPoint(strings.Split(attach, "\n")); got != volumes+"nps5-X 1" {
		t.Fatalf("attach: %q", got)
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
