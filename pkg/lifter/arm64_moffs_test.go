package lifter

// The moffs MOV forms (opcodes A0-A3) are the only x86-64 instructions that carry a 64-bit
// absolute address: one operand is the accumulator and the other is an offset encoded in the
// instruction, with no ModRM byte, so no base register and no index take part. A REX prefix
// selects the operand size (A0/A2 byte, 66-prefixed A1/A3 word, A1/A3 dword, REX.W A1/A3 qword);
// it does not move the accumulator to R8-R15. In 64-bit mode the offset is 8 bytes wide whatever
// operand size the MOV has - `mov eax, [abs]` consumes 8 offset bytes too - so the address is the
// unsigned offset, including the values a 32-bit Disp cannot carry. With the address-size prefix
// (0x67) the offset is 4 bytes wide and the instruction keeps trapping, as does GS.
//
// Every encoding here is hand-written synthetic x86, cross-checked against nasm, ndisasm and
// llvm-mc when the lowering was written. The execution test runs the same bytes against x86-64
// under Rosetta 2. Nothing comes from a title.

import (
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"ps4-recomp/pkg/disasm"

	"golang.org/x/arch/x86/x86asm"
)

// moffsOff is addr as 8 little-endian bytes.
func moffsOff(addr uint64) string {
	var b strings.Builder
	for i := 0; i < 8; i++ {
		fmt.Fprintf(&b, "%02x", (addr>>(8*i))&0xff)
	}
	return b.String()
}

// moffsEnc is one moffs MOV: prefix bytes, opcode, and the address as 8 little-endian bytes.
func moffsEnc(op byte, prefixes string, addr uint64) string {
	return prefixes + fmt.Sprintf("%02x", op) + moffsOff(addr)
}

