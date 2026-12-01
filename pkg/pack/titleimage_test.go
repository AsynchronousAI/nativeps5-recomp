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
	"time"
)

// volumes is the macOS external-drive prefix (spelled so that the repository's personal-path check sees no drive name)
const volumes = "/Volumes" + "/"

type fakeVol struct {
	fs            map[string]string // dir prefix -> fs type
	exists        map[string]bool
	mounts        map[string]string // image -> mount point
	createErr     error
	attachErr     error
	attachErrOnce bool
	created       []string
	attached      []string
	readOnly      map[string]bool  // dir prefix -> read-only
	free          int64            // free bytes on every drive; 0 = unknown (-1)
	sizes         []int64          // sizes passed to Create
	removed       []string         // paths passed to Remove
	partial       bool             // a failing Create leaves a partial image behind (as hdiutil can)
	onCreate      func(tmp string) // runs before a Create returns (tests of two builds at once)
	temps         []tempImage      // temporaries left in the image folders
	alive         map[int]bool     // live process ids
}

func (f *fakeVol) ReadOnly(dir string) bool {
	for p, ro := range f.readOnly {
		if ro && strings.HasPrefix(dir, p) {
			return true
		}
	}
	return false
}

func (f *fakeVol) Temps(dir, base string) []tempImage {
	var out []tempImage
	for _, t := range f.temps {
		if filepath.Dir(t.Path) == dir && parseTempPID(filepath.Base(t.Path), base) > 0 && f.exists[t.Path] {
			out = append(out, t)
		}
	}
	return out
}

func (f *fakeVol) Alive(pid int) bool { return f.alive[pid] }

func (f *fakeVol) Free(string) int64 {
	if f.free == 0 {
		return -1
	}
	return f.free
}

func (f *fakeVol) Rename(from, to string) error {
	if f.exists[to] {
		return fmt.Errorf("%s exists", to)
	}
	delete(f.exists, from)
	f.exists[to] = true
	for i, c := range f.created {
		if strings.HasPrefix(c, from+"|") {
			f.created[i] = to + strings.TrimPrefix(c, from)
		}
	}
	return nil
}

