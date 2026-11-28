// SPDX-License-Identifier: GPL-2.0-or-later
//
// Helper-process pool for package-backed files: see nps5_pkgref.h.
#include "nps5_pkgref.h"

#include <errno.h>
#include <fcntl.h>
#include <pthread.h>
#include <signal.h>
#include <spawn.h>
#include <stdatomic.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/types.h>
#include <sys/wait.h>
#include <time.h>
#include <unistd.h>

extern char **environ;

#define PR_MAX_PROCS 8
#define PR_DEF_PROCS 2
#define PR_LINE_MAX 4096 // protocol: request lines are at most 4096 bytes, replies are short
#define PR_MAX_READ_CAP (4u << 20)
#define PR_ERR_LOG_MAX 20

typedef struct {
    pthread_mutex_t mu;
    pid_t pid; // 0 = not running
    int to_fd, from_fd; // our ends: requests out, replies in
    int restarts; // restart attempts used (one allowed after a death)
    int dead; // permanently failed
    size_t max_read;
    unsigned char *bounce; // private host buffer for payloads, max_read bytes
    char rb[PR_LINE_MAX + 64]; // reply read buffer
    size_t rpos, rlen;
} Helper;

static Helper g_h[PR_MAX_PROCS];
static int g_nprocs;
static pthread_mutex_t g_init_mu = PTHREAD_MUTEX_INITIALIZER;
static int g_inited;
static int g_atexit;
static _Atomic unsigned g_rr;
static _Atomic int g_err_logged;

static int env_set(const char *k) {
    const char *e = getenv(k);
    return e && *e;
}

int nps5_pkgref_enabled(void) { return env_set("NPS5_PKG") && env_set("NPS5_PKGFSD"); }

static void init_pool(void) { // g_init_mu held
    if (g_inited) return;
    const char *e = getenv("NPS5_PKGFSD_PROCS");
    int n = e ? atoi(e) : PR_DEF_PROCS;
    if (n < 1) n = PR_DEF_PROCS;
    if (n > PR_MAX_PROCS) n = PR_MAX_PROCS;
    g_nprocs = n;
    for (int i = 0; i < PR_MAX_PROCS; i++) {
        memset(&g_h[i], 0, sizeof g_h[i]);
        pthread_mutex_init(&g_h[i].mu, NULL);
        g_h[i].to_fd = g_h[i].from_fd = -1;
    }
    g_inited = 1;
}

// ---- low-level pipe I/O -------------------------------------------------------------------------------------------

static int write_full(Helper *h, const char *p, size_t n) {
    while (n) {
#ifndef F_SETNOSIGPIPE
        sigset_t b, old;
        sigemptyset(&b);
        sigaddset(&b, SIGPIPE);
        pthread_sigmask(SIG_BLOCK, &b, &old);
#endif
        const ssize_t w = write(h->to_fd, p, n);
        const int e = errno;
#ifndef F_SETNOSIGPIPE
        if (w < 0 && e == EPIPE) { // swallow the SIGPIPE we caused (blocked, so pending on this thread)
            struct timespec z = {0, 0};
            sigtimedwait(&b, NULL, &z);
        }
        pthread_sigmask(SIG_SETMASK, &old, NULL);
#endif
        if (w < 0) {
            if (e == EINTR) continue;
            return -1;
        }
        p += w;
        n -= (size_t)w;
    }
    return 0;
}

// Fills the reply buffer with at least one more byte. 0 ok, -1 EOF/error.
static int fill(Helper *h) {
    for (;;) {
        const ssize_t r = read(h->from_fd, h->rb, sizeof h->rb);
        if (r < 0 && errno == EINTR) continue;
        if (r <= 0) return -1;
        h->rpos = 0;
        h->rlen = (size_t)r;
        return 0;
    }
}

