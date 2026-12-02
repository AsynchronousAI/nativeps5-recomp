#!/bin/bash
# Host test of the [physsub] live physics mode logic (tests/physsub/physlive_unit.c; NPS5_PHYS_LIVE_KEY).
set -eu
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
T="$(mktemp -d)"; trap 'rm -rf "$T"' EXIT
clang -O1 -Wall "$ROOT/tests/physsub/physlive_unit.c" -lm -o "$T/pl" && "$T/pl"
