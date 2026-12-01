// SPDX-License-Identifier: GPL-2.0-or-later

package pack

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
)

const apfsHome = "/Users/user/Library/Application Support/nativeps5"

// An -o folder on APFS/HFS+ (internal or external) is used as is: no image, no stand-in, no hdiutil, no log line.
func TestOutPlanAPFSUnchanged(t *testing.T) {
	f := newFakeVol()
	f.exists[volumes+"SSD"] = true
	f.fs[volumes+"SSD"] = "apfs"
	var logs []string
	for _, out := range []string{"/Users/user/Games", volumes + "SSD/apps"} {
		for _, home := range []string{apfsHome, volumes + "T5/h"} {
			p, err := outPlanWith(f, out, home, "PPSA00001", "Game", true, logInto(&logs))
			if err != nil || p != (outPlan{Dir: out}) {
				t.Fatalf("%s/%s: %+v %v", out, home, p, err)
			}
		}
	}
	if len(f.created)+len(f.attached)+len(logs) != 0 {
		t.Fatalf("APFS output touched images: %v %v %v", f.created, f.attached, logs)
	}
}

// exFAT -o with an APFS home: an image in the -o folder, created once, reused while mounted, remounted after an unmount.
func TestOutPlanExFATCreatesMountsReuses(t *testing.T) {
	f := newFakeVol()
	var logs []string
	out := volumes + "T5/apps"
	img := out + "/nps5-PPSA00001.sparsebundle"
	want := outPlan{Dir: volumes + "nps5-PPSA00001", Stub: out + "/Game.app", Image: img, Ref: "nps5-PPSA00001.sparsebundle"}
	p, err := outPlanWith(f, out, apfsHome, "PPSA00001", "Game", true, logInto(&logs))
	if err != nil || p != want {
		t.Fatalf("first: %+v %v", p, err)
	}
	if len(f.created) != 1 || f.created[0] != img+"|nps5-PPSA00001" || len(logs) != 1 || !strings.Contains(logs[0], "created and mounted") ||
		!strings.Contains(logs[0], out+"/Game.app opens it") {
		t.Fatalf("first: created %v logs %v", f.created, logs)
	}
	if p2, err := outPlanWith(f, out, apfsHome, "PPSA00001", "Game", true, logInto(&logs)); err != nil || p2 != want || len(f.attached) != 1 || len(logs) != 1 {
		t.Fatalf("mounted reuse: %+v %v attached %v logs %v", p2, err, f.attached, logs)
	}
	delete(f.mounts, img)
	if p3, err := outPlanWith(f, out, apfsHome, "PPSA00001", "Game", true, logInto(&logs)); err != nil || p3 != want || len(f.created) != 1 || len(f.attached) != 2 ||
		!strings.HasPrefix(logs[1], out+" is on a drive formatted exfat: mounted ") {
		t.Fatalf("remount: %+v %v created %v logs %v", p3, err, f.created, logs)
	}
}

// exFAT -o on the drive of an exFAT home: the title's home image is reused (one image per title per drive), the stand-in
// finds it by a relative path; -o == home is the same image anyway. Another drive gets its own image.
func TestOutPlanReusesHomeImageOnSameDrive(t *testing.T) {
	f := newFakeVol()
	home := volumes + "T5/ps5/home"
	himg := home + "/nps5-X.sparsebundle"
	if _, err := titleDirWith(f, home, "X", true, func(string, ...any) {}); err != nil {
		t.Fatal(err)
	}
	for _, out := range []string{volumes + "T5/apps", home} {
		p, err := outPlanWith(f, out, home, "X", "Game", true, func(string, ...any) {})
		if err != nil || p.Image != himg || p.Dir != volumes+"nps5-X" || p.Stub != out+"/Game.app" {
			t.Fatalf("%s: %+v %v", out, p, err)
		}
		if got := filepath.Join(out, p.Ref); got != himg {
			t.Fatalf("%s: ref %q resolves to %q", out, p.Ref, got)
		}
	}
	if len(f.created) != 1 || len(f.attached) != 1 {
		t.Fatalf("home image not reused: created %v attached %v", f.created, f.attached)
	}
	f.exists[volumes+"USB"] = true
	f.fs[volumes+"USB"] = "msdos"
	p, err := outPlanWith(f, volumes+"USB/apps", home, "X", "Game", true, func(string, ...any) {})
	if err != nil || p.Image != volumes+"USB/apps/nps5-X.sparsebundle" || p.Ref != "nps5-X.sparsebundle" {
		t.Fatalf("other drive: %+v %v", p, err)
	}
}

