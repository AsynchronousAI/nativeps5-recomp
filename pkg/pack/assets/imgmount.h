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
    const char *force = getenv("NPS5_TEST_FOREIGN_FS"); // tests: a temp folder on APFS stands for an exFAT one
    if (force && !strcmp(force, "1")) return 1;
    struct statfs st;
    if (statfs(dir, &st)) return 0;
    const char *t = st.f_fstypename;
    static const char *const names[] = {"exfat", "msdos",   "ntfs",    "smbfs",     "webdav",
                                        "nfs",   "macfuse", "osxfuse", "osxfusefs", NULL};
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
        while (*m == ' ')
            m++;
        size_t l = strlen(m);
        while (l && (m[l - 1] == ' ' || m[l - 1] == '\r'))
            m[--l] = 0;
        if (m[0] == '/' && strncmp(m, "/dev/", 5) && l < cap) {
            memcpy(out, m, l + 1);
            return 0;
        }
    }
    return -1;
}

// nps5_run_capture runs argv with its stdout in out (NUL-terminated, cut at cap), -> its exit status, -1 when it
// could not run or was killed.
__attribute__((unused)) static int nps5_run_capture(char *const argv[], char *out, size_t cap) {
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
    size_t n = 0;
    ssize_t r;
    char sink[4096];
    while ((r = read(pfd[0], n + 1 < cap ? out + n : sink, n + 1 < cap ? cap - 1 - n : sizeof sink)) > 0)
        if (n + 1 < cap) n += (size_t)r;
    out[n] = 0;
    close(pfd[0]);
    if (rc) return -1;
    int st = 0;
    waitpid(pid, &st, 0);
    return WIFEXITED(st) ? WEXITSTATUS(st) : -1;
}

// nps5_info_mount: the mount point of image in `hdiutil info` text (blocks separated by '=' lines, each with
// "image-path : <path>" and device lines "<dev>\t<type>\t<mount point>"; parseHdiutilInfo in titleimage.go).
// Modifies text.
__attribute__((unused)) static int nps5_info_mount(char *text, const char *image, char *mnt, size_t cap) {
    char real[2048] = "";
    if (!realpath(image, real)) real[0] = 0;
    int match = 0;
    char *save = NULL;
    for (char *line = strtok_r(text, "\n", &save); line; line = strtok_r(NULL, "\n", &save)) {
        if (line[0] == '=') {
            match = 0;
            continue;
        }
        if (!strncmp(line, "image-path", 10)) {
            char *v = strchr(line, ':');
            if (!v) continue;
            v++;
            while (*v == ' ')
                v++;
            size_t l = strlen(v);
            while (l && (v[l - 1] == ' ' || v[l - 1] == '\r' || v[l - 1] == '/'))
                v[--l] = 0;
            match = !strcmp(v, image) || (real[0] && !strcmp(v, real));
            continue;
        }
        if (!match) continue;
        char one[2300];
        snprintf(one, sizeof one, "%s", line);
        if (!nps5_mount_point(one, mnt, cap)) return 0;
    }
    return -1;
}

// nps5_attach mounts image (no Finder window) and returns its mount point; an image that is already mounted gives its
// mount point again. `diskutil image attach --nobrowse` first, `hdiutil attach -nobrowse` (deprecated) when diskutil
// has no image verb or fails, and `hdiutil info` when both fail (an image attached already, busy). NPS5_DISKUTIL /
// NPS5_HDIUTIL replace the tools (tests).
__attribute__((unused)) static int nps5_attach(const char *image, char *mnt, size_t cap) {
    const char *du = getenv("NPS5_DISKUTIL"), *hd = getenv("NPS5_HDIUTIL");
    if (!du || !*du) du = "/usr/sbin/diskutil";
    if (!hd || !*hd) hd = "/usr/bin/hdiutil";
    static char out[262144];
    char *a1[] = {(char *)du, (char *)"image", (char *)"attach", (char *)"--nobrowse", (char *)image, NULL};
    if (!access(du, X_OK) && !nps5_run_capture(a1, out, sizeof out) && !nps5_mount_point(out, mnt, cap)) return 0;
    char *a2[] = {(char *)hd, (char *)"attach", (char *)"-nobrowse", (char *)image, NULL};
    if (!nps5_run_capture(a2, out, sizeof out) && !nps5_mount_point(out, mnt, cap)) return 0;
    char *a3[] = {(char *)hd, (char *)"info", NULL};
    if (!nps5_run_capture(a3, out, sizeof out) && !nps5_info_mount(out, image, mnt, cap)) return 0;
    return -1;
}

// nps5_attach_cached is nps5_attach with a per-process memory (NPS5 Launcher: a list refresh must not run the tools
// again): a mount point is reused while it exists, a failure is remembered until nps5_attach_cache_reset (Reload).
// One caller thread at a time.
#define NPS5_ATTACH_CACHE 64
__attribute__((unused)) static struct {
    char image[1024];
    char mnt[1024];
    int failed;
} nps5_cache[NPS5_ATTACH_CACHE];
__attribute__((unused)) static int nps5_cache_n;
__attribute__((unused)) static void nps5_attach_cache_reset(void) { nps5_cache_n = 0; }
__attribute__((unused)) static int nps5_attach_cached(const char *image, char *mnt, size_t cap) {
    int i = 0;
    for (; i < nps5_cache_n; i++)
        if (!strcmp(nps5_cache[i].image, image)) break;
    if (i < nps5_cache_n) {
        if (nps5_cache[i].failed) return -1;
        if (!access(nps5_cache[i].mnt, F_OK) && strlen(nps5_cache[i].mnt) < cap) {
            strcpy(mnt, nps5_cache[i].mnt);
            return 0;
        }
    } else if (nps5_cache_n < NPS5_ATTACH_CACHE && strlen(image) < sizeof nps5_cache[0].image) {
        i = nps5_cache_n++;
        snprintf(nps5_cache[i].image, sizeof nps5_cache[i].image, "%s", image);
    } else {
        return nps5_attach(image, mnt, cap);
    }
    int rc = nps5_attach(image, mnt, cap);
    nps5_cache[i].failed = rc != 0;
    snprintf(nps5_cache[i].mnt, sizeof nps5_cache[i].mnt, "%s", rc ? "" : mnt);
    return rc;
}

// nps5_fail reports on stderr and, unless NPS5_STUB_NO_ALERT=1 (tests), in a dialog: a double click has no terminal.
__attribute__((unused)) static int nps5_fail(int code, const char *msg) {
    fprintf(stderr, "nps5: %s\n", msg);
    const char *q = getenv("NPS5_STUB_NO_ALERT");
    if (!(q && !strcmp(q, "1"))) {
        char *argv[] = {(char *)"/usr/bin/osascript",
                        (char *)"-e",
                        (char *)"on run argv",
                        (char *)"-e",
                        (char *)"display alert \"nps5\" message (item 1 of argv) as critical",
                        (char *)"-e",
                        (char *)"end run",
                        (char *)msg,
                        NULL};
        pid_t pid;
        if (!posix_spawn(&pid, argv[0], NULL, NULL, argv, environ)) waitpid(pid, NULL, 0);
    }
    return code;
}
#endif
