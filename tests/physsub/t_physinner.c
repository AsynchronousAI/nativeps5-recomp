// End-to-end test program of the [physsub] inner split (NPS5_PHYS_SUBSTEP_INNER=1, tools/physinner_test.sh): a world step in the
// shape of a build whose world step calls a particle-system update f(system, float dt) for every particle system right after the
// engine step that moved the particles (the simulation, or with a separate particle collide step that one), then the particle
// contact info, then the trigger and contact points. Two worlds: W0 without, W1 with the separate particle collide step. Each
// update records whether a new owner engine step ran since its previous call (stale = no), and the particle contact info
// records whether every system was updated after the latest owner step (bad = no). Layout (the table's params): world +0x8 ->
// pinfo object (flag byte +0x668), +0x18 -> config (separate particle collide byte +0xcb), +0x88 -> particles (system list
// +0xd0, int32 count +0xd8; +0xdc holds 5000, a count above the drain's limit), +0x220 -> contacts.
#include "../ps5/src/ps5test.h"
#include <stdint.h>

typedef struct {
    long calls, stale, last;
    double sum;
    long *own; // the owner step counter of its world
} Sys;
typedef struct {
    long sim_calls, pc_calls, pinfo_calls, pinfo_bad, trig_calls, contact_calls, bad;
    double sim_sum, pc_sum;
    long sim_n, pc_n; // engine steps run
} Count;

typedef struct {
    uint8_t w[0x240];
    uint8_t pobj[0x670];
    uint8_t cfg[0xd0];
    uint8_t parts[0xe0];
    uint8_t contacts[0x10];
    Sys sys[2];
    Sys *list[2];
    Count c;
} World;

static World W[2];

#define AT(p, off, T) (*(T *)((uint8_t *)(p) + (off)))

static Count *count_of(const void *p) {
    for (int i = 0; i < 2; i++)
        if ((const uint8_t *)p >= (const uint8_t *)&W[i] && (const uint8_t *)p < (const uint8_t *)(&W[i] + 1))
            return &W[i].c;
    return 0;
}

__attribute__((noinline)) void sim_step(uint8_t *w, long a1, long a2, float dt) {
    Count *c = count_of(w);
    c->sim_calls++;
    c->sim_sum += dt;
    c->sim_n++;
    if (a1 != 0x1111 || a2 != 0x2222) c->bad++;
}
__attribute__((noinline)) void pcollide_step(uint8_t *parts, long a1, long a2, float dt) {
    Count *c = count_of(parts);
    c->pc_calls++;
    c->pc_sum += dt;
    c->pc_n++;
    if (a1 != 0x1111 || a2 != 0x2222) c->bad++;
}
__attribute__((noinline)) void pupd(Sys *s, float dt) {
    s->calls++;
    s->sum += dt;
    if (*s->own == s->last) s->stale++;
    s->last = *s->own;
}
__attribute__((noinline)) void pinfo(uint8_t *parts, int flag) {
    Count *c = count_of(parts);
    c->pinfo_calls++;
    Sys **l = AT(parts, 0xd0, Sys **);
    for (int i = 0; i < AT(parts, 0xd8, int32_t); i++)
        if (l[i]->last != *l[i]->own) c->pinfo_bad++;
    if (flag != 7) c->bad++;
}
__attribute__((noinline)) void trigger_pts(uint8_t *ct, long z) {
    count_of(ct)->trig_calls++;
    (void)z;
}
__attribute__((noinline)) void contact_pts(uint8_t *ct, long z) {
    count_of(ct)->contact_calls++;
    (void)z;
}

__attribute__((noinline)) void world_step(uint8_t *w, long a1, long a2, float dt) {
    uint8_t *parts = AT(w, 0x88, uint8_t *);
    const int sep = AT(AT(w, 0x18, uint8_t *), 0xcb, uint8_t) != 0;
    sim_step(w, a1, a2, dt);
    if (!sep)
        for (int i = 0; i < AT(parts, 0xd8, int32_t); i++)
            pupd(AT(parts, 0xd0, Sys **)[i], dt);
    if (sep) {
        pcollide_step(parts, a1, a2, dt);
        for (int i = 0; i < AT(parts, 0xd8, int32_t); i++)
            pupd(AT(parts, 0xd0, Sys **)[i], dt);
    }
    pinfo(parts, AT(AT(w, 0x8, uint8_t *), 0x668, uint8_t));
    uint8_t *ct = AT(w, 0x220, uint8_t *);
    if (ct) {
        trigger_pts(ct, 0);
        contact_pts(ct, 0);
    }
}

void (*volatile g_world)(uint8_t *, long, long, float) = world_step;
volatile float g_dt = 0.05f;

static void setup(World *x, int sep) {
    AT(x->w, 0x8, uint8_t *) = x->pobj;
    AT(x->w, 0x18, uint8_t *) = x->cfg;
    AT(x->w, 0x88, uint8_t *) = x->parts;
    AT(x->w, 0x220, uint8_t *) = x->contacts;
    x->pobj[0x668] = 7;
    x->cfg[0xcb] = (uint8_t)sep;
    for (int i = 0; i < 2; i++) {
        x->sys[i].own = sep ? &x->c.pc_n : &x->c.sim_n;
        x->sys[i].last = -1;
        x->list[i] = &x->sys[i];
    }
    AT(x->parts, 0xd0, Sys **) = x->list;
    AT(x->parts, 0xd8, int32_t) = 2;
    AT(x->parts, 0xdc, int32_t) = 5000; // a count the drain refuses ("refused" in tools/physinner_test.sh)
}
static void us(const char *p, const char *k, double v) {
    t_str(p);
    t_dec(k, (long long)(v * 1e6 + 0.5));
}
static void n(const char *p, const char *k, long v) {
    t_str(p);
    t_dec(k, v);
}

int main(void) {
    for (int k = 0; k < 2; k++) {
        World *x = &W[k];
        setup(x, k);
        world_step(x->w, 0x1111, 0x2222, g_dt);
        g_world(x->w, 0x1111, 0x2222, g_dt);
        world_step(x->w, 0x1111, 0x2222, g_dt);
        world_step(x->w, 0x1111, 0x2222, 0.01f); // short: never split
        const char *p = k ? "w1_" : "w0_";
        n(p, "sim_calls", x->c.sim_calls);
        us(p, "sim_sum_us", x->c.sim_sum);
        n(p, "pc_calls", x->c.pc_calls);
        us(p, "pc_sum_us", x->c.pc_sum);
        n(p, "pupd_calls", x->sys[0].calls + x->sys[1].calls);
        us(p, "pupd_sum_us", x->sys[0].sum + x->sys[1].sum);
        n(p, "pupd_stale", x->sys[0].stale + x->sys[1].stale);
        n(p, "pinfo_calls", x->c.pinfo_calls);
        n(p, "pinfo_bad", x->c.pinfo_bad);
        n(p, "trig_calls", x->c.trig_calls);
        n(p, "contact_calls", x->c.contact_calls);
        n(p, "bad", x->c.bad);
    }
    t_str("result=DONE\n");
    return 0;
}