func TestOutPlanImageOff(t *testing.T) {
	f := newFakeVol()
	var logs []string
	p, err := outPlanWith(f, volumes+"T5/apps", apfsHome, "X", "Game", false, logInto(&logs))
	if err != nil || p != (outPlan{Dir: volumes + "T5/apps"}) || len(f.created)+len(f.attached) != 0 {
		t.Fatalf("%+v %v %v", p, err, f.created)
	}
	if len(logs) != 1 || !strings.Contains(logs[0], "NPS5_HOME_IMAGE=0") || !strings.Contains(logs[0], "codesign") {
		t.Fatalf("want one warning line, got %v", logs)
	}
}

func TestOutPlanDriveMissing(t *testing.T) {
	f := newFakeVol()
	delete(f.exists, volumes+"T5")
	_, err := outPlanWith(f, volumes+"T5/apps", apfsHome, "X", "Game", true, func(string, ...any) {})
	if err == nil || !strings.Contains(err.Error(), volumes+"T5 of the output folder") || !strings.Contains(err.Error(), "-o") {
		t.Fatalf("want a not-connected error, got %v", err)
	}
}

func TestOutPlanHdiutilFailures(t *testing.T) {
	f := newFakeVol()
	f.createErr = errors.New("no space")
	if _, err := outPlanWith(f, volumes+"T5/apps", apfsHome, "X", "Game", true, func(string, ...any) {}); err == nil ||
		!strings.Contains(err.Error(), "no space") || !strings.Contains(err.Error(), "Fix:") || !strings.Contains(err.Error(), "pass -o a folder on the Mac's own disk") {
		t.Errorf("create failure: %v", err)
	}
	f = newFakeVol()
	f.attachErr = errors.New("resource busy")
	if _, err := outPlanWith(f, volumes+"T5/apps", apfsHome, "X", "Game", true, func(string, ...any) {}); err == nil ||
		!strings.Contains(err.Error(), "hdiutil attach "+volumes+"T5/apps/nps5-X.sparsebundle") || !strings.Contains(err.Error(), "the X app") {
		t.Errorf("attach failure: %v", err)
	}
}

func TestLauncherOutCheck(t *testing.T) {
	f := newFakeVol()
	if err := launcherOutCheck(f, volumes+"T5/apps", true); err == nil || !strings.Contains(err.Error(), "exfat") {
		t.Errorf("exFAT: %v", err)
	}
	if err := launcherOutCheck(f, volumes+"T5/apps", false); err != nil {
		t.Errorf("image off: %v", err)
	}
	if err := launcherOutCheck(f, "/Users/user/Applications", true); err != nil {
		t.Errorf("APFS: %v", err)
	}
}

func writeTree(t *testing.T, dir string, files ...string) {
	t.Helper()
	for _, f := range files {
		p := filepath.Join(dir, f)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

func listTree(t *testing.T, dir string) []string {
	t.Helper()
	var got []string
	_ = filepath.Walk(dir, func(p string, fi os.FileInfo, err error) error {
		if err == nil && !fi.IsDir() {
			r, _ := filepath.Rel(dir, p)
			got = append(got, r)
		}
		return nil
	})
	sort.Strings(got)
	return got
}

// The bundle loses its AppleDouble files before codesign; a clean (APFS) bundle is left alone.
func TestStripAppleDouble(t *testing.T) {
	app := filepath.Join(t.TempDir(), "G.app")
	writeTree(t, app, "Contents/Info.plist", "Contents/._Info.plist", "Contents/MacOS/G", "Contents/MacOS/._G", "Contents/._MacOS",
		"Contents/Resources/._d/x", "Contents/Resources/a._b", "._Contents")
	gone, err := stripAppleDouble(app)
	if err != nil || len(gone) != 5 {
		t.Fatalf("removed %v %v", gone, err)
	}
	want := []string{"Contents/Info.plist", "Contents/MacOS/G", "Contents/Resources/a._b"}
	if got := listTree(t, app); strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("left %v, want %v", got, want)
	}
	if gone, err := stripAppleDouble(app); err != nil || len(gone) != 0 {
		t.Fatalf("clean bundle: %v %v", gone, err)
	}
}

// codesign accepts the bundle once the "._*" files are gone (it refuses it before).
func TestStripAppleDoubleThenCodesign(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("codesign")
	}
	for _, tool := range []string{"clang", "codesign"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool)
		}
	}
	dir := t.TempDir()
	app := filepath.Join(dir, "G.app")
	writeTree(t, app, "Contents/Resources/a.txt", "Contents/._MacOS", "Contents/Resources/._a.txt")
	src := filepath.Join(dir, "m.c")
	_ = os.WriteFile(src, []byte("int main(void){return 0;}\n"), 0o644)
	if err := os.MkdirAll(filepath.Join(app, "Contents", "MacOS"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := compile(src, "-o", filepath.Join(app, "Contents", "MacOS", "G")); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(app, "Contents", "Info.plist"), []byte(plist(&Title{ID: "X", Name: "G", Version: "1"}, &Profile{}, "G", false)), 0o644)
	if _, err := stripAppleDouble(app); err != nil {
		t.Fatal(err)
	}
	if _, err := run("codesign", "--force", "--sign", "-", "--timestamp=none", app); err != nil {
		t.Fatal(err)
	}
	if _, err := run("codesign", "--verify", "--strict", app); err != nil {
		t.Fatal(err)
	}
}

