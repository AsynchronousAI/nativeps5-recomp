package emitter

import (
	"encoding/json"
	"os"
	"regexp"
	"strconv"
	"testing"
)

// The v1.3 flower fix shipped without its wraps once: NPS5_PHYS_DTCLAMP_OBJ=all was in the profile env but the committed physsub table had no
// nps5_physsub_dtclamp_* entry, so nothing was wrapped ("no table entry in this build"). This keeps the table and the runtime's named slots in step.
// A named slot without an entry must be listed in dtclampNoAddress (its function address is not known yet: such a slot has no effect).
var dtclampNoAddress = map[string]bool{"slingshot": true, "stretchplatform": true}

func TestPhyssubTableWrapsEveryNamedDtclampSlot(t *testing.T) {
	src, err := os.ReadFile("../runtime/modules/libSceAnyPS5/nps5_physsub.c")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?s)static const char \*(?:const )?g_dc_names\[PS_DC_SLOTS\] = \{([^}]*)\}`).FindSubmatch(src)
	if m == nil {
		t.Fatal("g_dc_names initializer not found in nps5_physsub.c")
	}
	names := regexp.MustCompile(`"([^"]+)"`).FindAllSubmatch(m[1], -1)
	nm := regexp.MustCompile(`#define PS_DC_(?:NAMED|SLOTS) (\d+)`).FindSubmatch(src)
	if nm == nil {
		t.Fatal("PS_DC_SLOTS not found")
	}
	if n, _ := strconv.Atoi(string(nm[1])); n != len(names) {
		t.Fatalf("PS_DC_SLOTS=%d but %d names listed", n, len(names))
	}
	raw, err := os.ReadFile("../../profiles/funcrepl/PPSA21564-physsub.json")
	if err != nil {
		t.Fatal(err)
	}
	var tab struct {
		Funcs []struct{ Name, Addr, Shim string } `json:"funcs"`
	}
	if err := json.Unmarshal(raw, &tab); err != nil {
		t.Fatal(err)
	}
	byShim, addrs := map[string]string{}, map[string]bool{}
	for _, f := range tab.Funcs {
		if addrs[f.Addr] {
			t.Errorf("address %s wrapped twice", f.Addr)
		}
		addrs[f.Addr] = true
		byShim[f.Shim] = f.Name
	}
	for i, n := range names {
		shim := "nps5_physsub_dtclamp_" + strconv.Itoa(i)
		if _, ok := byShim[shim]; !ok && !dtclampNoAddress[string(n[1])] {
			t.Errorf("NPS5_PHYS_DTCLAMP_OBJ=all selects %q (%s) but profiles/funcrepl/PPSA21564-physsub.json has no wrap entry for it", n[1], shim)
		}
		if !regexp.MustCompile(`PS_DC_SHIM\(` + strconv.Itoa(i) + `\)`).Match(src) {
			t.Errorf("shim %s is not defined in nps5_physsub.c", shim)
		}
	}
	// the profile turns the clamp on, so the table must carry at least the verified plant (slot 0)
	if _, ok := byShim["nps5_physsub_dtclamp_0"]; !ok {
		t.Error("BigLeafPlant dt clamp (slot 0) missing from the table")
	}
}

// The 01.019 table (ASTRO BOT EU, PPSA21567): its own addresses (none of the 01.007 ones), every shim defined in the
// runtime, the cloth step wrapped with its posed-cloth skip flag (cmp byte [rdi+0x195],0 at the entry of 01.019's
// ApCloth::Step too; the AstroHybrid 01.019 cloth dt clamp, ours via the cloth shim), and the title profile loads it.
func TestPhyssubTable0119(t *testing.T) {
	src, err := os.ReadFile("../runtime/modules/libSceAnyPS5/nps5_physsub.c")
	if err != nil {
		t.Fatal(err)
	}
	type tab struct {
		Funcs []struct {
			Name, Addr, Shim, Sha256 string
			Size                     int
			Wrap                     bool
		} `json:"funcs"`
		Params []struct{ Key, Value string } `json:"params"`
	}
	load := func(p string) tab {
		raw, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		var x tab
		if err := json.Unmarshal(raw, &x); err != nil {
			t.Fatal(err)
		}
		return x
	}
	old, eu := load("../../profiles/funcrepl/PPSA21564-physsub.json"), load("../../profiles/funcrepl/PPSA21567-physsub.json")
	oldAddr := map[string]bool{}
	for _, f := range old.Funcs {
		oldAddr[f.Addr] = true
	}
	cloth := false
	for _, f := range eu.Funcs {
		if oldAddr[f.Addr] || len(f.Sha256) != 64 || f.Size <= 0 || !f.Wrap {
			t.Errorf("01.019 entry %+v: 01.007 address, no identity or not a wrap", f)
		}
		if !regexp.MustCompile(`void ` + f.Shim + `\(GuestContext \*ctx\)`).Match(src) {
			t.Errorf("shim %s is not defined in nps5_physsub.c", f.Shim)
		}
		cloth = cloth || (f.Shim == "nps5_physsub_cloth_step" && f.Addr == "0x10e08b0")
	}
	if !cloth {
		t.Error("ApCloth::Step (0x10e08b0) is not wrapped")
	}
	skip := false
	for _, p := range eu.Params {
		skip = skip || (p.Key == "physsub.cloth.skip_flag" && p.Value == "0x195")
	}
	if !skip {
		t.Error("physsub.cloth.skip_flag 0x195 missing")
	}
	raw, err := os.ReadFile("../../profiles/PPSA21567.json")
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`"-hle-replace",\s*"profiles/funcrepl/PPSA21567-physsub.json"`).Match(raw) {
		t.Error("profiles/PPSA21567.json does not load the 01.019 physsub table")
	}
}

// The texture-name crash guard (1c7e4fd; NULL name on rare level transitions) wraps a 26-byte std::function invoker that
// 01.019 carries byte-identical (same size and SHA-256 as 01.007, new address): the 01.019 entry must be that same function.
func TestPhyssubTable0119TexnameGuardIsThe0107Function(t *testing.T) {
	type fn struct {
		Name, Addr, Shim, Sha256 string
		Size                     int
		Wrap                     bool
	}
	load := func(p string) []fn {
		raw, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		var x struct {
			Funcs []fn `json:"funcs"`
		}
		if err := json.Unmarshal(raw, &x); err != nil {
			t.Fatal(err)
		}
		return x.Funcs
	}
	pick := func(fs []fn) *fn {
		for i := range fs {
			if fs[i].Shim == "nps5_astro_texname_guard" {
				return &fs[i]
			}
		}
		return nil
	}
	old, eu := pick(load("../../profiles/funcrepl/PPSA21564-physsub.json")), pick(load("../../profiles/funcrepl/PPSA21567-physsub.json"))
	if old == nil || eu == nil {
		t.Fatalf("texname guard entry missing (01.007 %v, 01.019 %v)", old != nil, eu != nil)
	}
	if eu.Sha256 != old.Sha256 || eu.Size != old.Size || !eu.Wrap || eu.Addr == old.Addr || eu.Addr != "0x70081d0" {
		t.Errorf("01.019 texname guard %+v is not the 01.007 function %+v at its 01.019 address", *eu, *old)
	}
}
