// SPDX-License-Identifier: GPL-2.0-or-later
// Shared by the title launcher (launcher.c), the -o stand-in (outstub.c) and NPS5 Launcher (launcher_gui.m): the APFS
// disk images nps5 keeps on exFAT/FAT/NTFS/SMB drives (pkg/pack/titleimage.go, outimage.go). Header-only, static.
#ifndef NPS5_IMGMOUNT_H
#define NPS5_IMGMOUNT_H
#include <spawn.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/mount.h>
#include <sys/wait.h>
#include <unistd.h>

extern char **environ;

// nps5_foreign_fs: dir is on a file system nps5 keeps in a disk image (isForeign in titleimage.go).
__attribute__((unused)) static int nps5_foreign_fs(const char *dir) {
  const char *force = getenv("NPS5_TEST_FOREIGN_FS");  // tests: a temp folder on APFS stands for an exFAT one
  if (force && !strcmp(force, "1")) return 1;
  struct statfs st;
  if (statfs(dir, &st)) return 0;
  const char *t = st.f_fstypename;
  static const char *names[] = {"exfat", "msdos", "ntfs", "smbfs", "webdav", "nfs", "macfuse", "osxfuse", "osxfusefs", NULL};
  for (int i = 0; names[i]; i++)
    if (!strcasecmp(t, names[i])) return 1;
  return !strncasecmp(t, "fusefs", 6);
}

// nps5_image_on: NPS5_HOME_IMAGE is not "0".
__attribute__((unused)) static int nps5_image_on(void) {
  const char *v = getenv("NPS5_HOME_IMAGE");
  return !(v && !strcmp(v, "0"));
}

// nps5_mount_point: the first mount point (last tab-separated field, an absolute path that is not /dev/...) in
// diskutil image attach / hdiutil attach output (parseMountPoint in titleimage.go). Modifies text.
__attribute__((unused)) static int nps5_mount_point(char *text, char *out, size_t cap) {
  char *save = NULL;
  for (char *line = strtok_r(text, "\n", &save); line; line = strtok_r(NULL, "\n", &save)) {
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

// nps5_run_attach runs argv, -> 0 and the mount point when it exits 0 and prints one.
__attribute__((unused)) static int nps5_run_attach(char *const argv[], char *mnt, size_t cap) {
  int pfd[2];
  if (pipe(pfd)) return -1;
  posix_spawn_file_actions_t fa;
  posix_spawn_file_actions_init(&fa);
  posix_spawn_file_actions_adddup2(&fa, pfd[1], 1);
  posix_spawn_file_actions_addclose(&fa, pfd[0]);
  pid_t pid;
  int rc = posix_spawn(&pid, argv[0], &fa, NULL, argv, environ);
  posix_spawn_file_actions_destroy(&fa);
  close(pfd[1]);
  static char out[65536];
  size_t n = 0;
  ssize_t r;
  while ((r = read(pfd[0], out + n, sizeof out - 1 - n)) > 0) n += (size_t)r;
  out[n] = 0;
  close(pfd[0]);
  int st = 0;
  if (rc) return -1;
  waitpid(pid, &st, 0);
  if (!WIFEXITED(st) || WEXITSTATUS(st)) return -1;
  return nps5_mount_point(out, mnt, cap);
}

// nps5_attach mounts image (no Finder window) and returns its mount point; an image that is already mounted gives its
// mount point again. `diskutil image attach --nobrowse` first, `hdiutil attach -nobrowse` (deprecated) when diskutil
// has no image verb or fails. NPS5_DISKUTIL / NPS5_HDIUTIL replace the tools (tests).
__attribute__((unused)) static int nps5_attach(const char *image, char *mnt, size_t cap) {
  const char *du = getenv("NPS5_DISKUTIL"), *hd = getenv("NPS5_HDIUTIL");
  if (!du || !*du) du = "/usr/sbin/diskutil";
  if (!hd || !*hd) hd = "/usr/bin/hdiutil";
  char *a1[] = {(char *)du, "image", "attach", "--nobrowse", (char *)image, NULL};
  if (!access(du, X_OK) && !nps5_run_attach(a1, mnt, cap)) return 0;
  char *a2[] = {(char *)hd, "attach", "-nobrowse", (char *)image, NULL};
  return nps5_run_attach(a2, mnt, cap);
}

// nps5_fail reports on stderr and, unless NPS5_STUB_NO_ALERT=1 (tests), in a dialog: a double click has no terminal.
__attribute__((unused)) static int nps5_fail(int code, const char *msg) {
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
#endif
