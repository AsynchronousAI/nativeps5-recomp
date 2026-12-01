// SPDX-License-Identifier: GPL-2.0-or-later

package pack

import (
	"os"
	"path/filepath"
	"ps4-recomp/pkg/elfloader"
	"strings"
	"testing"
)

// nps5 build must fail loudly when the folder cannot be built (astroeu 2026-12-01 report: "no eboot.bin" with exit 0).
func TestReadTitleRefusesUnbuildableFolders(t *testing.T) {
	cases := []struct {
		name  string
		eboot []byte // nil: no eboot.bin at all
		want  string
	}{
		{"no eboot", nil, "no eboot.bin or eboot.elf"},
		{"empty eboot", []byte{}, "empty executable"},
		{"not an ELF", []byte("garbage!"), "not an ELF"},
	}
	for _, c := range cases {
		dir := t.TempDir()
		if c.eboot != nil {
			if err := os.WriteFile(filepath.Join(dir, "eboot.bin"), c.eboot, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		_, err := ReadTitle(dir)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err %v, want %q", c.name, err, c.want)
		}
	}
	if _, err := ReadTitle(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Errorf("missing folder: no error")
	}
}

// An ELF and a SELF container (the loader unwraps it; a dump's fake-signed eboot.bin is one) are both accepted.
func TestReadTitleAcceptsAnElf(t *testing.T) {
	for _, head := range [][]byte{[]byte("\x7fELF\x02\x01\x01"), elfloader.SELFMagic[:], elfloader.SELFMagicPS5[:]} {
		readTitleWithEboot(t, head)
	}
}

func readTitleWithEboot(t *testing.T, head []byte) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "eboot.bin"), head, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "sce_sys"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sce_sys", "param.json"), []byte(`{"titleId":"PPSA00001","contentVersion":"01.000"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	ti, err := ReadTitle(dir)
	if err != nil || filepath.Base(ti.Eboot) != "eboot.bin" {
		t.Fatalf("ReadTitle: %v %+v", err, ti)
	}
}
