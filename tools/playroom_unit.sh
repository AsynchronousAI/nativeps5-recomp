#!/bin/bash
# Host test of the [timestep] shims (nps5_timestep.c) and the PS5 language parameter id (ps4_system_service.c):
# tests/playroom/playroom_unit.c. Native arm64 only; no guest code runs.
set -eu
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
R="$ROOT/pkg/runtime"
T="$(mktemp -d)"; trap 'rm -rf "$T"' EXIT
clang -O1 -g -Wall -Wno-unused-function -I"$R/core" -I"$R/modules/libSceUeMalloc" -I"$R/modules/libSceAnyPS5" -I"$R/modules/libSceSystemService" \
  "$ROOT/tests/playroom/playroom_unit.c" "$R/modules/libSceSystemService/ps4_system_service.c" -lpthread \
  -Wl,-undefined,dynamic_lookup -o "$T/playroom_unit"
"$T/playroom_unit"
