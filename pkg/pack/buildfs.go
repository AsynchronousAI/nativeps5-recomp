// SPDX-License-Identifier: GPL-2.0-or-later

package pack

import (
	"fmt"
	"strings"
)

// BuildFSAllowEnv set to 1 lets the build dir sit on a file system buildFSCheck refuses (not recommended).
const BuildFSAllowEnv = "NPS5_BUILD_ALLOW_FOREIGN_FS"

// foreignBuildFS lists file systems a build dir must not live on: they keep no Unix metadata, so macOS writes an
// AppleDouble "._name" file next to every file (thousands in a build dir), and they have no clones, hard links or
// fine-grained permissions. Names as statfs reports them (f_fstypename).
var foreignBuildFS = map[string]bool{"exfat": true, "msdos": true, "ntfs": true, "smbfs": true, "webdav": true}

// buildFSCheck returns an error when dir's file system (fstype, from statfs; "" = unknown, allowed) is one the
// build must not use, unless allow is set.
func buildFSCheck(dir, fstype string, allow bool) error {
	fs := strings.ToLower(fstype)
	if allow || !foreignBuildFS[fs] {
		return nil
	}
	return fmt.Errorf("build dir %s is on a %s volume: the translator and the runtime build need APFS (or HFS+). "+
		"Use a folder on the Mac's own disk, or an APFS disk image on that drive "+
		"(hdiutil create -type SPARSEBUNDLE -fs APFS -size 200g -volname nps5 nps5.sparsebundle; set NPS5_HOME to a folder in it). "+
		"%s=1 skips this check", dir, fs, BuildFSAllowEnv)
}