// One reply line (without the newline) into <out>. 0 ok, -1 failure (EOF, error, line too long).
static int read_line(Helper *h, char *out, size_t cap) {
    size_t n = 0;
    for (;;) {
        if (h->rpos == h->rlen && fill(h) != 0) return -1;
        const char c = h->rb[h->rpos++];
        if (c == '\n') {
            out[n] = 0;
            return 0;
        }
        if (n + 1 >= cap) return -1;
        out[n++] = c;
    }
}

// Exactly <n> payload bytes into private memory <dst>. 0 ok, -1 failure.
static int read_exact(Helper *h, unsigned char *dst, size_t n) {
    while (n) {
        if (h->rpos < h->rlen) {
            size_t k = h->rlen - h->rpos;
            if (k > n) k = n;
            memcpy(dst, h->rb + h->rpos, k);
            h->rpos += k;
            dst += k;
            n -= k;
            continue;
        }
        const ssize_t r = read(h->from_fd, dst, n); // straight into the (host private) destination
        if (r < 0 && errno == EINTR) continue;
        if (r <= 0) return -1;
        dst += r;
        n -= (size_t)r;
    }
    return 0;
}

static int request(Helper *h, const char *line) { // one request line, newline appended here
    char b[PR_LINE_MAX + 2];
    const size_t n = strlen(line);
    if (n > PR_LINE_MAX - 1) return -1;
    memcpy(b, line, n);
    b[n] = '\n';
    return write_full(h, b, n + 1);
}

// ---- process management -------------------------------------------------------------------------------------------

static void reap(Helper *h, int hard) { // closes our ends, ends and reaps the child. mu held (or exit)
    if (h->to_fd >= 0) close(h->to_fd);
    if (h->from_fd >= 0) close(h->from_fd);
    h->to_fd = h->from_fd = -1;
    if (h->pid > 0) {
        int st;
        if (!hard) { // it exits on stdin EOF: give it a moment
            for (int i = 0; i < 40; i++) {
                if (waitpid(h->pid, &st, WNOHANG) != 0) {
                    h->pid = 0;
                    break;
                }
                struct timespec ts = {0, 5 * 1000 * 1000};
                nanosleep(&ts, NULL);
            }
        }
        if (h->pid > 0) {
            kill(h->pid, SIGKILL);
            while (waitpid(h->pid, &st, 0) < 0 && errno == EINTR) {
            }
        }
        h->pid = 0;
    }
    h->rpos = h->rlen = 0;
}

static int keepfd(int fd) { // above 2 and close-on-exec
    const int n = fcntl(fd, F_DUPFD_CLOEXEC, 3);
    close(fd);
    return n;
}

static int spawn_helper(Helper *h) {
    int in[2], out[2];
    if (pipe(in) != 0) return -1;
    if (pipe(out) != 0) {
        close(in[0]);
        close(in[1]);
        return -1;
    }
    in[0] = keepfd(in[0]);
    in[1] = keepfd(in[1]);
    out[0] = keepfd(out[0]);
    out[1] = keepfd(out[1]);
    if (in[0] < 0 || in[1] < 0 || out[0] < 0 || out[1] < 0) {
        close(in[0]), close(in[1]), close(out[0]), close(out[1]);
        return -1;
    }
    const char *bin = getenv("NPS5_PKGFSD");
    const char *pkg = getenv("NPS5_PKG");
    const char *cdir = getenv("NPS5_PKG_CACHE_DIR");
    const char *cmib = getenv("NPS5_PKG_CACHE_MIB");
    char *argv[10];
    int ac = 0;
    argv[ac++] = (char *)bin;
    argv[ac++] = "serve";
    argv[ac++] = (char *)pkg;
    if (cdir && *cdir) {
        argv[ac++] = "--cache-dir";
        argv[ac++] = (char *)cdir;
    }
    if (cmib && *cmib) {
        argv[ac++] = "--cache-mib";
        argv[ac++] = (char *)cmib;
    }
    argv[ac] = NULL;
    posix_spawn_file_actions_t fa;
    posix_spawn_file_actions_init(&fa);
    posix_spawn_file_actions_adddup2(&fa, in[0], 0);
    posix_spawn_file_actions_adddup2(&fa, out[1], 1);
    pid_t pid = 0;
    const int rc = posix_spawn(&pid, bin, &fa, NULL, argv, environ);
    posix_spawn_file_actions_destroy(&fa);
    close(in[0]);
    close(out[1]);
    if (rc != 0) {
        close(in[1]);
        close(out[0]);
        fprintf(stderr, "[vfs] pkgref: cannot start the helper (%s)\n", strerror(rc));
        return -1;
    }
#ifdef F_SETNOSIGPIPE
    fcntl(in[1], F_SETNOSIGPIPE, 1);
#endif
    h->pid = pid;
    h->to_fd = in[1];
    h->from_fd = out[0];
    h->rpos = h->rlen = 0;
    return 0;
}

