#!/bin/bash
# End-to-end test of the [physsub] inner split (NPS5_PHYS_SUBSTEP_INNER=1) with the particle-system update wrap
# (nps5_physsub_pupdate_step) on a synthetic program (tests/physsub/t_physinner.c): its world_step / sim_step / pcollide_step /
# pupd are wrapped, the consumers are named by params; the program is translated, built and run (tools/run_sandboxed.sh only)
# with the split off, whole-step, inner, inner without the update wrap (the model before it existed), a system count the drain
# refuses (the own calls keep the frame dt), and with the wrap but without its params (refused: whole-step split). Needs the
# payload SDK and clang (as tools/physsub_test.sh).
#   tools/physinner_test.sh [--timeout SECS]
# Nothing but the arm64 output of this repo's translator is executed.
set -u
export NPS5_AUDIO_NULL="${NPS5_AUDIO_NULL:-1}"
ROOT="$(cd "$(dirname "$0")/.." && pwd)"; B="$ROOT/tests/ps5/build/physinner"; TMO=60
[ "${1:-}" = "--timeout" ] && TMO="$2"
SDK="${PS5_SDK_DIR:-${NPS5_ROOT:?set NPS5_ROOT (see BUILDING.md)}/testbed/bin/ps5-payload-sdk/extracted/ps5-payload-sdk}"
export PATH="${NPS5_BREW_PREFIX:-$(brew --prefix)}/opt/llvm/bin:$PATH"
mkdir -p "$B"
BIN="${PS4RECOMP_BIN:-$B/ps4-recomp}"
[ -n "${PS4RECOMP_BIN:-}" ] || ( cd "$ROOT" && GOFLAGS=-mod=vendor go build -o "$BIN" ./cmd/ps4-recomp ) || { echo "translator build failed"; exit 2; }
elf="$B/t_physinner.elf"
"$SDK/bin/prospero-clang" -O1 -ffp-contract=off -Wno-everything "$ROOT/tests/physsub/t_physinner.c" -o "$elf" 2> "$elf.log" || { echo "ELF build failed, see $elf.log"; exit 2; }
sym() { llvm-nm -S "$elf" | awk -v s="$1" '$4==s {print $1, $2; exit}'; }
fa() { local l; l=$(sym "$1"); [ -n "$l" ] || return; printf '{"name":"%s","addr":"0x%s","size":%d,"shim":"%s","wrap":true}' "$1" "${l% *}" "$((16#${l#* }))" "$2"; }
pa() { local l; l=$(sym "$2"); [ -n "$l" ] || return; printf '{"key":"%s","addr":"0x%s"}' "$1" "${l% *}"; }
W=$(fa world_step nps5_physsub_world_step); S=$(fa sim_step nps5_physsub_sim_step); P=$(fa pcollide_step nps5_physsub_pcollide_step); U=$(fa pupd nps5_physsub_pupdate_step)
T=$(pa physsub.inner.trigger_fn trigger_pts); C=$(pa physsub.inner.contact_fn contact_pts); I=$(pa physsub.inner.pinfo_fn pinfo)
for v in "$W" "$S" "$P" "$U" "$T" "$C" "$I"; do [ -n "$v" ] || { echo "symbols not found"; exit 2; }; done
OFFS='{"key":"physsub.inner.contacts","value":"0x220"},{"key":"physsub.inner.particles","value":"0x88"},{"key":"physsub.inner.pinfo_obj","value":"0x8"},{"key":"physsub.inner.pinfo_flag","value":"0x668"},{"key":"physsub.inner.cfg","value":"0x18"},{"key":"physsub.inner.cfg_pcollide","value":"0xcb"}'
PU='{"key":"physsub.inner.pupd_list","value":"0xd0"},{"key":"physsub.inner.pupd_count","value":"0xd8"}'
# The test program has no GPU back end: the runtime's three AnyPS5/Kyty entry points it references are defined as off here
# (without NPS5_HAVE_ANYPS5_AGC their module is empty, and the native build refuses to stub runtime symbols).
printf '%s\n' 'void *nps5_kyty_lib_handle(void) { return 0; }' '_Bool nps5_kyty_active(void) { return 0; }' 'void nps5_framerate_hotkey(void) {}' > "$B/nogpu.c"
clang -target arm64-apple-darwin -O1 -c "$B/nogpu.c" -o "$B/nogpu.o" || { echo "nogpu stubs failed"; exit 2; }
export NPS5_LDEXTRA="${NPS5_LDEXTRA:-} $B/nogpu.o"
fail=0
build() { # variant table-json
  local d="$B/$1"; rm -rf "$d"; mkdir -p "$d"; printf '%s\n' "$2" > "$d/table.json"
  "$BIN" -compile=false -hle-replace "$d/table.json" -hle-replace-unverified -o "$d/out" "$elf" > "$d/translate.log" 2>&1 || { echo "$1: TRANSLATE-FAIL ($(grep -m1 -iE 'error' "$d/translate.log" | cut -c1-200))"; return 1; }
  "$ROOT/tools/m1_native_build.sh" "$d/out" "$d/native" > "$d/build.log" 2>&1 || { echo "$1: BUILD-FAIL ($(tail -1 "$d/build.log" | cut -c1-150))"; return 1; }
}
check() { # variant mode env grep-stderr expectations...
  local v="$1" mode="$2" env="$3" want="$4"; shift 4; local d="$B/$v"
  ( cd "$d/out" && NPS5_WORKDIR="$B" NPS5_EXTRA_ENV="$env" "$ROOT/tools/run_sandboxed.sh" "$TMO" "$d/native" > "$d/stdout.$mode" 2> "$d/stderr.$mode" ); local rc=$? bad=""
  grep -qx "result=DONE" "$d/stdout.$mode" || bad="no result line (rc=$rc)"
  [ -z "$want" ] || grep -qF "$want" "$d/stderr.$mode" || bad="$bad no stderr line '$want'"
  for kv in "$@"; do
    k=${kv%%=*}; x=${kv#*=}; got=$(sed -n "s/^$k=//p" "$d/stdout.$mode")
    case "$x" in ~*) t=${x#\~}; [ -n "$got" ] && [ $(( got > t ? got - t : t - got )) -le 4 ] || bad="$bad $k=$got(want ~$t)";;
                *) [ "$got" = "$x" ] || bad="$bad $k=$got(want $x)";; esac
  done
  if [ -z "$bad" ]; then echo "$v/$mode: PASS"; else echo "$v/$mode: FAIL$bad $(grep -m1 -E 'FATAL|fault' "$d/stderr.$mode" | cut -c1-160)"; fail=1; fi
}
# 3 frames of 50 ms (world default 25 Hz: 2 steps each) + one 10 ms frame (never split), two systems per world
EQ0="w0_sim_calls=7 w0_sim_sum_us=~160000 w0_pupd_calls=14 w0_pupd_sum_us=~320000 w0_pupd_stale=0 w0_pinfo_calls=7 w0_pinfo_bad=0 w0_trig_calls=7 w0_contact_calls=7 w0_bad=0"
EQ1="w1_sim_calls=7 w1_pc_calls=7 w1_pc_sum_us=~160000 w1_pupd_calls=14 w1_pupd_sum_us=~320000 w1_pupd_stale=0 w1_pinfo_calls=7 w1_pinfo_bad=0 w1_trig_calls=7 w1_contact_calls=7 w1_bad=0"
if build full "{\"name\":\"t_physinner\",\"funcs\":[ $W, $S, $P, $U ],\"params\":[ $T, $C, $I, $OFFS, $PU ]}"; then
  check full off "NPS5_PHYS_SUBSTEP=0" "" w0_sim_calls=4 w0_pupd_calls=8 w0_pupd_sum_us=~320000 w0_pinfo_calls=4 w0_pinfo_bad=0 w1_pc_calls=4 w1_pupd_calls=8 w1_pinfo_bad=0
  # whole-step split: every world call runs everything with dt / 2
  # shellcheck disable=SC2086
  check full whole "NPS5_PHYS_SUBSTEP=1" "" $EQ0 $EQ1
  # inner: the world step runs once per frame; each engine sub-step is followed by its particle updates (dt / 2), and the
  # world step's own update call after the last one runs with dt / 2 too
  # shellcheck disable=SC2086
  check full inner "NPS5_PHYS_SUBSTEP=1 NPS5_PHYS_SUBSTEP_INNER=1" "particle-system update modelled" $EQ0 $EQ1
