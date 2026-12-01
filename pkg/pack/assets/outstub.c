// SPDX-License-Identifier: GPL-2.0-or-later
// CFBundleExecutable of the stand-in bundle that `nps5 build -o <dir>` leaves in an exFAT/FAT/NTFS/SMB folder
// (outimage.go). Such a drive cannot hold the signed title bundle (macOS writes an AppleDouble "._name" file next to
// every file, which breaks the code signature), so the real bundle lives in an APFS disk image on the same drive.
// This stub reads Contents/Resources/nps5-image.txt ("image=<path of the image, relative to the folder holding this
// .app, or absolute>" and "app=<path of the real .app inside the image>"), mounts the image (diskutil, else
// hdiutil; imgmount.h; an image already mounted gives its mount point again) and execs the real launcher with the same
// arguments and environment, so a Finder double click, `open` and `nps5 play` behave as with the real bundle.
// It needs nothing the drive drops: no extended attributes, no bundle seal (its own Mach-O signature is the one the
// linker embeds in the file), and exFAT/FAT report every file as executable.
#include <errno.h>
#include <libgen.h>
#include <mach-o/dyld.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <unistd.h>

#include "imgmount.h"

int main(int argc, char **argv) {
    (void)argc;
    char exe[2048], real[2048], msg[4096];
    uint32_t sz = sizeof exe;
    if (_NSGetExecutablePath(exe, &sz) || !realpath(exe, real)) return 70;
    char d1[2048], contents[2048], d2[2048], folder[2048];
    snprintf(d1, sizeof d1, "%s", real);
    snprintf(contents, sizeof contents, "%s", dirname(dirname(d1))); // .../X.app/Contents
    snprintf(d2, sizeof d2, "%s", contents);
    snprintf(folder, sizeof folder, "%s", dirname(dirname(d2))); // the folder holding X.app
    char base[512];
    snprintf(d1, sizeof d1, "%s", real);
    snprintf(base, sizeof base, "%s", basename(d1));

    char cfg[2200], image[4096] = "", app[2048] = "";
    snprintf(cfg, sizeof cfg, "%s/Resources/nps5-image.txt", contents);
    FILE *f = fopen(cfg, "r");
    if (!f) {
        snprintf(msg, sizeof msg, "cannot read %s: %s", cfg, strerror(errno));
        return nps5_fail(71, msg);
    }
    char line[2048];
    while (fgets(line, sizeof line, f)) {
        size_t l = strlen(line);
        while (l && (line[l - 1] == '\n' || line[l - 1] == '\r'))
            line[--l] = 0;
        if (!strncmp(line, "image=", 6)) {
            if (line[6] == '/')
                snprintf(image, sizeof image, "%s", line + 6);
            else
                snprintf(image, sizeof image, "%s/%s", folder, line + 6);
        } else if (!strncmp(line, "app=", 4))
            snprintf(app, sizeof app, "%s", line + 4);
    }
    fclose(f);
    if (!*image || !*app) {
        snprintf(msg, sizeof msg, "%s has no image= or app= line; build the title again (nps5 build)", cfg);
        return nps5_fail(72, msg);
    }
    if (access(image, R_OK)) {
        snprintf(msg, sizeof msg,
                 "The disk image %s that holds this game is missing (%s). Connect the drive it is on, or build the "
                 "game again (nps5 build).",
                 image, strerror(errno));
        return nps5_fail(74, msg);
    }

    char mnt[2048];
    if (nps5_attach(image, mnt, sizeof mnt)) {
        snprintf(msg, sizeof msg,
                 "Could not mount the disk image %s that holds this game. Open it in Finder (or run hdiutil attach on "
                 "it) and try again.",
                 image);
        return nps5_fail(75, msg);
    }

    char target[4096];
    snprintf(target, sizeof target, "%s/%s/Contents/MacOS/%s", mnt, app, base);
    argv[0] = target;
    execv(target, argv);
    snprintf(msg, sizeof msg, "cannot start %s: %s. Build the game again (nps5 build).", target, strerror(errno));
    return nps5_fail(73, msg);
}