// writeStub lays out the stand-in: the stub under the bundle's executable name, the same Info.plist and icon, and
// nps5-image.txt with the relative image path and the bundle name.
func TestWriteStubLayout(t *testing.T) {
	dir := t.TempDir()
	app := filepath.Join(dir, "img", "Game.app")
	writeTree(t, app, "Contents/Info.plist", "Contents/Resources/AppIcon.icns", "Contents/MacOS/Game")
	p := outPlan{Dir: filepath.Join(dir, "img"), Stub: filepath.Join(dir, "out", "Game.app"), Image: filepath.Join(dir, "out", "nps5-X.sparsebundle"), Ref: "nps5-X.sparsebundle"}
	writeTree(t, p.Stub, "Contents/MacOS/old", "Contents/_CodeSignature/CodeResources") // an older real bundle in the -o folder
	var ccArgs []string
	cc := func(args ...string) error {
		ccArgs = args
		return os.WriteFile(args[len(args)-1], []byte("stub"), 0o755)
	}
	if err := writeStub(p, app, "Game", cc); err != nil {
		t.Fatal(err)
	}
	want := []string{"Contents/Info.plist", "Contents/MacOS/Game", "Contents/Resources/AppIcon.icns", "Contents/Resources/nps5-image.txt"}
	if got := listTree(t, p.Stub); strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("stand-in %v, want %v", got, want)
	}
	if b, _ := os.ReadFile(filepath.Join(p.Stub, "Contents", "Resources", "nps5-image.txt")); string(b) != "image=nps5-X.sparsebundle\napp=Game.app\n" {
		t.Fatalf("config %q", b)
	}
	if !strings.HasSuffix(ccArgs[len(ccArgs)-3], "outstub.c") {
		t.Fatalf("cc args %v", ccArgs)
	}
}

// The stub itself (darwin, clang): mounts through hdiutil (a fake here), execs the real launcher with the same
// arguments and environment; a missing image and an hdiutil failure exit with their codes and a message naming the fix.
func TestOutStubLaunch(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS stub")
	}
	if _, err := exec.LookPath("clang"); err != nil {
		t.Skip("clang")
	}
	// the image next to the stand-in, and the home image of the same drive found by a relative path
	for _, ref := range []string{"nps5-X.sparsebundle", "../home/nps5-X.sparsebundle"} {
		t.Run(ref, func(t *testing.T) { stubLaunch(t, ref) })
	}
}

