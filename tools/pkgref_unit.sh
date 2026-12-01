#!/bin/bash
# Host unit test of package-backed files (tests/pkgref/pkgref_unit.c): "nps5pkgref/1" stubs served by a helper over a
# pipe, through ps4_vfs, mmap copy-in, AMPR and directory listings. Always runs against the fake helper
# tests/pkgref/fake_pkgfsd.py (protocol v1); with NPS5_PKGFSD_TEST_BIN=<nps5-pkgfsd binary> it also runs against the real
# helper on a package built by `nps5-pkgfsd make-fixture` (otherwise: one SKIP line). Then the stub tool's own test
# (tests/pkgref/pkgref_stubs_test.py). Native arm64 only; no game data.
set -u
ROOT="$(cd "$(dirname "$0")/.." && pwd)"; cd "$ROOT"
R=pkg/runtime
OUT="${TMPDIR:-/tmp}/pkgref_unit.$$"
INC=$(find $R -type d | sed 's/^/-I/' | tr '\n' ' ')
FL="-O1 -g -Wall -Wextra -Wno-unused-parameter -Wno-unused-function -Wno-unused-variable -DRECOMP_ARM64_ASM=1 $INC"
SRC="tests/pkgref/pkgref_unit.c $R/modules/libSceAvPlayer/avplayer_segio.c $R/kernel/vfs/nps5_segfile.c $R/kernel/vfs/nps5_pkgref.c $R/kernel/vfs/ps4_vfs.c $R/kernel/vfs/ps4_pak.c $R/kernel/syscalls/ps4_syscalls.c $R/kernel/aio/ps4_aio.c $R/modules/libSceAmpr/nps5_ampr.c $R/kernel/equeue/ps4_equeue.c $R/core/ps4_sfo.c"
# warnings: only for the files this change owns (the rest of the runtime is built with -Wno-everything by its own tests)
clang -fsyntax-only -Wall -Wextra -Wno-unused-parameter -DRECOMP_ARM64_ASM=1 $INC $R/kernel/vfs/nps5_pkgref.c $R/kernel/vfs/nps5_segfile.c $R/modules/libSceAvPlayer/avplayer_segio.c || exit 1
clang -O1 -g -Wno-everything -DRECOMP_ARM64_ASM=1 $INC $SRC -o "$OUT" 2> "$OUT.err"; rc=$?
if [ $rc -ne 0 ]; then
  grep '^  "_' "$OUT.err" | sort -u | sed -E 's/^  "_([^"]+)".*/\1/' | awk '/^g_/{print "long long " $1 "[64];"; next} {print "long long " $1 "(void){return 0;}"}' > "$OUT.stubs.c"
  if [ -s "$OUT.stubs.c" ]; then clang -O1 -g -Wno-everything -DRECOMP_ARM64_ASM=1 $INC $SRC "$OUT.stubs.c" -o "$OUT" 2> "$OUT.err2"; rc=$?; else cp "$OUT.err" "$OUT.err2"; fi
  [ $rc -ne 0 ] && head -30 "$OUT.err2"
fi
T="${TMPDIR:-/tmp}"
if [ $rc -eq 0 ]; then PKGREF_TMP="$T" "$OUT" fake "$ROOT/tests/pkgref/fake_pkgfsd.py"; rc=$?; fi
if [ $rc -eq 0 ]; then
  BIN="${NPS5_PKGFSD_TEST_BIN:-}"
  if [ -n "$BIN" ] && [ -x "$BIN" ]; then
    FX="$T/pkgref_fixture.$$.pkg"
    "$BIN" make-fixture "$FX" >/dev/null && PKGREF_TMP="$T" "$OUT" real "$BIN" "$FX"; rc=$?
    rm -f "$FX"
  else
    echo "SKIP pkgref_unit real helper: NPS5_PKGFSD_TEST_BIN not set or not executable"
  fi
fi
if [ $rc -eq 0 ]; then python3 -I tests/pkgref/pkgref_stubs_test.py; rc=$?; fi
rm -rf "$OUT" "$OUT".*; exit $rc
