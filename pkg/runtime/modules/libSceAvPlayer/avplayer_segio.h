// SPDX-License-Identifier: GPL-2.0-or-later
//
// Movie files the VFS presents from a segmented file or a package (kernel/vfs/nps5_segfile.h: <name>.nps5seg/ with an
// "nps5seg/1" or "nps5pkgref/1" manifest) have no plain host file, so FFmpeg cannot open them by path. AvPlayer then
// reads them through these callbacks (an FFmpeg custom AVIOContext): sequential reads and seeks on the logical file.
#pragma once
#include <stdint.h>

#ifdef __cplusplus
extern "C" {
#endif

#define NPS5_SEGIO_SIZE 0x10000 // the whence of a size query (FFmpeg's AVSEEK_SIZE)

typedef struct nps5_segio nps5_segio;

// The segmented/package-backed file at host path <host>, or NULL when <host> is a plain file (FFmpeg opens it by path)
// or no such file is presented. The handle is freed by nps5_segio_close.
nps5_segio *nps5_segio_open(const char *host);
// Up to <n> bytes at the current position: bytes read, 0 at the end of the file, -1 on a read error.
int nps5_segio_read(nps5_segio *s, uint8_t *buf, int n);
// SEEK_SET / SEEK_CUR / SEEK_END (any flag bits above NPS5_SEGIO_SIZE ignored) -> the new position; NPS5_SEGIO_SIZE ->
// the file size; -1 for a negative target or an unknown whence. A position past the end is allowed (reads return 0).
int64_t nps5_segio_seek(nps5_segio *s, int64_t off, int whence);
uint64_t nps5_segio_size(const nps5_segio *s);
void nps5_segio_close(nps5_segio *s);

#ifdef __cplusplus
}
#endif