// TestMoffsDecodeShape checks, on synthetic encodings, the decoder facts the lowering relies on:
// the opcode byte, the operand size each prefix selects, the 8-byte width of the offset in 64-bit
// mode, the accumulator on the accumulator side, and that x86asm reports the operand with no
// base, no index and no scale. It also checks which forms moffsAbsolute claims.
func TestMoffsDecodeShape(t *testing.T) {
	const hi = 0x9122334455667788 // beyond int32 and beyond 2^32, bit 63 set
	const arena = 0x123456000     // beyond 2^32, the shape a guest global has
	cases := []struct {
		name  string
		hex   string
		op    byte
		data  int // DataSize, bits
		mem   int // MemBytes, 0 for the forms with no memory operand
		reg   x86asm.Reg
		addr  uint64
		claim bool // moffsAbsolute must claim it
	}{
		{"mov rax,[moffs64]", "48a1" + moffsOff(arena), 0xa1, 64, 8, x86asm.RAX, arena, true},
		{"mov rax,[moffs64] hi", "48a1" + moffsOff(hi), 0xa1, 64, 8, x86asm.RAX, hi, true},
		{"mov [moffs64],rax", "48a3" + moffsOff(arena), 0xa3, 64, 8, x86asm.RAX, arena, true},
		{"mov [moffs64],rax hi", "48a3" + moffsOff(hi), 0xa3, 64, 8, x86asm.RAX, hi, true},
		{"mov rax,[moffs64] REX.WB", "49a1" + moffsOff(arena), 0xa1, 64, 8, x86asm.RAX, arena, true},
		{"mov [moffs64],rax REX.WB", "49a3" + moffsOff(arena), 0xa3, 64, 8, x86asm.RAX, arena, true},
		{"mov rax,[moffs64] REX.WR", "4ca1" + moffsOff(arena), 0xa1, 64, 8, x86asm.RAX, arena, true},
		{"mov [moffs64],rax REX.WRB", "4da3" + moffsOff(arena), 0xa3, 64, 8, x86asm.RAX, arena, true},
		{"mov eax,[moffs]", "a1" + moffsOff(arena), 0xa1, 32, 4, x86asm.EAX, arena, true},
		{"mov [moffs],eax", "a3" + moffsOff(arena), 0xa3, 32, 4, x86asm.EAX, arena, true},
		{"mov eax,[moffs] REX.B", "41a1" + moffsOff(arena), 0xa1, 32, 4, x86asm.EAX, arena, true},
		{"mov [moffs],eax REX.B", "41a3" + moffsOff(arena), 0xa3, 32, 4, x86asm.EAX, arena, true},
		{"mov ax,[moffs]", "66a1" + moffsOff(arena), 0xa1, 16, 2, x86asm.AX, arena, true},
		{"mov [moffs],ax", "66a3" + moffsOff(arena), 0xa3, 16, 2, x86asm.AX, arena, true},
		{"mov al,[moffs]", "a0" + moffsOff(arena), 0xa0, 32, 1, x86asm.AL, arena, true},
		{"mov [moffs],al", "a2" + moffsOff(arena), 0xa2, 32, 1, x86asm.AL, arena, true},
		{"mov rax,fs:[moffs64]", "6448a1" + moffsOff(arena), 0xa1, 64, 8, x86asm.RAX, arena, true},
		// A moffs is not the absolute form that does have a ModRM byte, and not a rip-relative
		// one: both keep the path they have.
		{"mov rax,[disp32] SIB no base", "488b042511223344", 0x8b, 64, 0, x86asm.RAX, 0, false},
		{"mov rax,[rip+disp32]", "488b0511223344", 0x8b, 64, 0, x86asm.RAX, 0, false},
		{"movabs rax,imm64", "48b8" + moffsOff(arena), 0xb8, 64, 0, x86asm.RAX, arena, false},
	}
	for _, c := range cases {
		b, err := hex.DecodeString(c.hex)
		if err != nil {
			t.Fatalf("%s: bad hex %q: %v", c.name, c.hex, err)
		}
		inst, err := x86asm.Decode(b, 64)
		if err != nil {
			t.Fatalf("%s: decode: %v", c.name, err)
		}
		if inst.Op != x86asm.MOV {
			t.Errorf("%s: op = %v, want MOV", c.name, inst.Op)
		}
		if got := inst.Opcode >> 24; got != uint32(c.op) {
			t.Errorf("%s: opcode byte = %#x, want %#x", c.name, got, c.op)
		}
		if inst.DataSize != c.data {
			t.Errorf("%s: DataSize = %d, want %d", c.name, inst.DataSize, c.data)
		}
		if c.mem != 0 {
			if inst.MemBytes != c.mem {
				t.Errorf("%s: MemBytes = %d, want %d", c.name, inst.MemBytes, c.mem)
			}
			// The whole input is one instruction: an offset decoded narrower than 8 bytes in
			// 64-bit mode would frame the stream wrong.
			if inst.Len != len(b) {
				t.Errorf("%s: Len = %d of %d bytes", c.name, inst.Len, len(b))
			}
		}
		var mem x86asm.Mem
		var reg x86asm.Reg
		for _, a := range inst.Args {
			if a == nil {
				break
			}
			if m, ok := a.(x86asm.Mem); ok {
				mem = m
			}
			if r, ok := a.(x86asm.Reg); ok && !isSegmentReg(r) {
				reg = r
			}
		}
		if c.mem != 0 {
			if reg != c.reg {
				t.Errorf("%s: accumulator operand = %v, want %v", c.name, reg, c.reg)
			}
			if mem.Disp != int64(c.addr) {
				t.Errorf("%s: Disp = %#x, want the whole %#x offset", c.name, uint64(mem.Disp), c.addr)
			}
			if mem.Base != 0 || mem.Index != 0 || mem.Scale != 0 {
				t.Errorf("%s: operand = %v: a moffs has no base, index or scale", c.name, mem)
			}
		}
		_, addr, claimed := moffsAbsolute(inst)
		if claimed != c.claim {
			t.Errorf("%s: moffsAbsolute claimed = %v, want %v (addr %#x)", c.name, claimed, c.claim, addr)
		}
		if claimed && addr != c.addr {
			t.Errorf("%s: moffsAbsolute addr = %#x, want %#x", c.name, addr, c.addr)
		}
	}
	// A truncated moffs (fewer offset bytes than 64-bit mode requires) is not claimed: x86asm
	// reports no memory operand for it, and liftMov then traps instead of guessing an address.
	for _, h := range []string{"a1" + "11223344", "48a3" + "11223344"} {
		b, _ := hex.DecodeString(h)
		inst, err := x86asm.Decode(b, 64)
		if err != nil {
			continue
		}
		if _, _, claimed := moffsAbsolute(inst); claimed {
			t.Errorf("%s: a truncated moffs must not be claimed (%v)", h, inst)
		}
	}
}

