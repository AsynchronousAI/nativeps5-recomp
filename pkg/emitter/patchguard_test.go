package emitter

import (
	"strings"
	"testing"

	"ps4-recomp/pkg/disasm"
	"ps4-recomp/pkg/lifter"
)

// Synthetic image, the two site shapes: a guarded conditional branch (vucomiss xmm6, xmm7 ; jb +0x13a
// at 0x7004, guarding a path that dereferences r15) and an override on an add (add r14d, [rbx+0x8] at 0x8000).
var guardImg = map[uint64][]byte{
	0x7000: {0xc5, 0xf8, 0x2e, 0xf7, 0x0f, 0x82, 0x3a, 0x01, 0x00, 0x00},
	0x8000: {0x44, 0x03, 0x73, 0x08},
}

func guardTestEmitter() *AsmEmitter {
	e := replTestEmitter(guardImg, nil, nil)
	e.lifter = lifter.NewArm64LifterMode(nil, lifter.AddrBase)
	return e
}

func guardProfile(ps ...Patch) *PatchProfile {
	return &PatchProfile{TitleID: "TEST00001", Builds: []PatchBuild{{Version: "01.019", Patches: ps}}}
}

func guardPatch() Patch {
	return Patch{Key: "null_guard", Title: "NULL guard", On: "On", Off: "Off", Default: true,
		Sites: []PatchSite{{Addr: "0x7004", Bytes: "0f823a010000", Op: PatchBranchNeverIfZero, Reg: "r15"}}}
}

func levelPatch() Patch {
	return Patch{Key: "level", Title: "Level", Description: "d", DefaultOption: "fixed",
		Options: []PatchOption{{Name: "game", Label: "Game"}, {Name: "fixed", Label: "Fixed"}},
		Sites:   []PatchSite{{Addr: "0x8000", Bytes: "44037308", Op: PatchOverride, KeepNegative: true, Values: []string{"keep", "0"}}}}
}

func TestPatchGuardAndAddOverrideBind(t *testing.T) {
	e := guardTestEmitter()
	rep, err := applyChoice(e, guardProfile(guardPatch(), levelPatch()), guardImg)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Sites != 2 {
		t.Errorf("report %+v", rep)
	}
	g, o := e.patch.sites[0x7004+replBias], e.patch.sites[0x8000+replBias]
	if g.value || g.always || g.guard != "x15" || string(g.fact()) != "PP0,false,x15;" {
		t.Errorf("guard site %+v fact %q", g, g.fact())
	}
	if !o.value || o.kind != lifter.PatchValueOverride || !o.keepNeg || len(o.vals) != 2 || o.vals[0] != lifter.PatchOverrideKeep || o.vals[1] != 0 {
		t.Errorf("override site %+v", o)
	}
	// An unguarded branch site keeps its old fact (chunk hashes of existing profiles do not move).
	if f := (patchSiteBound{slot: 3, always: true}).fact(); string(f) != "PP3,true;" {
		t.Errorf("plain branch fact %q", f)
	}
	// The lowering of the add ends with the slot test and the register replacement.
	inst, err := disasm.Decode(guardImg[0x8000])
	if err != nil {
		t.Fatal(err)
	}
	lines, err := e.lifter.LiftInstructionToBuf(disasm.Instruction{Address: 0x8000 + replBias, Inst: inst}, 0x8004+replBias, nil, nil)
	if err != nil || !linesMention(lines, lifter.PatchValuesSymbol) || !linesMention(lines, "tbnz w14, #31") || !linesMention(lines, "mov w14, w16") {
		t.Errorf("lowering of the add site: %v\n%s", err, strings.Join(lines, "\n"))
	}
}

func TestPatchGuardAndAddOverrideRefusals(t *testing.T) {
	cases := []struct {
		name string
		ps   []Patch
		want string
	}{
		{"guard without reg", []Patch{func() Patch { p := guardPatch(); p.Sites[0].Reg = ""; return p }()}, "not a 64-bit general-purpose register"},
		{"guard on a 32-bit reg", []Patch{func() Patch { p := guardPatch(); p.Sites[0].Reg = "r15d"; return p }()}, "not a 64-bit general-purpose register"},
		{"reg on branch-always", []Patch{func() Patch { p := guardPatch(); p.Sites[0].Op = PatchBranchAlways; return p }()}, "reg at 0x7004 is for a branch-never-if-zero site"},
		{"guard on a non-branch", []Patch{func() Patch {
			p := guardPatch()
			p.Sites[0] = PatchSite{Addr: "0x7000", Bytes: "c5f82ef7", Op: PatchBranchNeverIfZero, Reg: "r15"}
			return p
		}()}, "not a relative conditional branch"},
		{"add without keep_negative", []Patch{func() Patch { p := levelPatch(); p.Sites[0].KeepNegative = false; return p }()}, "needs keep_negative"},
		{"add with a negative value", []Patch{func() Patch { p := levelPatch(); p.Sites[0].Values = []string{"keep", "0x80000000"}; return p }()}, "below 2^31"},
	}
	for _, c := range cases {
		_, err := applyChoice(guardTestEmitter(), guardProfile(c.ps...), guardImg)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", c.name, err, c.want)
		}
	}
}
