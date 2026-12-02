// SPDX-License-Identifier: GPL-2.0-or-later
//
// Start-time data sites of a patch profile's choice settings (patchpoints.go: operation "data32" with "at_start").
// Such a site is a 32-bit word of the image's constant data that the game reads once while it starts (a per-level size
// table of its constructors), so it must hold the chosen option's value before any guest code runs. The settings are
// resolved before the image is loaded (nps5_patches_resolve); this runs once after the load and before the guest's
// entry: per setting, every site must hold the build's own word (or already the option's), then all are written; one
// stderr line per setting. An option whose value is "keep" leaves the word alone. A setting with no such site, or a
// build without a patch profile, does nothing here.
#include <mach/mach.h>
#include <mach/mach_vm.h>
#include <stdint.h>
#include <stdio.h>
#include <string.h>
#include <sys/mman.h>
#include <unistd.h>

#include "nps5_mem.h"
#include "nps5_patches.h"

#define PD_KIND 5 // Nps5ChoiceValue.f32 of a start-time data site (patchpoints.go)
#define PD_KEEP (1ull << 63) // lifter.PatchOverrideKeep

// One read-only (or writable) guest word. 0 = written.
static int pd_write32(uint8_t *h, uint32_t v) {
    const size_t pg = (size_t)getpagesize();
    void *page = (void *)((uintptr_t)h & ~(pg - 1));
    mach_vm_address_t ra = (mach_vm_address_t)(uintptr_t)page;
    mach_vm_size_t rsz = 0;
    vm_region_basic_info_data_64_t bi;
    mach_msg_type_number_t cnt = VM_REGION_BASIC_INFO_COUNT_64;
    mach_port_t obj = MACH_PORT_NULL;
    if (mach_vm_region(mach_task_self(), &ra, &rsz, VM_REGION_BASIC_INFO_64, (vm_region_info_t)&bi, &cnt, &obj) !=
            KERN_SUCCESS ||
        ra > (mach_vm_address_t)(uintptr_t)h)
        return -1;
    const int writable = (bi.protection & VM_PROT_WRITE) != 0;
    if (!writable && mprotect(page, pg, PROT_READ | PROT_WRITE) != 0) return -1;
    memcpy(h, &v, 4);
    if (!writable)
        mprotect(page, pg,
                 (bi.protection & VM_PROT_READ ? PROT_READ : 0) | (bi.protection & VM_PROT_EXECUTE ? PROT_EXEC : 0));
    return 0;
}

// Returns the number of words written over all settings, or -1 when a setting was refused.
int nps5_patchdata_apply(uint8_t *bias, uint64_t guest_lo, uint64_t guest_hi) {
    int total = 0, refused = 0;
    for (int i = 0; i < nps5_choices_count(); i++) {
        const Nps5ChoiceDesc *d = nps5_choices_desc(i);
        if (!d) continue;
        const int o = nps5_choices_get(i);
        int n = 0, bad = 0;
        uint64_t first = 0;
        uint32_t first_old = 0, first_new = 0;
        for (uint32_t k = 0; k < d->nvalues && !bad; k++) { // check all, then write all
            const Nps5ChoiceValue *v = &d->values[k];
            if (v->f32 != PD_KIND || (v->values[o] & PD_KEEP)) continue;
            const uint32_t own = (uint32_t)v->values[d->noptions], want = (uint32_t)v->values[o];
            uint32_t cur = 0;
            if (!bias || v->site < guest_lo || v->site > guest_hi || guest_hi - v->site < 4) {
                fprintf(stderr,
                        "[ps4-settings] patch %s: table word 0x%llx is outside the guest image: nothing written\n",
                        d->key, (unsigned long long)v->site);
                bad = 1;
                break;
            }
            // pd_write32 unprotects one page: an unaligned word could straddle two (the profile loader refuses it too)
            if (v->site & 3) {
                fprintf(stderr, "[ps4-settings] patch %s: table word 0x%llx is not 4-byte aligned: nothing written\n",
                        d->key, (unsigned long long)v->site);
                bad = 1;
                break;
            }
            memcpy(&cur, bias + v->site, 4);
            if (cur != own && cur != want) {
                fprintf(stderr, "[ps4-settings] patch %s: table word 0x%llx holds %u, not %u: nothing written\n",
                        d->key, (unsigned long long)v->site, cur, own);
                bad = 1;
            }
        }
        if (bad) {
            refused = 1;
            continue;
        }
        for (uint32_t k = 0; k < d->nvalues; k++) {
            const Nps5ChoiceValue *v = &d->values[k];
            if (v->f32 != PD_KIND || (v->values[o] & PD_KEEP)) continue;
            const uint32_t own = (uint32_t)v->values[d->noptions], want = (uint32_t)v->values[o];
            uint32_t cur = 0;
            memcpy(&cur, bias + v->site, 4);
            if (cur == want) continue; // already the option's word
            if (pd_write32(bias + v->site, want) != 0) {
                fprintf(stderr,
                        "[ps4-settings] patch %s: table word 0x%llx could not be written (%d written before it)\n",
                        d->key, (unsigned long long)v->site, n);
                refused = 1;
                break;
            }
            if (!n) first = v->site, first_old = own, first_new = want;
            n++;
        }
        if (n)
            fprintf(stderr,
                    "[ps4-settings] patch %s: %d table word%s set before the game starts (%s; first guest 0x%llx: %u "
                    "-> %u)\n",
                    d->key, n, n == 1 ? "" : "s", d->names[o], (unsigned long long)first, first_old, first_new);
        total += n;
    }
    return refused ? -1 : total;
}

// After the image is loaded, before the guest's entry (recomp_init_process_param). Once.
void nps5_patchdata_start(void) {
    static int done;
    if (done) return;
    done = 1;
    nps5_patchdata_apply(g_nps5_arena.bias, g_nps5_arena.guest_lo, g_nps5_arena.guest_hi);
}