// liftBlockMode is liftBlock in the given address mode.
func liftBlockMode(t *testing.T, mode AddrMode, insts ...string) [][]string {
	t.Helper()
	l := NewArm64LifterMode(nil, mode)
	fn := &disasm.Function{EntryAddr: 0x1000, EndAddr: 0x9000,
		Blocks: map[uint64]*disasm.BasicBlock{0x1000: {StartAddr: 0x1000}}}
	pc := uint64(0x1000)
	var out [][]string
	for _, h := range insts {
		b, err := hex.DecodeString(h)
		if err != nil {
			t.Fatalf("bad hex %q: %v", h, err)
		}
		inst, err := x86asm.Decode(b, 64)
		if err != nil {
			t.Fatalf("decode %s: %v", h, err)
		}
		lines, err := l.LiftInstructionToBuf(disasm.Instruction{Address: pc, Inst: inst}, pc+uint64(inst.Len), fn, nil)
		if err != nil {
			t.Fatalf("lift %s: %v", h, err)
		}
		out = append(out, lines)
		pc += uint64(inst.Len)
	}
	return out
}

// immFor returns the constant the movz/movk chain in lines builds in reg: the same chain the TSO
// pass reads back in constAddr. The movz resets, so the result is the whole value.
func immFor(t *testing.T, reg string, lines []string) uint64 {
	t.Helper()
	var v uint64
	seen := false
	for _, ln := range lines {
		m := tsoMovImmRe.FindStringSubmatch(ln)
		if m == nil || m[2] != reg {
			continue
		}
		var chunk, shift uint64
		fmt.Sscanf(m[3], "%x", &chunk)
		if m[4] != "" {
			fmt.Sscanf(m[4], "%d", &shift)
		}
		if m[1] == "movz" {
			v = chunk << shift
		} else {
			v |= chunk << shift
		}
		seen = true
	}
	if !seen {
		t.Fatalf("no immediate built in %s:\n%s", reg, strings.Join(lines, "\n"))
	}
	return v
}

// regUses counts the lines of a lowering (comments excluded) that name reg.
var regUseRes = map[string]*regexp.Regexp{}

func regUses(lines []string, reg string) int {
	re, ok := regUseRes[reg]
	if !ok {
		re = regexp.MustCompile(`\b` + reg + `\b`)
		regUseRes[reg] = re
	}
	n := 0
	for _, ln := range lines {
		if re.MatchString(code(ln)) {
			n++
		}
	}
	return n
}

// moffsAccesses returns the scalar memory accesses of a lowering as (opcode, data register,
// addressing operand). Every form of a guest access is matched, the plain one and the acquire/
// release form the TSO pass turns it into, so the test states what the access reaches rather
// than which pass emitted it.
var moffsAccessRe = regexp.MustCompile(`^\s*(ldr[a-z]*|ldapr[a-z]*|str[a-z]*|stlr[a-z]*)\s+([a-z0-9]+),\s*(\[[^\]]*\])\s*(//.*)?$`)

type moffsAccess struct {
	op   string
	data string
	addr string
}

func moffsAccesses(lines []string) []moffsAccess {
	var out []moffsAccess
	for _, ln := range lines {
		m := moffsAccessRe.FindStringSubmatch(code(ln))
		if m == nil {
			continue
		}
		out = append(out, moffsAccess{op: m[1], data: m[2], addr: m[3]})
	}
	return out
}

