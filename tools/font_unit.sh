#!/bin/bash
# Host test of the libSceFont glyph API and the writing letter step (tests/font/font_glyph_unit.c). Needs FreeType
# (Homebrew freetype) and a system TrueType font; skips (exit 0) when FreeType is not installed. No game, no GPU.
set -eu
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
R="$ROOT/pkg/runtime"
FT_CFLAGS=$(pkg-config --cflags freetype2 2>/dev/null || true); FT_LIBS=$(pkg-config --libs freetype2 2>/dev/null || true)
[ -n "$FT_LIBS" ] || { echo "font_unit: SKIP (no FreeType: brew install freetype)"; exit 0; }
T="$(mktemp -d)"; trap 'rm -rf "$T"' EXIT
# shellcheck disable=SC2086
clang -O1 -g -Wall -Wno-unused-function -Wno-unused-variable -Wno-unused-but-set-variable -I"$R/core" -I"$R/modules/libSceFont" -I"$R/kernel/vfs" \
  $FT_CFLAGS "$ROOT/tests/font/font_glyph_unit.c" $FT_LIBS -lpthread -Wl,-undefined,dynamic_lookup -o "$T/font_unit"
"$T/font_unit"
