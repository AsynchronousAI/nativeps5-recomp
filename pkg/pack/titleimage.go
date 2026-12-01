// SPDX-License-Identifier: GPL-2.0-or-later

package pack

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// A title's data directory (build/ with thousands of generated sources, title.json) needs APFS or HFS+. On a drive
// without Unix metadata (exFAT, FAT, NTFS, SMB) macOS writes an AppleDouble "._name" file next to every file and there
// are no clones or hard links, so nps5 keeps the title directory inside an APFS sparse disk image on that same drive:
// <NPS5_HOME>/nps5-<id>.sparsebundle (200 GB sparse: it grows only with what is written), mounted on demand by build,
// list and play. A home on APFS/HFS+ keeps its plain path. NPS5_HOME_IMAGE=0 turns the image off (plain path anyway).
const homeImageEnv = "NPS5_HOME_IMAGE"

const homeImageSize = "200g"

// foreignFS: file systems (statfs f_fstypename) the title directory must not live on directly.
var foreignFS = map[string]bool{"exfat": true, "msdos": true, "ntfs": true, "smbfs": true, "webdav": true}

// volOps is the outside world of the title-directory choice (tests replace it).
type volOps interface {
	FSType(dir string) string            // file system of dir, or of its nearest existing parent; "" = unknown
	Exists(path string) bool             // path exists
	MountOf(image string) (string, bool) // mount point of an attached image
	Create(image, volname string) error  // create the sparse APFS image (and its parent folder)
	Attach(image string) (string, error) // attach, -> mount point
	SameDrive(a, b string) bool          // a and b (or their nearest existing parents) are on the same volume
}

func imagePaths(root, id string) (image, volname string) {
	return filepath.Join(root, "nps5-"+id+".sparsebundle"), "nps5-" + id
}

// driveOf is "/Volumes/<name>" for a path on an external drive, else "".
func driveOf(p string) string {
	if !strings.HasPrefix(p, "/Volumes/") {
		return ""
	}
	name := strings.SplitN(strings.TrimPrefix(p, "/Volumes/"), "/", 2)[0]
	if name == "" {
		return ""
	}
	return "/Volumes/" + name
}

// titleDirWith picks the title directory for id under root (NPS5_HOME). Pure apart from ops; logf gets one line when
// the APFS image is created or mounted.
func titleDirWith(ops volOps, root, id string, useImage bool, logf func(string, ...any)) (string, error) {
	plain := filepath.Join(root, id)
	if d := driveOf(root); d != "" && !ops.Exists(d) {
		return "", fmt.Errorf("the drive %s that holds the nps5 home %s is not connected: connect it, or set NPS5_HOME to a folder on a connected disk", d, root)
	}
	fs := strings.ToLower(ops.FSType(root))
	if !useImage || !foreignFS[fs] {
		return plain, nil
	}
	image, vol := imagePaths(root, id)
	mnt, err := ensureImage(ops, image, vol, imageUse{dir: root, fs: fs, holds: "a build", what: "the " + id + " build",
		alt: "set NPS5_HOME to a folder on the Mac's own disk", tail: "the " + id + " build lives there"}, logf)
	if err != nil {
		return "", err
	}
	return filepath.Join(mnt, id), nil
}

// imageUse words the errors and the log line of ensureImage for one caller (title directory, -o output).
type imageUse struct {
	dir, fs     string // the folder on the foreign drive and its file system
	holds, what string // "a build" / "the <id> build"
	alt, tail   string // the other fix; what the log line ends with
}

// ensureImage returns the mount point of image, creating (sparse APFS) and attaching it when needed.
func ensureImage(ops volOps, image, vol string, u imageUse, logf func(string, ...any)) (string, error) {
	if mnt, ok := ops.MountOf(image); ok {
		return mnt, nil
	}
	created := false
	if !ops.Exists(image) {
		if err := ops.Create(image, vol); err != nil {
			return "", fmt.Errorf("%s is on a drive formatted %s, which cannot hold %s; creating the APFS disk image %s for it failed: %v. "+
				"Fix: free space on that drive (the image is sparse, it needs room for what the build writes), or %s", u.dir, u.fs, u.holds, image, err, u.alt)
		}
		created = true
	}
	mnt, err := ops.Attach(image)
	if err != nil {
		return "", fmt.Errorf("could not mount the APFS disk image %s that holds %s (%v). Fix: open it in Finder or run `hdiutil attach %s`, "+
			"then try again; or %s", image, u.what, err, image, u.alt)
	}
	verb := "mounted"
	if created {
		verb = "created and mounted"
	}
	logf("%s is on a drive formatted %s: %s the APFS disk image %s at %s; %s", u.dir, u.fs, verb, image, mnt, u.tail)
	return mnt, nil
}