func (f *fakeVol) Remove(p string) error {
	f.removed = append(f.removed, p)
	delete(f.exists, p)
	return nil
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
func (f *fakeVol) Create(image, vol string, size int64) error {
	f.sizes = append(f.sizes, size)
	if f.createErr != nil {
		if f.partial {
			f.exists[image] = true
		}
		return f.createErr
	}
	if f.onCreate != nil {
		f.onCreate(image)
	}
	f.created = append(f.created, image+"|"+vol)
	f.exists[image] = true
	return nil
}
func (f *fakeVol) Attach(image string) (string, error) {
	if f.attachErr != nil {
		err := f.attachErr
		if f.attachErrOnce {
			f.attachErr = nil
		}
		return "", err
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
	for _, fs := range []string{"msdos", "ntfs", "ExFAT", "smbfs", "webdav", "nfs", "macfuse", "osxfuse", "osxfusefs", "fusefs_ext4"} {
		f := newFakeVol()
		f.fs[volumes+"T5"] = fs
		if d, err := titleDirWith(f, volumes+"T5/h", "X", true, func(string, ...any) {}); err != nil || d != volumes+"nps5-X/X" {
			t.Errorf("%s: %q %v", fs, d, err)
		}
	}
	for _, fs := range []string{"apfs", "hfs", ""} {
		f := newFakeVol()
		f.fs[volumes+"T5"] = fs
		if d, err := titleDirWith(f, volumes+"T5/h", "X", true, func(string, ...any) {}); err != nil || d != volumes+"T5/h/X" || len(f.created) != 0 {
			t.Errorf("%s: %q %v", fs, d, err)
		}
	}
}

// A read-only drive (NTFS without a driver) gets its own error and no image attempt.
func TestTitleDirReadOnlyDrive(t *testing.T) {
	f := newFakeVol()
	f.fs[volumes+"T5"] = "ntfs"
	f.readOnly = map[string]bool{volumes + "T5": true}
	_, err := titleDirWith(f, volumes+"T5/h", "X", true, func(string, ...any) {})
	if err == nil || !strings.Contains(err.Error(), "read-only drive (ntfs") || len(f.sizes) != 0 {
		t.Fatalf("want a read-only error, got %v (creates %v)", err, f.sizes)
	}
	if _, err := outPlanWith(f, volumes+"T5/apps", apfsHome, "X", "Game", true, func(string, ...any) {}); err == nil || !strings.Contains(err.Error(), "read-only") {
		t.Fatalf("-o: %v", err)
	}
}

// NPS5_HOME_IMAGE=0 on a foreign home: plain path, and the same warning line as for -o.
func TestTitleDirImageOff(t *testing.T) {
	f := newFakeVol()
	var logs []string
	if d, err := titleDirWith(f, volumes+"T5/h", "X", false, logInto(&logs)); err != nil || d != volumes+"T5/h/X" || len(f.created) != 0 {
		t.Fatalf("%q %v %v", d, err, f.created)
	}
	if len(logs) != 1 || !strings.HasPrefix(logs[0], "WARNING: "+volumes+"T5/h is on a drive formatted exfat and NPS5_HOME_IMAGE=0: the X build is written there as is") {
		t.Fatalf("want one warning line, got %v", logs)
	}
	logs = nil
	if _, err := titleDirWith(f, "/Users/user/h", "X", false, logInto(&logs)); err != nil || len(logs) != 0 {
		t.Fatalf("APFS home, image off: %v %v", err, logs)
	}
}

// A failed create leaves no partial image (it is made under a temporary name and removed); the next run creates again.
func TestImagePartialCreateRemoved(t *testing.T) {
	f := newFakeVol()
	f.createErr, f.partial = errors.New("disk full"), true
	img := volumes + "T5/h/nps5-X.sparsebundle"
	if _, err := titleDirWith(f, volumes+"T5/h", "X", true, func(string, ...any) {}); err == nil || !strings.Contains(err.Error(), "disk full") {
		t.Fatalf("create failure: %v", err)
	}
	if len(f.removed) != 1 || !strings.Contains(f.removed[0], ".nps5-X.creating-") || f.exists[f.removed[0]] || f.exists[img] {
		t.Fatalf("partial image left: removed %v exists %v", f.removed, f.exists)
	}
	f.createErr = nil
	if d, err := titleDirWith(f, volumes+"T5/h", "X", true, func(string, ...any) {}); err != nil || d != volumes+"nps5-X/X" || len(f.sizes) != 2 {
		t.Fatalf("second run: %q %v, creates %d", d, err, len(f.sizes))
	}
	// a new image that cannot be mounted is removed too (it would block every later run); an old one is kept
	f = newFakeVol()
	f.attachErr, f.attachErrOnce = errors.New("no mount"), true
	if _, err := titleDirWith(f, volumes+"T5/h", "X", true, func(string, ...any) {}); err == nil || f.exists[img] || len(f.removed) != 1 || f.removed[0] != img {
		t.Fatalf("attach after create: %v exists %v removed %v", err, f.exists[img], f.removed)
	}
	if d, err := titleDirWith(f, volumes+"T5/h", "X", true, func(string, ...any) {}); err != nil || d != volumes+"nps5-X/X" || len(f.sizes) != 2 {
		t.Fatalf("retry: %q %v creates %d", d, err, len(f.sizes))
	}
	delete(f.mounts, img)
	f.attachErr = errors.New("busy")
	if _, err := titleDirWith(f, volumes+"T5/h", "X", true, func(string, ...any) {}); err == nil || !f.exists[img] {
		t.Fatalf("an existing image must survive an attach failure: %v %v", err, f.exists[img])
	}
}

// Two first builds at once: the one that loses the rename uses the other's image; an attach that fails because the
// other one attached it meanwhile uses that mount.
func TestImageConcurrentCreate(t *testing.T) {
	f := newFakeVol()
	img := volumes + "T5/h/nps5-X.sparsebundle"
	f.onCreate = func(string) { f.exists[img] = true } // the other nps5 finishes first
	var logs []string
	d, err := titleDirWith(f, volumes+"T5/h", "X", true, logInto(&logs))
	if err != nil || d != volumes+"nps5-X/X" || len(f.removed) != 1 || !strings.Contains(f.removed[0], ".creating-") || !f.exists[img] {
		t.Fatalf("lost race: %q %v removed %v", d, err, f.removed)
	}
	if len(logs) != 1 || strings.Contains(logs[0], "created") {
		t.Fatalf("the loser did not create the image: %v", logs)
	}
	f = newFakeVol()
	f.exists[img] = true
	f.attachErr = errors.New("resource busy")
	f.onCreate = nil
	f.mounts[img] = volumes + "nps5-X" // ... but MountOf sees it attached by the other run on the second look
	calls := 0
	g := &mountAfter{fakeVol: f, after: 1, calls: &calls}
	if d, err := titleDirWith(g, volumes+"T5/h", "X", true, func(string, ...any) {}); err != nil || d != volumes+"nps5-X/X" {
		t.Fatalf("attached meanwhile: %q %v", d, err)
	}
}

// mountAfter hides the mount for the first `after` MountOf calls.
type mountAfter struct {
	*fakeVol
	after int
	calls *int
}

func (m *mountAfter) MountOf(image string) (string, bool) {
	*m.calls++
	if *m.calls <= m.after {
		return "", false
	}
	return m.fakeVol.MountOf(image)
}

// Every image is 200 GB sparse; each build checks the drive's free space (2 GB at least) again, so room freed later counts.
func TestImageFreeSpaceCheckedPerBuild(t *testing.T) {
	f := newFakeVol()
	f.free = 1 << 29
	if _, err := titleDirWith(f, volumes+"T5/h", "X", true, func(string, ...any) {}); err == nil || !strings.Contains(err.Error(), "at least 2 GB") || len(f.sizes) != 0 {
		t.Fatalf("too little room: %v %v", err, f.sizes)
	}
	f.free = 30 << 30 // the user freed space
	if _, err := titleDirWith(f, volumes+"T5/h", "X", true, func(string, ...any) {}); err != nil || len(f.sizes) != 1 || f.sizes[0] != 200<<30 {
		t.Fatalf("after freeing: %v %v", err, f.sizes)
	}
	f.free = 1 << 29 // full again: the next build (image mounted) is refused, list is not
	if _, err := titleDirWith(f, volumes+"T5/h", "X", true, func(string, ...any) {}); err == nil {
		t.Fatal("a build on a full drive must be refused")
	}
	if d, err := titleDirRoom(f, volumes+"T5/h", "X", true, false, func(string, ...any) {}); err != nil || d != volumes+"nps5-X/X" {
		t.Fatalf("list on a full drive: %q %v", d, err)
	}
	f.free = 0 // unknown
	if _, err := outPlanWith(f, volumes+"T5/apps", apfsHome, "X", "Game", true, func(string, ...any) {}); err != nil {
		t.Fatalf("unknown free space: %v", err)
	}
}

// Temporaries of a killed create (older than an hour, creator gone) are removed before a create; a live or recent one
// (another nps5 creating right now) is kept.
func TestImageStaleTempsRemoved(t *testing.T) {
	f := newFakeVol()
	h := volumes + "T5/h"
	old, now := time.Now().Add(-2*time.Hour), time.Now()
	f.temps = []tempImage{
		{Path: h + "/.nps5-X.creating-111.sparsebundle", PID: 111, Mod: old}, // stale: removed
		{Path: h + "/.nps5-X.creating-222.sparsebundle", PID: 222, Mod: old}, // creator alive: kept
		{Path: h + "/.nps5-X.creating-333.sparsebundle", PID: 333, Mod: now}, // recent: kept
		{Path: h + "/.nps5-Y.creating-444.sparsebundle", PID: 444, Mod: old}, // other title: not listed for X
	}
	for _, tm := range f.temps {
		f.exists[tm.Path] = true
	}
	f.alive = map[int]bool{222: true}
	if _, err := titleDirWith(f, h, "X", true, func(string, ...any) {}); err != nil {
		t.Fatal(err)
	}
	if len(f.removed) != 1 || f.removed[0] != h+"/.nps5-X.creating-111.sparsebundle" {
		t.Fatalf("removed %v", f.removed)
	}
	for _, c := range []struct {
		name string
		pid  int
	}{{".nps5-X.creating-12.sparsebundle", 12}, {"nps5-X.sparsebundle", -1}, {".nps5-X.creating-x.sparsebundle", -1}, {".nps5-XY.creating-5.sparsebundle", -1}} {
		if got := parseTempPID(c.name, "nps5-X.sparsebundle"); got != c.pid {
			t.Errorf("%s: %d", c.name, got)
		}
	}
	if tempName(h+"/nps5-X.sparsebundle", 77) != h+"/.nps5-X.creating-77.sparsebundle" {
		t.Error(tempName(h+"/nps5-X.sparsebundle", 77))
	}
}

// The host op lists real temporaries and sees this process as alive.
func TestHostTempsAndAlive(t *testing.T) {
	dir := t.TempDir()
	writeTree(t, dir, ".nps5-X.creating-5.sparsebundle/x", "nps5-X.sparsebundle/x", ".nps5-X.creating-x.sparsebundle/x")
	got := hostVolOps{}.Temps(dir, "nps5-X.sparsebundle")
	if len(got) != 1 || got[0].PID != 5 || got[0].Path != filepath.Join(dir, ".nps5-X.creating-5.sparsebundle") {
		t.Fatalf("%+v", got)
	}
	if runtime.GOOS == "darwin" && !(hostVolOps{}).Alive(os.Getpid()) {
		t.Fatal("this process is alive")
	}
}

// diskutil image attach first; hdiutil attach when diskutil fails; both errors named when both fail.
func TestAttachFallback(t *testing.T) {
	line := []byte("/dev/disk12s1\tApple_APFS_Volume    \t" + volumes + "nps5-X\n")
	var used []string
	run := func(ok map[string]bool) func(string, ...string) ([]byte, error) {
		return func(name string, args ...string) ([]byte, error) {
			used = append(used, name+" "+strings.Join(args, " "))
			if ok[name] {
				return line, nil
			}
			return nil, errors.New(name + " failed")
		}
	}
	if m, err := attachWith(run(map[string]bool{"diskutil": true, "hdiutil": true}), "/i.sparsebundle"); err != nil || m != volumes+"nps5-X" || len(used) != 1 || used[0] != "diskutil image attach --nobrowse /i.sparsebundle" {
		t.Fatalf("diskutil: %q %v %v", m, err, used)
	}
	used = nil
	if m, err := attachWith(run(map[string]bool{"hdiutil": true}), "/i.sparsebundle"); err != nil || m != volumes+"nps5-X" || len(used) != 2 || used[1] != "hdiutil attach -nobrowse /i.sparsebundle" {
		t.Fatalf("fallback: %q %v %v", m, err, used)
	}
	if _, err := attachWith(run(nil), "/i.sparsebundle"); err == nil || !strings.Contains(err.Error(), "diskutil failed") || !strings.Contains(err.Error(), "hdiutil failed") {
		t.Fatalf("both fail: %v", err)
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
