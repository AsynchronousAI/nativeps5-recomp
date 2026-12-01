// SPDX-License-Identifier: GPL-2.0-or-later

package pack

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// `nps5 build -o <dir>` on a drive without Unix metadata (exFAT, FAT, NTFS, SMB): macOS writes an AppleDouble "._name"
// file next to every file of the bundle (com.apple.provenance alone is enough), and codesign then refuses the bundle
// ("code object is not signed at all, in subcomponent .../._MacOS"). So the signed bundle goes into the APFS disk image
// of titleimage.go instead - the home image when the home is on that same drive, else <dir>/nps5-<id>.sparsebundle -
// and <dir>/<Name>.app becomes a small stand-in bundle whose executable (assets/outstub.c) mounts the image and execs
// the real launcher. A Finder double click, `open`, `nps5 play` and the launcher list keep working, also after a
// reboot or a replug (the stand-in mounts the image itself). The stand-in needs nothing the drive drops: its Mach-O
// carries the signature the linker embeds, the bundle itself is not sealed, and exFAT/FAT report every file as
// executable. An output folder on APFS/HFS+ is untouched. NPS5_HOME_IMAGE=0 turns the image off here too (the bundle
// is written in place, as before, with a warning: codesign will most likely fail on such a drive). A read-only drive
// (NTFS without a driver) gets its own error.

// outPlan says where assemble writes the bundle and whether a stand-in goes to the -o folder.
type outPlan struct {
	Dir   string // folder that receives the signed <Name>.app (the -o folder, or the image's mount point)
	Stub  string // "" = none; else <out>/<Name>.app, the stand-in
	Image string // the disk image holding Dir (when Stub != "")
	Ref   string // Image as the stand-in finds it: relative to the -o folder (the drive may get another name)
}

// outPlanWith picks the output of `nps5 build -o out` for title id (bundle name name). home is NPS5_HOME (its image is
// reused when it sits on the same drive as out). Pure apart from ops.
func outPlanWith(ops volOps, out, home, id, name string, useImage bool, logf func(string, ...any)) (outPlan, error) {
	plain := outPlan{Dir: out}
	if d := driveOf(realPath(out)); d != "" && !ops.Exists(d) {
		return plain, fmt.Errorf("the drive %s of the output folder %s is not connected: connect it, or pass -o a folder on a connected disk", d, out)
	}
	if !useImage {
		if fs := strings.ToLower(ops.FSType(out)); isForeign(fs) {
			imageOffWarning(logf, out, fs, name+".app")
		}
		return plain, nil
	}
	fsType, err := foreignCheck(ops, out, name+".app", "pass -o a folder on a writable disk")
	if err != nil || fsType == "" {
		return plain, err
	}
	// real paths: the stand-in finds the image by a path relative to its own (resolved) folder
	rout, rhome := realPath(out), realPath(home)
	image, vol := imagePaths(rout, id)
	if hi, hv := imagePaths(rhome, id); hi != image && isForeign(ops.FSType(rhome)) && ops.SameDrive(rhome, rout) {
		image, vol = hi, hv // one image per title on a drive: the one the title directory already lives in
	}
	mnt, err := ensureImage(ops, image, vol, imageUse{dir: out, fs: fsType, holds: "a signed app", what: "the " + id + " app",
		alt: "pass -o a folder on the Mac's own disk", room: true, tail: name + ".app lives there and " + filepath.Join(out, name+".app") + " opens it"}, logf)
	if err != nil {
		return plain, err
	}
	ref, err := filepath.Rel(rout, image)
	if err != nil {
		ref = image
	}
	return outPlan{Dir: mnt, Stub: filepath.Join(out, name+".app"), Image: image, Ref: ref}, nil
}

// prepareOutput is prepareOutWith on the host.
func prepareOutput(out, id, name string, logf func(string, ...any)) (outPlan, error) {
	return prepareOutWith(hostVolOps{}, out, SupportRoot(), id, name, os.Getenv(homeImageEnv) != "0", logf)
}

// prepareOutWith plans the output (outPlanWith) and only then creates the -o folder: a disconnected drive is named as
// such instead of a permission error from creating a folder under /Volumes.
func prepareOutWith(ops volOps, out, home, id, name string, useImage bool, logf func(string, ...any)) (outPlan, error) {
	p, err := outPlanWith(ops, out, home, id, name, useImage, logf)
	if err != nil {
		return p, err
	}
	return p, os.MkdirAll(out, 0o755)
}

// stubConfig is Contents/Resources/nps5-image.txt of the stand-in (read by assets/outstub.c).
func stubConfig(p outPlan, app string) string {
	return "image=" + p.Ref + "\napp=" + filepath.Base(app) + "\n"
}

// writeStub writes the stand-in bundle p.Stub for the signed bundle app (inside the image): the stub executable under
// the same CFBundleExecutable name, the same Info.plist and icon, and nps5-image.txt. cc compiles the stub.
func writeStub(p outPlan, app, exe string, cc func(args ...string) error) error {
	if err := os.RemoveAll(p.Stub); err != nil {
		return err
	}
	macos, res := filepath.Join(p.Stub, "Contents", "MacOS"), filepath.Join(p.Stub, "Contents", "Resources")
	for _, d := range []string{macos, res} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
	}
	tmp, err := os.MkdirTemp("", "nps5-stub")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	if err := writeAssets(tmp, "outstub.c", "imgmount.h"); err != nil {
		return err
	}
	src := filepath.Join(tmp, "outstub.c")
	// linked in the temp folder (APFS) and copied: the linker's signature lives in the Mach-O itself
	bin := filepath.Join(tmp, "stub")
	if err := cc("-O2", "-target", "arm64-apple-macos26.0", src, "-o", bin); err != nil {
		return err
	}
	if err := copyFile(bin, filepath.Join(macos, exe)); err != nil {
		return err
	}
	for _, f := range []string{"Info.plist", "Resources/AppIcon.icns"} {
		if fileExists(filepath.Join(app, "Contents", f)) {
			if err := copyFile(filepath.Join(app, "Contents", f), filepath.Join(p.Stub, "Contents", f)); err != nil {
				return err
			}
		}
	}
	return os.WriteFile(filepath.Join(res, "nps5-image.txt"), []byte(stubConfig(p, app)), 0o644)
}

// stripAppleDouble removes AppleDouble "._*" files under dir (none on APFS/HFS+); codesign refuses a bundle that has
// them. -> the removed paths.
func stripAppleDouble(dir string) ([]string, error) {
	var gone []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if strings.HasPrefix(d.Name(), "._") && p != dir {
			if err := os.RemoveAll(p); err != nil {
				return err
			}
			gone = append(gone, p)
			if d.IsDir() {
				return filepath.SkipDir
			}
		}
		return nil
	})
	return gone, err
}

// launcherOutCheck refuses `nps5 launcher -o` on a drive without Unix metadata (the bundle could not be signed there).
func launcherOutCheck(ops volOps, out string, useImage bool) error {
	if fsType := strings.ToLower(ops.FSType(out)); isForeign(fsType) && useImage {
		return fmt.Errorf("%s is on a drive formatted %s, where macOS cannot keep a signed app (AppleDouble \"._*\" files): "+
			"pass -o a folder on the Mac's own disk (e.g. /Applications or ~/Applications)", out, fsType)
	}
	return nil
}

// writeAssets copies the embedded C sources names (assets/<name>) into dir, for clang.
func writeAssets(dir string, names ...string) error {
	for _, n := range names {
		b, err := assets.ReadFile("assets/" + n)
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dir, n), b, 0o644); err != nil {
			return err
		}
	}
	return nil
}