static void at_exit_shutdown(void) { nps5_pkgref_shutdown(); }

static const char *find_kv(const char *s, const char *key) { // " key=" in a reply
    const size_t kl = strlen(key);
    for (const char *p = s; (p = strstr(p, key)) != NULL; p += kl)
        if ((p == s || p[-1] == ' ') && p[kl] == '=') return p + kl + 1;
    return NULL;
}

// Starts the child and does the hello. mu held. 0 ok.
static int start_locked(Helper *h) {
    if (spawn_helper(h) != 0) return -1;
    char line[PR_LINE_MAX];
    line[0] = 0;
    if (request(h, "hello") != 0 || read_line(h, line, sizeof line) != 0 || strncmp(line, "ok ", 3) != 0) {
        fprintf(stderr, "[vfs] pkgref: helper did not answer hello%s%.200s\n", line[0] ? ": " : "",
                line[0] ? line : "");
        reap(h, 1);
        return -1;
    }
    const char *pv = find_kv(line, "proto");
    const char *mr = find_kv(line, "max_read");
    if (!pv || atoi(pv) != 1 || !mr) {
        fprintf(stderr, "[vfs] pkgref: helper speaks another protocol: not used\n");
        reap(h, 1);
        return -1;
    }
    unsigned long long m = strtoull(mr, NULL, 10);
    if (m < 1) m = 1;
    if (m > PR_MAX_READ_CAP) m = PR_MAX_READ_CAP;
    if (!h->bounce || h->max_read != m) {
        free(h->bounce);
        h->bounce = (unsigned char *)malloc((size_t)m);
        if (!h->bounce) {
            reap(h, 1);
            return -1;
        }
    }
    h->max_read = (size_t)m;
    if (!g_atexit) {
        g_atexit = 1;
        atexit(at_exit_shutdown);
    }
    return 0;
}

// Makes sure the helper runs (lazy start, one restart after a death). mu held. 0 ok.
static int ensure_locked(Helper *h) {
    if (h->dead) return -1;
    if (h->pid > 0) return 0;
    const int first = (h->restarts == 0 && h->max_read == 0);
    if (!first) {
        if (h->restarts >= 1) {
            h->dead = 1;
            return -1;
        }
        h->restarts++;
    }
    if (start_locked(h) != 0) {
        h->dead = 1;
        return -1;
    }
    return 0;
}

static void fail_locked(Helper *h, const char *why) { // the helper is gone or confused: drop it
    fprintf(stderr, "[vfs] pkgref: helper failed (%s)%s\n", why,
            h->restarts < 1 ? ", restarting on the next read" : ": no more restarts");
    reap(h, 1);
}

static void note_err(const char *line) {
    if (atomic_fetch_add(&g_err_logged, 1) < PR_ERR_LOG_MAX)
        fprintf(stderr, "[vfs] pkgref: helper replied: %.200s\n", line);
}

static Helper *acquire_helper(void) {
    pthread_mutex_lock(&g_init_mu);
    init_pool();
    pthread_mutex_unlock(&g_init_mu);
    for (int i = 0; i < g_nprocs; i++) {
        Helper *h = &g_h[i];
        if (pthread_mutex_trylock(&h->mu) != 0) continue;
        if (h->dead && !(h->pid > 0)) {
            pthread_mutex_unlock(&h->mu);
            continue;
        }
        return h;
    }
    for (int tries = 0; tries < g_nprocs; tries++) { // all busy or dead: wait on one that is alive
        Helper *h = &g_h[atomic_fetch_add(&g_rr, 1) % (unsigned)g_nprocs];
        pthread_mutex_lock(&h->mu);
        if (!h->dead) return h;
        pthread_mutex_unlock(&h->mu);
    }
    return NULL;
}