func stubLaunch(t *testing.T, ref string) {
	dir, err := filepath.EvalSymlinks(t.TempDir()) // the stub resolves its own path (/var -> /private/var)
	if err != nil {
		t.Fatal(err)
	}
	mnt := filepath.Join(dir, "mnt point") // a space, as in a second mount of the same volume name ("nps5-X 1")
	app := filepath.Join(mnt, "My Game.app")
	marker := filepath.Join(dir, "marker")
	writeTree(t, app, "Contents/Info.plist")
	real := filepath.Join(app, "Contents", "MacOS", "My Game")
	writeTree(t, filepath.Dir(real), "x")
	_ = os.WriteFile(real, []byte("#!/bin/sh\necho \"$0|$1|$2|$NPS5_PROBE\" > \""+marker+"\"\n"), 0o755)
	out := filepath.Join(dir, "out")
	image := filepath.Join(out, ref)
	if err := os.MkdirAll(image, 0o755); err != nil {
		t.Fatal(err)
	}
	p := outPlan{Dir: mnt, Stub: filepath.Join(out, "My Game.app"), Image: image, Ref: ref}
	if err := writeStub(p, app, "My Game", compile); err != nil {
		t.Fatal(err)
	}
	attachOut := "printf '/dev/disk9\\tGUID_partition_scheme\\t\\n/dev/disk10s1\\t41504653-0000-11AA-AA11-00306543ECAC\\t%s\\n' \"" + mnt + "\"\n"
	// the stub joins the folder and ref as given; the fakes check the image they get resolves to the right one
	check := "[ \"$(cd \"$X\" 2>/dev/null && pwd -P)\" = \"" + image + "\" ] || exit 9\n"
	hd := filepath.Join(dir, "hdiutil")
	_ = os.WriteFile(hd, []byte("#!/bin/sh\n[ \"$1 $2\" = \"attach -nobrowse\" ] || exit 9\nX=$3\n"+check+attachOut), 0o755)
	du := filepath.Join(dir, "diskutil")
	_ = os.WriteFile(du, []byte("#!/bin/sh\n[ \"$1 $2 $3\" = \"image attach --nobrowse\" ] || exit 9\nX=$4\n"+check+"touch \""+dir+"/du-used\"\n"+attachOut), 0o755)
	stub := filepath.Join(p.Stub, "Contents", "MacOS", "My Game")
	runStub := func(diskutil, hdiutil string) (int, string) {
		c := exec.Command(stub, "-a", "b c")
		c.Env = append(os.Environ(), "NPS5_DISKUTIL="+diskutil, "NPS5_HDIUTIL="+hdiutil, "NPS5_STUB_NO_ALERT=1", "NPS5_PROBE=kept")
		o, err := c.CombinedOutput()
		if ee, ok := err.(*exec.ExitError); ok {
			return ee.ExitCode(), string(o)
		}
		if err != nil {
			t.Fatal(err)
		}
		return 0, string(o)
	}
	missing := filepath.Join(dir, "missing-tool")
	if code, o := runStub(missing, hd); code != 0 { // no diskutil image verb: hdiutil
		t.Fatalf("launch: %d %s", code, o)
	}
	if b, _ := os.ReadFile(marker); string(b) != real+"|-a|b c|kept\n" {
		t.Fatalf("real launcher got %q", b)
	}
	_ = os.Remove(marker)
	if code, o := runStub(du, missing); code != 0 || !fileExists(filepath.Join(dir, "du-used")) || !fileExists(marker) { // diskutil first
		t.Fatalf("diskutil launch: %d %s", code, o)
	}
	if code, o := runStub(missing, missing); code != 75 || !strings.Contains(o, "Could not mount the disk image") {
		t.Fatalf("mount failure: %d %s", code, o)
	}
	_ = os.RemoveAll(image)
	if code, o := runStub(missing, hd); code != 74 || !strings.Contains(o, "Connect the drive") {
		t.Fatalf("image missing: %d %s", code, o)
	}
}

// The relative image path of the stand-in comes from real paths: a symlinked -o folder and a relative NPS5_HOME.
func TestOutPlanResolvesSymlinksAndRelativeHome(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	realDrive := filepath.Join(dir, "drive")
	writeTree(t, realDrive, "apps/.keep", "home/.keep")
	link := filepath.Join(dir, "link")
	if err := os.Symlink(realDrive, link); err != nil {
		t.Fatal(err)
	}
	t.Chdir(realDrive)
	f := newFakeVol()
	f.fs[realDrive] = "exfat"
	f.fs[link] = "exfat"
	f.exists = map[string]bool{}
	p, err := outPlanWith(f, filepath.Join(link, "apps"), "home", "X", "Game", true, func(string, ...any) {})
	want := filepath.Join(realDrive, "home", "nps5-X.sparsebundle")
	if err != nil || p.Image != want || p.Ref != "../home/nps5-X.sparsebundle" || p.Stub != filepath.Join(link, "apps", "Game.app") {
		t.Fatalf("%+v %v (want image %s)", p, err, want)
	}
	if got := filepath.Join(realPath(filepath.Join(link, "apps")), p.Ref); got != want {
		t.Fatalf("ref resolves to %s", got)
	}
}