// ResolveTitleDir is TitleDir with the APFS image rule above applied (mounting the image when needed).
func ResolveTitleDir(id string, logf func(string, ...any)) (string, error) {
	if logf == nil {
		logf = func(f string, a ...any) { fmt.Fprintf(os.Stderr, "[nps5] "+f+"\n", a...) }
	}
	return titleDirWith(hostVolOps{}, SupportRoot(), id, os.Getenv(homeImageEnv) != "0", logf)
}

// imageTitleIDs: the title ids that have an image under root (for list/play).
func imageTitleIDs(root string) []string {
	m, _ := filepath.Glob(filepath.Join(root, "nps5-*.sparsebundle"))
	var ids []string
	for _, p := range m {
		ids = append(ids, strings.TrimSuffix(strings.TrimPrefix(filepath.Base(p), "nps5-"), ".sparsebundle"))
	}
	return ids
}

// parseMountPoint returns the first mount point (third tab-separated field, an absolute path) in hdiutil attach or
// hdiutil info lines.
func parseMountPoint(lines []string) string {
	for _, l := range lines {
		f := strings.Split(l, "\t")
		if len(f) >= 3 {
			if m := strings.TrimSpace(f[len(f)-1]); strings.HasPrefix(m, "/") && !strings.HasPrefix(m, "/dev/") {
				return m
			}
		}
	}
	return ""
}

// parseHdiutilInfo maps each attached image path to its mount point ("hdiutil info" text: blocks separated by a
// line of '=', each with "image-path : <path>" and device lines "<dev>\t<type>\t<mount point>").
func parseHdiutilInfo(text string) map[string]string {
	out := map[string]string{}
	for _, block := range strings.Split(text, "================================================") {
		lines := strings.Split(block, "\n")
		img := ""
		for _, l := range lines {
			if k, v, ok := strings.Cut(l, ":"); ok && strings.TrimSpace(k) == "image-path" {
				img = filepath.Clean(strings.TrimSpace(v))
			}
		}
		if img == "" {
			continue
		}
		if m := parseMountPoint(lines); m != "" {
			out[img] = m
		}
	}
	return out
}

type hostVolOps struct{}

func (hostVolOps) FSType(dir string) string {
	for d := dir; ; d = filepath.Dir(d) {
		if _, err := os.Stat(d); err == nil {
			fs, _ := volumeInfo(d)
			return fs
		}
		if d == filepath.Dir(d) {
			return ""
		}
	}
}

func (hostVolOps) SameDrive(a, b string) bool {
	da, oka := deviceOf(existingParent(a))
	db, okb := deviceOf(existingParent(b))
	return oka && okb && da == db
}

// existingParent is p or its nearest existing parent.
func existingParent(p string) string {
	for d := p; ; d = filepath.Dir(d) {
		if _, err := os.Stat(d); err == nil || d == filepath.Dir(d) {
			return d
		}
	}
}

func (hostVolOps) Exists(p string) bool { _, err := os.Stat(p); return err == nil }

func (hostVolOps) MountOf(image string) (string, bool) {
	out, err := exec.Command("hdiutil", "info").Output()
	if err != nil {
		return "", false
	}
	m, ok := parseHdiutilInfo(string(out))[filepath.Clean(image)]
	return m, ok
}

func (hostVolOps) Create(image, volname string) error {
	if err := os.MkdirAll(filepath.Dir(image), 0o755); err != nil {
		return err
	}
	out, err := exec.Command("hdiutil", "create", "-type", "SPARSEBUNDLE", "-fs", "APFS", "-size", homeImageSize, "-volname", volname, image).CombinedOutput()
	if err != nil {
		return fmt.Errorf("hdiutil create: %v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func (hostVolOps) Attach(image string) (string, error) {
	out, err := exec.Command("hdiutil", "attach", "-nobrowse", image).CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("hdiutil attach: %v: %s", err, strings.TrimSpace(string(out)))
	}
	if m := parseMountPoint(strings.Split(string(out), "\n")); m != "" {
		return m, nil
	}
	return "", fmt.Errorf("hdiutil attach printed no mount point: %s", strings.TrimSpace(string(out)))
}