// checkAccesses states what a lowering reaches: every memory access in it (there may be two when
// the TSO pass kept both the plain access and the acquire/release one on the other side of a
// boundary check) reaches one of the allowed operands with the expected data register, and x28,
// the guest memory base, enters exactly once per access path. In identity mode it must not enter
// at all: the guest address is the host address there.
func checkAccesses(t *testing.T, name string, lines []string, allowed []string, data string, mode AddrMode) {
	t.Helper()
	acc := moffsAccesses(lines)
	if len(acc) == 0 || len(acc) > 2 {
		t.Errorf("%s: %d memory accesses, want 1 (or 2 with the TSO boundary branch)\n%s", name, len(acc), strings.Join(lines, "\n"))
		return
	}
	for _, a := range acc {
		ok := false
		for _, w := range allowed {
			if a.addr == w {
				ok = true
			}
		}
		if !ok {
			t.Errorf("%s: access %s %s, want one of %s\n%s", name, a.op, a.addr, allowed, strings.Join(lines, "\n"))
		}
		if a.data != data {
			t.Errorf("%s: access %s moves %s, want %s\n%s", name, a.op, a.data, data, strings.Join(lines, "\n"))
		}
	}
	if n := regUses(lines, "x28"); mode == AddrIdentity {
		if n != 0 {
			t.Errorf("%s: identity mode read x28 %d times\n%s", name, n, strings.Join(lines, "\n"))
		}
	} else if n != len(acc) {
		t.Errorf("%s: x28 enters %d times for %d access paths, want once per path\n%s", name, n, len(acc), strings.Join(lines, "\n"))
	}
}

// TestMoffsLowered lifts every moffs form in base mode and checks what the access actually
// reaches: the whole encoded offset in the address scratch, one guest access at [x28, addr], the
// accumulator side, a partial write keeping the rest of its register, and no trap.
func TestMoffsLowered(t *testing.T) {
	const arena = 0x123456000
	const hi = 0x9122334455667788
	cases := []struct {
		name string
		hex  string
		addr uint64
		load bool
		data string // the register the access moves through
		keep string // for a partial accumulator write: the line that keeps the rest of it
	}{
		{"mov rax,[abs] qword", moffsEnc(0xa1, "48", arena), arena, true, "x19", ""},
		{"mov rax,[abs] qword hi", moffsEnc(0xa1, "48", hi), hi, true, "x19", ""},
		{"mov [abs],rax qword", moffsEnc(0xa3, "48", arena), arena, false, "x19", ""},
		{"mov [abs],rax qword hi", moffsEnc(0xa3, "48", hi), hi, false, "x19", ""},
		{"mov rax,[abs] REX.WB", moffsEnc(0xa1, "49", arena), arena, true, "x19", ""},
		{"mov rax,[abs] REX.WR", moffsEnc(0xa1, "4c", arena), arena, true, "x19", ""},
		{"mov [abs],rax REX.WRB", moffsEnc(0xa3, "4d", arena), arena, false, "x19", ""},
		{"mov eax,[abs] dword", moffsEnc(0xa1, "", arena), arena, true, "w19", ""},
		{"mov [abs],eax dword", moffsEnc(0xa3, "", arena), arena, false, "w19", ""},
		{"mov eax,[abs] REX.B", moffsEnc(0xa1, "41", arena), arena, true, "w19", ""},
		{"mov ax,[abs] word", moffsEnc(0xa1, "66", arena), arena, true, "w16", "bfi x19, x16, #0, #16"},
		{"mov [abs],ax word", moffsEnc(0xa3, "66", arena), arena, false, "w19", ""},
		{"mov al,[abs] byte", moffsEnc(0xa0, "", arena), arena, true, "w16", "bfi x19, x16, #0, #8"},
		{"mov [abs],al byte", moffsEnc(0xa2, "", arena), arena, false, "w19", ""},
	}
	for _, c := range cases {
		got := liftBlock(t, c.hex)[0]
		for _, bad := range []string{"brk #0...", "// UNSUPPORTED:...", "b _recomp_unsupported_instruction"} {
			forbid(t, c.name, got, bad)
		}
		if addr := immFor(t, "x16", got); addr != c.addr {
			t.Errorf("%s: the address built is %#x, want the whole offset %#x\n%s", c.name, addr, c.addr, strings.Join(got, "\n"))
		}
		checkAccesses(t, c.name, got, []string{"[x28, x16]", "[x7]"}, c.data, AddrBase)
		if c.keep != "" {
			requireInOrder(t, c.name, got, c.keep)
		}
	}
}

