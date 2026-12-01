// SPDX-License-Identifier: GPL-2.0-or-later
// CFBundleExecutable of the stand-in bundle that `nps5 build -o <dir>` leaves in an exFAT/FAT/NTFS/SMB folder
// (outimage.go). Such a drive cannot hold the signed title bundle (macOS writes an AppleDouble "._name" file next to
// every file, which breaks the code signature), so the real bundle lives in an APFS disk image on the same drive.
// This stub reads Contents/Resources/nps5-image.txt ("image=<path of the image, relative to the folder holding this
// .app, or absolute>" and "app=<path of the real .app inside the image>"), mounts the image with hdiutil (attach
// prints the mount point again when the image is already mounted) and execs the real bundle's launcher with the same
// arguments and environment, so a Finder double click, `open` and `nps5 play` behave as with the real bundle.
// It needs nothing the drive drops: no extended attributes, no bundle seal (its own Mach-O signature is the one the
// linker embeds in the file), and exFAT/FAT report every file as executable.
#include <errno.h>
#include <libgen.h>
#include <mach-o/dyld.h>
#include <spawn.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/wait.h>
#include <unistd.h>

extern char **environ;

// fail reports on stderr and, unless NPS5_STUB_NO_ALERT=1 (tests), in a dialog: a double click has no terminal.
static int fail(int code, const char *msg) {
  fprintf(stderr, "nps5: %s\n", msg);
  const char *q = getenv("NPS5_STUB_NO_ALERT");
  if (!(q && !strcmp(q, "1"))) {
    char *argv[] = {"/usr/bin/osascript", "-e", "on run argv", "-e", "display alert \"nps5\" message (item 1 of argv) as critical",
                    "-e", "end run", (char *)msg, NULL};
    pid_t pid;
    if (!posix_spawn(&pid, argv[0], NULL, NULL, argv, environ)) waitpid(pid, NULL, 0);
  }
  return code;
}

// mount_point: the first mount point (last tab-separated field, an absolute path that is not /dev/...) in hdiutil
// attach output, as parseMountPoint in outimage.go.
static int mount_point(char *text, char *out, size_t cap) {
  for (char *line = strtok(text, "\n"); line; line = strtok(NULL, "\n")) {
    char *tab = strrchr(line, '\t');
    if (!tab || tab == line) continue;
    char *m = tab + 1;
    while (*m == ' ') m++;
    size_t l = strlen(m);
    while (l && (m[l - 1] == ' ' || m[l - 1] == '\r')) m[--l] = 0;
    if (m[0] == '/' && strncmp(m, "/dev/", 5) && l < cap) { memcpy(out, m, l + 1); return 0; }
  }
  return -1;
}

int main(int argc, char **argv) {
  (void)argc;
  char exe[2048], real[2048], msg[4096];
  uint32_t sz = sizeof exe;
  if (_NSGetExecutablePath(exe, &sz) || !realpath(exe, real)) return 70;
  char d1[2048], contents[2048], d2[2048], folder[2048];
  snprintf(d1, sizeof d1, "%s", real);
  snprintf(contents, sizeof contents, "%s", dirname(dirname(d1)));  // .../X.app/Contents
  snprintf(d2, sizeof d2, "%s", contents);
  snprintf(folder, sizeof folder, "%s", dirname(dirname(d2)));  // the folder holding X.app
  char base[512];
  snprintf(d1, sizeof d1, "%s", real);
  snprintf(base, sizeof base, "%s", basename(d1));

  char cfg[2200], image[4096] = "", app[2048] = "";
  snprintf(cfg, sizeof cfg, "%s/Resources/nps5-image.txt", contents);
  FILE *f = fopen(cfg, "r");
  if (!f) { snprintf(msg, sizeof msg, "cannot read %s: %s", cfg, strerror(errno)); return fail(71, msg); }
  char line[2048];
  while (fgets(line, sizeof line, f)) {
    size_t l = strlen(line);
    while (l && (line[l - 1] == '\n' || line[l - 1] == '\r')) line[--l] = 0;
    if (!strncmp(line, "image=", 6)) {
      if (line[6] == '/') snprintf(image, sizeof image, "%s", line + 6);
      else snprintf(image, sizeof image, "%s/%s", folder, line + 6);
    } else if (!strncmp(line, "app=", 4)) snprintf(app, sizeof app, "%s", line + 4);
  }
  fclose(f);
  if (!*image || !*app) { snprintf(msg, sizeof msg, "%s has no image= or app= line; build the title again (nps5 build)", cfg); return fail(72, msg); }
  if (access(image, R_OK)) {
    snprintf(msg, sizeof msg, "The disk image %s that holds this game is missing (%s). Connect the drive it is on, or build the game again (nps5 build).", image, strerror(errno));
    return fail(74, msg);
  }

  // hdiutil attach -nobrowse <image>; NPS5_HDIUTIL replaces hdiutil (tests)
  const char *hd = getenv("NPS5_HDIUTIL");
  if (!hd || !*hd) hd = "/usr/bin/hdiutil";
  int pfd[2];
  if (pipe(pfd)) return fail(75, "pipe failed");
  posix_spawn_file_actions_t fa;
  posix_spawn_file_actions_init(&fa);
  posix_spawn_file_actions_adddup2(&fa, pfd[1], 1);
  posix_spawn_file_actions_addclose(&fa, pfd[0]);
  char *hargv[] = {(char *)hd, "attach", "-nobrowse", image, NULL};
  pid_t pid;
  int rc = posix_spawn(&pid, hd, &fa, NULL, hargv, environ);
  posix_spawn_file_actions_destroy(&fa);
  close(pfd[1]);
  static char out[65536];
  size_t n = 0;
  ssize_t r;
  while ((r = read(pfd[0], out + n, sizeof out - 1 - n)) > 0) n += (size_t)r;
  out[n] = 0;
  close(pfd[0]);
  int st = 0;
  if (!rc) waitpid(pid, &st, 0);
  char mnt[2048];
  if (rc || !WIFEXITED(st) || WEXITSTATUS(st) || mount_point(out, mnt, sizeof mnt)) {
    snprintf(msg, sizeof msg, "Could not mount the disk image %s that holds this game. Open it in Finder (or run hdiutil attach on it) and try again.", image);
    return fail(75, msg);
  }

  char target[4096];
  snprintf(target, sizeof target, "%s/%s/Contents/MacOS/%s", mnt, app, base);
  argv[0] = target;
  execv(target, argv);
  snprintf(msg, sizeof msg, "cannot start %s: %s. Build the game again (nps5 build).", target, strerror(errno));
  return fail(73, msg);
}