else fail=1; fi
# the model before the update wrap: the update runs once per frame after the last sub-step, so the contact info of the earlier
# sub-steps sees systems not updated after their step (pinfo_bad = 2 systems x 3 frames)
if build nopupd "{\"name\":\"t_physinner\",\"funcs\":[ $W, $S, $P ],\"params\":[ $T, $C, $I, $OFFS ]}"; then
  check nopupd inner "NPS5_PHYS_SUBSTEP=1 NPS5_PHYS_SUBSTEP_INNER=1" "inner split on" w0_sim_calls=7 w0_pupd_calls=8 w0_pinfo_bad=6 w1_pc_calls=7 w1_pupd_calls=8 w1_pinfo_bad=6
else fail=1; fi
# a count the drain refuses (above 4096): no drained updates, so the world step's own calls keep the frame dt (the model
# before the wrap: stale contact info, but the frame's updates still add up to the frame dt instead of dt / n)
PUR='{"key":"physsub.inner.pupd_list","value":"0xd0"},{"key":"physsub.inner.pupd_count","value":"0xdc"}'
if build refused "{\"name\":\"t_physinner\",\"funcs\":[ $W, $S, $P, $U ],\"params\":[ $T, $C, $I, $OFFS, $PUR ]}"; then
  check refused inner "NPS5_PHYS_SUBSTEP=1 NPS5_PHYS_SUBSTEP_INNER=1" "particle-system update modelled" w0_sim_calls=7 w0_pupd_calls=8 w0_pupd_sum_us=~320000 w0_pinfo_bad=6 w1_pc_calls=7 w1_pupd_calls=8 w1_pupd_sum_us=~320000 w1_pinfo_bad=6
else fail=1; fi
# the update wrap bound without its params: the inner split refuses (whole-step split kept), so nothing is modelled wrongly
if build noparams "{\"name\":\"t_physinner\",\"funcs\":[ $W, $S, $P, $U ],\"params\":[ $T, $C, $I, $OFFS ]}"; then
  # shellcheck disable=SC2086
  check noparams inner "NPS5_PHYS_SUBSTEP=1 NPS5_PHYS_SUBSTEP_INNER=1" "needs the physsub.inner.* params" $EQ0 $EQ1
else fail=1; fi
exit $fail
