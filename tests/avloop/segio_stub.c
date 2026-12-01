// SPDX-License-Identifier: GPL-2.0-or-later
// avloop_unit: the clip is a plain host file, never a package-backed (segmented) one, so the segmented-file
// reader of avplayer_segio.c is not linked; open says "not a segmented file" and AvPlayer opens the path itself.
#include "avplayer_segio.h"

#include <stddef.h>

nps5_segio *nps5_segio_open(const char *host) {
    (void)host;
    return NULL;
}
int nps5_segio_read(nps5_segio *s, uint8_t *buf, int n) {
    (void)s, (void)buf, (void)n;
    return -1;
}
int64_t nps5_segio_seek(nps5_segio *s, int64_t off, int whence) {
    (void)s, (void)off, (void)whence;
    return -1;
}
uint64_t nps5_segio_size(const nps5_segio *s) {
    (void)s;
    return 0;
}
void nps5_segio_close(nps5_segio *s) { (void)s; }
