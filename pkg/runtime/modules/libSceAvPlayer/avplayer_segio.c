// SPDX-License-Identifier: GPL-2.0-or-later
// See avplayer_segio.h.
#include "avplayer_segio.h"
#include "nps5_segfile.h"

#include <stdio.h>
#include <stdlib.h>
#include <sys/stat.h>

struct nps5_segio {
    nps5_segfile *f;
    uint64_t pos, size;
};

nps5_segio *nps5_segio_open(const char *host) {
    struct stat st;
    if (!host || !host[0] || stat(host, &st) == 0) return NULL;
    nps5_segfile *f = nps5_segfile_lookup(host);
    if (!f) return NULL;
    nps5_segio *s = (nps5_segio *)calloc(1, sizeof *s);
    if (!s) return NULL;
    s->f = f;
    s->size = nps5_segfile_size(f);
    return s;
}

int nps5_segio_read(nps5_segio *s, uint8_t *buf, int n) {
    if (!s || n < 0) return -1;
    if (n == 0 || s->pos >= s->size) return 0;
    if ((uint64_t)n > s->size - s->pos) n = (int)(s->size - s->pos);
    const ssize_t r = nps5_segfile_pread(s->f, buf, (size_t)n, s->pos, NULL);
    if (r < 0) return -1;
    s->pos += (uint64_t)r;
    return (int)r;
}

int64_t nps5_segio_seek(nps5_segio *s, int64_t off, int whence) {
    if (!s) return -1;
    if (whence & NPS5_SEGIO_SIZE) return (int64_t)s->size;
    int64_t base;
    switch (whence & 0xffff) {
        case SEEK_SET: base = 0; break;
        case SEEK_CUR: base = (int64_t)s->pos; break;
        case SEEK_END: base = (int64_t)s->size; break;
        default: return -1;
    }
    if ((off > 0 && base > INT64_MAX - off) || base + off < 0) return -1;
    s->pos = (uint64_t)(base + off);
    return (int64_t)s->pos;
}

uint64_t nps5_segio_size(const nps5_segio *s) { return s ? s->size : 0; }

void nps5_segio_close(nps5_segio *s) { free(s); }