// TestMoffsLoweredIdentity checks the same forms in identity mode: the guest address is the host
// address, so x28 must not appear at all and the access keeps the [reg, #0] shape the TSO rewriter
// recognises as a guest access.
func TestMoffsLoweredIdentity(t *testing.T) {
	const arena = 0x123456000
	cases := []struct {
		name string
		hex  string
		data string
	}{
		{"mov rax,[abs]", moffsEnc(0xa1, "48", arena), "x19"},
		{"mov [abs],rax", moffsEnc(0xa3, "48", arena), "x19"},
		{"mov eax,[abs]", moffsEnc(0xa1, "", arena), "w19"},
		{"mov al,[abs]", moffsEnc(0xa0, "", arena), "w16"},
		{"mov [abs],al", moffsEnc(0xa2, "", arena), "w19"},
		{"mov rax,fs:[abs]", moffsEnc(0xa1, "6448", arena), "x19"},
	}
	for _, c := range cases {
		got := liftBlockMode(t, AddrIdentity, c.hex)[0]
		for _, bad := range []string{"brk #0...", "// UNSUPPORTED:...", "b _recomp_unsupported_instruction"} {
			forbid(t, c.name, got, bad)
		}
		checkAccesses(t, c.name, got, []string{"[x16, #0]", "[x7]"}, c.data, AddrIdentity)
	}
}

// TestMoffsFSOffset lowers fs:[abs]: the FS base (x27) plus the encoded offset, in the shape
// computeEffAddr already uses for fs:[disp].
func TestMoffsFSOffset(t *testing.T) {
	requireInOrder(t, "mov rax, fs:[0x120]", liftBlock(t, moffsEnc(0xa1, "6448", 0x120))[0],
		"add x16, x27, #288", "ldr x19, [x28, x16]")
	lines := liftBlock(t, moffsEnc(0xa1, "6448", 0x123456000))[0]
	requireInOrder(t, "mov rax, fs:[0x123456000]", lines, "add x16, x27, x16")
	if off := immFor(t, "x16", lines); off != 0x123456000 {
		t.Errorf("fs:[0x123456000]: offset built is %#x, want %#x\n%s", off, 0x123456000, strings.Join(lines, "\n"))
	}
	checkAccesses(t, "fs:[0x123456000]", lines, []string{"[x28, x16]", "[x7]"}, "x19", AddrBase)
}

// TestMoffsAddr32GSTrap: the guards that stay. addr32 (a 4-byte offset would wrap at 4 GiB) and
// GS (no guest GS base is kept) trap for a moffs exactly as they do for any other operand.
func TestMoffsAddr32GSTrap(t *testing.T) {
	for _, tc := range []struct{ name, hex string }{
		{"mov eax, [moffs] addr32", "67a1" + "11223344"},
		{"mov rax, gs:[moffs64]", moffsEnc(0xa1, "6548", 0x123456000)},
		{"mov [moffs64], rax gs", moffsEnc(0xa3, "6548", 0x123456000)},
	} {
		got := liftBlock(t, tc.hex)[0]
		requireInOrder(t, tc.name, got, "b _recomp_unsupported_instruction")
		forbid(t, tc.name, got, "ldr x19, [x28, x16]", "str x19, [x28, x16]", "ldr w19, [x28, x16]")
	}
}

// TestMoffsOtherAbsoluteForms: the forms that are not moffs keep the lowering they had, including
// the absolute form that does have a ModRM byte (a SIB with no base and no index, 32-bit
// displacement, any register) and a rip-relative one.
func TestMoffsOtherAbsoluteForms(t *testing.T) {
	requireInOrder(t, "mov rax, [disp32] SIB no base", liftBlock(t, "488b0425"+"11223344")[0],
		"mov x16, #0", "add x16, x16, x7")
	lines := liftBlock(t, "488b0425"+"11223344")[0]
	checkAccesses(t, "mov rax,[disp32] (SIB no base)", lines, []string{"[x28, x16]", "[x6]"}, "x19", AddrBase)
	checkAccesses(t, "mov rax,[rip+disp32]", liftBlock(t, "488b0511223344")[0], []string{"[x28, x16]", "[x7]"}, "x19", AddrBase)
}