// list: a title in a plain folder and in an image is listed once (newest build wins); images are not mounted when the
// image is off or the home is not foreign; same names sort by id.
func TestListDedupeAndGating(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir()) // image paths are real paths (/var -> /private/var)
	if err != nil {
		t.Fatal(err)
	}
	mnt := t.TempDir()
	rec := func(dir, id, name, built string) {
		b, _ := json.Marshal(Record{Title: Title{ID: id, Name: name}, App: "/x/" + id + "-" + built + ".app", Built: built})
		writeTree(t, filepath.Join(dir, id), "title.json")
		if err := os.WriteFile(filepath.Join(dir, id, "title.json"), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	rec(root, "A", "Same", "2026-12-01T10:00:00Z")       // old plain build
	rec(mnt, "A", "Same", "2026-12-01T12:00:00+01:00")   // newer, in the image
	rec(root, "B", "Same", "2026-11-30T10:00:00Z")       // same name, other id
	writeTree(t, root, "nps5-A.sparsebundle/Info.plist") // the image file
	f := newFakeVol()
	f.fs[root] = "exfat"
	f.exists = map[string]bool{root + "/nps5-A.sparsebundle": true}
	f.mounts[root+"/nps5-A.sparsebundle"] = mnt
	got, err := listWith(f, root, true, func(string, ...any) {})
	if err != nil || len(got) != 2 || got[0].ID != "A" || got[0].Built != "2026-12-01T12:00:00+01:00" || got[1].ID != "B" {
		t.Fatalf("dedupe: %+v %v", got, err)
	}
	for _, c := range []struct {
		fs  string
		use bool
	}{{"exfat", false}, {"apfs", true}} {
		f := newFakeVol()
		f.fs[root] = c.fs
		got, err := listWith(f, root, c.use, func(string, ...any) {})
		if err != nil || len(got) != 2 || got[0].Built != "2026-12-01T10:00:00Z" || len(f.attached) != 0 {
			t.Fatalf("%s/%v: %+v %v attached %v", c.fs, c.use, got, err, f.attached)
		}
	}
}

// The title launcher keeps its data in the home image when NPS5_HOME is on a foreign drive (and in the plain folder
// otherwise); NPS5 Launcher compiles with the shared header.
func TestLauncherDataDirInImage(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS launcher")
	}
	if _, err := exec.LookPath("clang"); err != nil {
		t.Skip("clang")
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home, mnt := filepath.Join(dir, "home"), filepath.Join(dir, "mnt")
	writeTree(t, home, "nps5-X.sparsebundle/Info.plist")
	writeTree(t, mnt, ".keep")
	contents := filepath.Join(dir, "G.app", "Contents")
	writeTree(t, contents, "Resources/launch.env")
	_ = os.WriteFile(filepath.Join(contents, "Resources", "launch.env"), []byte("NPS5_TITLE_ID=X\n"), 0o644)
	marker := filepath.Join(dir, "marker")
	writeTree(t, contents, "MacOS/nps5-title")
	_ = os.WriteFile(filepath.Join(contents, "MacOS", "nps5-title"), []byte("#!/bin/sh\necho \"$NPS5_SUPPORT_DIR\" > \""+marker+"\"\n"), 0o755)
	tmp := t.TempDir()
	if err := writeAssets(tmp, "launcher.c", "imgmount.h", "launcher_gui.m"); err != nil {
		t.Fatal(err)
	}
	if err := compile("-O2", filepath.Join(tmp, "launcher.c"), "-o", filepath.Join(contents, "MacOS", "G")); err != nil {
		t.Fatal(err)
	}
	if err := compile("-O2", "-fobjc-arc", filepath.Join(tmp, "launcher_gui.m"), "-framework", "Cocoa", "-o", filepath.Join(tmp, "gui")); err != nil {
		t.Fatal(err)
	}
	hd := filepath.Join(dir, "hdiutil")
	_ = os.WriteFile(hd, []byte("#!/bin/sh\n[ \"$3\" = \""+home+"/nps5-X.sparsebundle\" ] || exit 9\nprintf '/dev/disk10s1\\tApple_APFS\\t%s\\n' \""+mnt+"\"\n"), 0o755)
	launch := func(extra ...string) string {
		_ = os.Remove(marker)
		c := exec.Command(filepath.Join(contents, "MacOS", "G"))
		c.Env = append(os.Environ(), append([]string{"NPS5_HOME=" + home, "NPS5_DISKUTIL=" + filepath.Join(dir, "none"), "NPS5_HDIUTIL=" + hd, "NPS5_STUB_NO_ALERT=1"}, extra...)...)
		if o, err := c.CombinedOutput(); err != nil {
			t.Fatalf("%v: %v %s", extra, err, o)
		}
		b, _ := os.ReadFile(marker)
		return strings.TrimSpace(string(b))
	}
	if got := launch("NPS5_TEST_FOREIGN_FS=1"); got != filepath.Join(mnt, "X") || !fileExists(filepath.Join(mnt, "X", "logs")) {
		t.Fatalf("foreign home: support %q", got)
	}
	if got := launch("NPS5_TEST_FOREIGN_FS=1", "NPS5_HOME_IMAGE=0"); got != filepath.Join(home, "X") {
		t.Fatalf("image off: support %q", got)
	}
	if got := launch(); got != filepath.Join(home, "X") {
		t.Fatalf("APFS home: support %q", got)
	}
}

// Opt-in host smoke (real statfs, hdiutil, codesign, LaunchServices): NPS5_OUT_SMOKE_DIR=<a throwaway folder on an
// exFAT/FAT drive>. Builds a tiny signed bundle (no title) the way `nps5 build -o` does, unmounts the image, opens the
// stand-in with `open -n --env` (what `nps5 play` and a double click do) and checks that the real executable ran from
// the remounted image. Leaves the image for the caller to remove.
func TestOutImageHostSmoke(t *testing.T) {
	out := os.Getenv("NPS5_OUT_SMOKE_DIR")
	if out == "" || runtime.GOOS != "darwin" {
		t.Skip("NPS5_OUT_SMOKE_DIR not set")
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		t.Fatal(err)
	}
	var logs []string
	p, err := outPlanWith(hostVolOps{}, out, apfsHome, "NPS5SMOKE", "Smoke Test", true, logInto(&logs))
	if err != nil || p.Stub == "" {
		t.Fatalf("plan: %+v %v (is %s on exFAT/FAT?)", p, err, out)
	}
	t.Logf("plan %+v\n%s", p, strings.Join(logs, "\n"))
	app := filepath.Join(p.Dir, "Smoke Test.app")
	_ = os.RemoveAll(app)
	tmp := t.TempDir()
	src := filepath.Join(tmp, "m.c")
	_ = os.WriteFile(src, []byte("#include <stdio.h>\n#include <stdlib.h>\n#include <mach-o/dyld.h>\nint main(void){char e[2048];uint32_t n=sizeof e;_NSGetExecutablePath(e,&n);"+
		"FILE*f=fopen(getenv(\"NPS5_PROBE_FILE\"),\"w\");if(!f)return 1;fprintf(f,\"%s\\n\",e);fclose(f);return 0;}\n"), 0o644)
	if err := os.MkdirAll(filepath.Join(app, "Contents", "MacOS"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := compile(src, "-o", filepath.Join(app, "Contents", "MacOS", "Smoke Test")); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(app, "Contents", "Info.plist"), []byte(plist(&Title{ID: "NPS5SMOKE", Name: "Smoke Test", Version: "1"}, &Profile{}, "Smoke Test", false)), 0o644)
	if gone, err := stripAppleDouble(app); err != nil || len(gone) != 0 {
		t.Fatalf("AppleDouble files inside the image: %v %v", gone, err)
	}
	if _, err := run("codesign", "--force", "--sign", "-", "--timestamp=none", app); err != nil {
		t.Fatal(err)
	}
	if _, err := run("codesign", "--verify", "--strict", app); err != nil {
		t.Fatal(err)
	}
	if err := writeStub(p, app, "Smoke Test", compile); err != nil {
		t.Fatal(err)
	}
	if _, err := run("hdiutil", "detach", p.Dir); err != nil {
		t.Fatal(err)
	}
	probe := filepath.Join(tmp, "probe")
	if _, err := run("open", "-n", "-W", "--env", "NPS5_PROBE_FILE="+probe, "--env", "NPS5_STUB_NO_ALERT=1", p.Stub); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(probe)
	mnt, ok := hostVolOps{}.MountOf(p.Image)
	if err != nil || !ok || string(b) != filepath.Join(mnt, "Smoke Test.app", "Contents", "MacOS", "Smoke Test")+"\n" {
		t.Fatalf("launch through the stand-in: probe %q %v, image mounted at %q %v", b, err, mnt, ok)
	}
	t.Logf("ran %s", strings.TrimSpace(string(b)))
	_, _ = run("hdiutil", "detach", mnt)
}