// ---- API ----------------------------------------------------------------------------------------------------------

int nps5_pkgref_open(const char *pkg_path, uint64_t want_size) {
    if (!nps5_pkgref_enabled() || !pkg_path || !*pkg_path || strlen(pkg_path) > PR_LINE_MAX - 16) return -1;
    for (const char *p = pkg_path; *p; p++)
        if ((unsigned char)*p < 0x20 || *p == 0x7f) return -1;
    Helper *h = acquire_helper();
    if (!h) return -1;
    int id = -1;
    char req[PR_LINE_MAX + 8], line[PR_LINE_MAX];
    if (ensure_locked(h) == 0) {
        snprintf(req, sizeof req, "open %s", pkg_path);
        if (request(h, req) != 0 || read_line(h, line, sizeof line) != 0) {
            fail_locked(h, "open");
        } else if (strncmp(line, "ok ", 3) != 0) {
            note_err(line);
        } else {
            char *e1;
            const unsigned long long fid = strtoull(line + 3, &e1, 10);
            const unsigned long long sz = (*e1 == ' ') ? strtoull(e1 + 1, NULL, 10) : ~0ull;
            if (e1 == line + 3 || fid > 0x7fffffffull) {
                note_err("malformed open reply");
            } else if (sz != want_size) {
                fprintf(stderr, "[vfs] pkgref: size in the package (%llu) differs from the manifest (%llu): not used\n",
                        sz, (unsigned long long)want_size);
            } else {
                id = (int)fid;
            }
        }
    }
    pthread_mutex_unlock(&h->mu);
    return id;
}

ssize_t nps5_pkgref_read(int id, void *buf, size_t n, uint64_t off) {
    if (n == 0) return 0;
    if (id < 0 || !nps5_pkgref_enabled()) {
        errno = EIO;
        return -1;
    }
    Helper *h = acquire_helper();
    if (!h) {
        errno = EIO;
        return -1;
    }
    ssize_t res = -1;
    if (ensure_locked(h) == 0) {
        const size_t want = n < h->max_read ? n : h->max_read;
        char req[96], line[PR_LINE_MAX];
        snprintf(req, sizeof req, "read %d %llu %zu", id, (unsigned long long)off, want);
        if (request(h, req) != 0 || read_line(h, line, sizeof line) != 0) {
            fail_locked(h, "no reply");
        } else if (strncmp(line, "ok ", 3) != 0) {
            note_err(line);
        } else {
            char *e1;
            errno = 0;
            const unsigned long long got = strtoull(line + 3, &e1, 10);
            if (e1 == line + 3 || errno || got > want) { // never trust a count beyond what we asked for
                fail_locked(h, "bad read count");
            } else if (read_exact(h, h->bounce, (size_t)got) != 0) {
                fail_locked(h, "short payload");
            } else {
                memcpy(buf, h->bounce,
                       (size_t)got); // user-space copy: a write-watched guest page faults into our handler
                res = (ssize_t)got;
            }
        }
    }
    pthread_mutex_unlock(&h->mu);
    if (res < 0) errno = EIO;
    return res;
}

void nps5_pkgref_shutdown(void) {
    pthread_mutex_lock(&g_init_mu);
    if (g_inited) {
        for (int i = 0; i < PR_MAX_PROCS; i++) {
            Helper *h = &g_h[i];
            if (h->pid > 0 || h->to_fd >= 0) reap(h, 0);
            free(h->bounce);
            h->bounce = NULL;
        }
        g_inited = 0;
        atomic_store(&g_err_logged, 0);
    }
    pthread_mutex_unlock(&g_init_mu);
}