// TestExecMoffsAbsolute runs the forms against x86-64 under Rosetta 2 from the same registers,
// flags and memory window. Both sides map the window at execMemBase, which is above 2^32, so a
// lowering that truncated the offset, read the instruction pointer instead of the encoded address,
// or moved a different number of bytes lands somewhere else and shows up as a different register
// or window content.
func TestExecMoffsAbsolute(t *testing.T) {
	const off = 0x100
	at := func(o uint64) uint64 { return execMemBase + o }
	win := func(o uint64, b ...byte) map[int][]byte { return map[int][]byte{int(o): b} }
	gpr := func(v uint64) map[x86asm.Reg]uint64 { return map[x86asm.Reg]uint64{x86asm.RAX: v} }
	var cases []execCase
	add := func(name, enc string, regs map[x86asm.Reg]uint64, mem map[int][]byte) {
		cases = append(cases, execCase{name: name, code: []string{enc}, regs: regs, mem: mem})
	}
	// Reads. RAX starts non-zero, so a byte or word read that clobbered the rest of the register
	// or a 32-bit read that did not zero-extend differs from x86.
	add("mov rax,[abs] qword", moffsEnc(0xa1, "48", at(off)), map[x86asm.Reg]uint64{},
		win(off, 0x11, 0x22, 0x33, 0x44, 0x55, 0x66, 0x77, 0x88))
	add("mov eax,[abs] dword", moffsEnc(0xa1, "", at(off+8)), gpr(0xdeadbeefdeadbeef), win(off+8, 0x99, 0x88, 0x77, 0x66))
	add("mov ax,[abs] word", moffsEnc(0xa1, "66", at(off+16)), gpr(0xdeadbeefdeadbeef), win(off+16, 0x5a, 0xa5))
	add("mov al,[abs] byte", moffsEnc(0xa0, "", at(off+24)), gpr(0xdeadbeefdeadbeef), win(off+24, 0x3c))
	add("mov rax,[abs] unaligned", moffsEnc(0xa1, "48", at(off+31)), map[x86asm.Reg]uint64{}, win(off+31, 1, 2, 3, 4, 5, 6, 7))
	// Writes, then a read of the same address through a register the sequence built itself, so
	// the store is checked against an access path the test did not lift from a moffs.
	for _, w := range []struct {
		name, prefixes string
		op             byte
		val            uint64
		o              uint64
	}{
		{"qword", "48", 0xa3, 0x1122334455667788, off + 0x40},
		{"dword", "", 0xa3, 0xdeadbeef, off + 0x48},
		{"word", "66", 0xa3, 0xbeef, off + 0x50},
		{"byte", "", 0xa2, 0x7f, off + 0x58},
	} {
		cases = append(cases, execCase{
			name: "mov [abs]," + w.name + " then read it back",
			code: []string{
				"49b8" + moffsOff(at(w.o)), // movabs r8, imm64: the same address through an immediate
				moffsEnc(w.op, w.prefixes, at(w.o)),
				"4d8b00", // mov r8, [r8]
			},
			regs: gpr(w.val),
		})
	}
	// A REX prefix selects the operand size only: the accumulator stays RAX/EAX, never R8.
	add("mov eax,[abs] REX.B", moffsEnc(0xa1, "41", at(off+0x60)),
		map[x86asm.Reg]uint64{x86asm.RAX: 0xdeadbeefdeadbeef, x86asm.R8: 0xfeed}, win(off+0x60, 0x12, 0x34, 0x56, 0x78))
	add("mov rax,[abs] REX.WRB", moffsEnc(0xa1, "4d", at(off+0x68)),
		map[x86asm.Reg]uint64{x86asm.R8: 0xfeed}, win(off+0x68, 0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07))
	runExecCases(t, cases)
}
