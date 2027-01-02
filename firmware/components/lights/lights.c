#include "lights.h"

#include <math.h>
#include <string.h>

#define BLINK_MS 400
#define GLOW_MS 1200
#define GLOW_EVERY_MS 20000
#define TRAIL_LIT_MS 1000       // of BOARD_LINK_TRAIL_MS, then it rests

// ---- Pieces and buttons ----

static void drop(lights_t *l, int i)
{
    l->effect_count--;
    memmove(&l->effects[i], &l->effects[i + 1], (l->effect_count - i) * sizeof(l->effects[0]));
}

static void add_effect(lights_t *l, const light_effect_t *effect, int sq, int from, int64_t now)
{
    for (int i = l->effect_count - 1; i >= 0; i--) {
        if (now - l->effects[i].since >= l->effects[i].effect->len_ms) {
            drop(l, i);
        }
    }
    if (l->effect_count == LIGHTS_MAX_EFFECTS) {
        drop(l, 0);
    }
    l->effects[l->effect_count].effect = effect;
    l->effects[l->effect_count].since = now;
    l->effects[l->effect_count++].about = light_about(sq, from);
}

static const char *placed(lights_t *l, bool free_play, int sq, int64_t now)
{
    bool replaced = false;      // this square was emptied first
    int other = -1;             // the last other square that was emptied
    for (int i = 0; i < l->in_hand_count; i++) {
        if (l->in_hand[i] == sq) {
            replaced = true;
        } else {
            other = l->in_hand[i];
        }
    }
    l->in_hand_count = 0;
    for (int i = l->effect_count - 1; i >= 0; i--) {
        if (l->effects[i].effect == &LIGHT_LIFT) {
            drop(l, i);
        }
    }
    if (!replaced) {
        add_effect(l, &LIGHT_PLACE[free_play ? l->place : 0], sq, other, now);
    } else if (other >= 0) {
        add_effect(l, &LIGHT_CAPTURE, sq, other, now);
        return free_play ? "player_captures_family" : NULL; // else the backend says so after the press
    } // else: only straightened a piece
    return NULL;
}

const char *lights_moved(lights_t *l, const board_link_t *link, uint64_t old_occ, int64_t now)
{
    uint64_t lifted = old_occ & ~link->occ, set = link->occ & ~old_occ;
    const char *sound = NULL;
    if (!lifted && !set) {
        return NULL;
    }
    l->touched = now;
    l->free_anim = BOARD_ANIM_NONE;
    for (int sq = 0; sq < 64; sq++) {
        if (lifted >> sq & 1 && l->in_hand_count < 64) {
            l->in_hand[l->in_hand_count++] = sq;
            add_effect(l, &LIGHT_LIFT, sq, -1, now);
        }
    }
    for (int sq = 0; sq < 64; sq++) {
        if (set >> sq & 1) {
            const char *s = placed(l, link->view.free_play, sq, now);
            sound = s ? s : sound;
        }
    }
    if (set && link->view.free_play && link->occ == BOARD_LINK_START_OCC) {
        l->effect_count = 0;
        l->free_anim = BOARD_ANIM_START;
        l->free_anim_since = now;
        return "game_start_family";
    }
    return sound;
}

const char *lights_pressed(lights_t *l, const board_link_t *link, board_input_t input, int64_t now)
{
    l->touched = now;
    if (!link->view.free_play) {
        return NULL;
    }
    l->effect_count = 0;
    l->free_anim = BOARD_ANIM_NONE;
    if (input == BOARD_INPUT_CHOOSE || input == BOARD_INPUT_CHOOSE_LONG) {
        l->place = (l->place + 1) % LIGHT_PLACE_COUNT;
        add_effect(l, &LIGHT_PLACE[l->place], board_square_parse("e5"), board_square_parse("b2"), now);
        return NULL;
    }
    l->free_anim = BOARD_ANIM_CELEBRATE;
    l->free_anim_since = now;
    return "win_family";
}

// ---- What the LEDs show ----

static void set(light_frame_t out, int sq, uint8_t r, uint8_t g, uint8_t b, float level)
{
    out[sq][0] = (uint8_t)(r * level + 0.5f);
    out[sq][1] = (uint8_t)(g * level + 0.5f);
    out[sq][2] = (uint8_t)(b * level + 0.5f);
}

static void loop(const light_effect_t *effect, int64_t t, light_frame_t out)
{
    light_draw(effect, t % effect->len_ms, NULL, out);
}

static void decoration(const lights_t *l, int64_t now, light_frame_t out)
{
    for (int i = 0; i < l->effect_count; i++) {
        light_draw(l->effects[i].effect, now - l->effects[i].since, &l->effects[i].about, out);
    }
}

static float fx_level(board_fx_t fx, int64_t age)
{
    switch (fx) {
    case BOARD_FX_BLINK: return age / BLINK_MS % 2 ? 0 : 1;
    case BOARD_FX_BREATHE: return 0.75f + 0.25f * cosf(age / 260.0f);
    case BOARD_FX_GLOW: {
        int t = age % GLOW_EVERY_MS;
        return t < GLOW_MS ? 0.75f * sinf(3.14159265f * t / GLOW_MS) : 0;
    }
    default: return 1;
    }
}

// Nobody has touched the board for a while. Returns false if it is in use.
static bool resting(const lights_t *l, const board_link_t *link, int64_t now, light_frame_t out)
{
    int64_t last = l->touched > link->view.leds_changed ? l->touched : link->view.leds_changed;
    if (now - last <= LIGHTS_IDLE_MS) {
        return false;
    }
    if (now - last <= LIGHTS_DARK_MS) {
        loop(&LIGHT_IDLE, now, out);
    }
    return true;
}

static void render_free_play(const lights_t *l, const board_link_t *link, int64_t now, light_frame_t out)
{
    if (l->free_anim != BOARD_ANIM_NONE) {
        const light_effect_t *anim = &LIGHT_ANIMS[l->free_anim];
        int64_t t = now - l->free_anim_since;
        if (t < anim->len_ms) {
            light_draw(anim, t, NULL, out);
            return;
        }
        if (l->free_anim == BOARD_ANIM_CELEBRATE && t < anim->len_ms + LIGHT_SMILE.len_ms) {
            light_draw(&LIGHT_SMILE, t - anim->len_ms, NULL, out);
            return;
        }
    }
    if (!resting(l, link, now, out)) {
        decoration(l, now, out);
    }
}

// The backend's LEDs and trail. Returns the squares on which they mean something: decoration
// never covers those, not even while one of them blinks.
static uint64_t render_backend(const board_link_t *link, int64_t now, light_frame_t out)
{
    uint64_t meant = 0;
    for (int sq = 0; sq < 64; sq++) {
        board_led_t led = board_link_led(link, sq);
        float level = led.on ? fx_level(led.fx, now - link->view.leds_since) : 0;
        if (level > 0.02f) {
            set(out, sq, led.r, led.g, led.b, level);
        }
        if (led.on && (led.fx != BOARD_FX_GLOW || level > 0.02f)) {
            meant |= 1ULL << sq;
        }
    }
    const board_trail_t *trail = board_link_trail(link, now);
    for (int i = 0; trail && i < trail->len; i++) {
        int t = (now - link->view.trail_since) % BOARD_LINK_TRAIL_MS;
        float head = (float)t / TRAIL_LIT_MS * trail->len;
        meant |= 1ULL << trail->path[i];
        if (t < TRAIL_LIT_MS && head > i) {
            set(out, trail->path[i], trail->r, trail->g, trail->b, head - i < 1.5f ? 1 : 0.35f);
        }
    }
    return meant;
}

void lights_render(const lights_t *l, const board_link_t *link, int64_t now, light_frame_t out)
{
    const board_view_t *v = &link->view;
    memset(out, 0, sizeof(light_frame_t));
    if (link->mode == BOARD_LINK_HALTED) {
        loop(&LIGHT_ADULT, now, out);
    } else if (v->free_play) {
        render_free_play(l, link, now, out);
    } else if (link->mode == BOARD_LINK_OFFLINE) {
        loop(&LIGHT_OFFLINE, now, out);
    } else if (!v->rev) {
        loop(&LIGHT_BOOT, now, out);
    } else if (!resting(l, link, now, out)) {
        board_anim_t anim = board_link_anim(link, now);
        if (anim != BOARD_ANIM_NONE) {
            light_about_t about = light_about(v->anim_at < 0 ? 0 : v->anim_at, -1);
            about.pieces = link->occ;
            int64_t t = now - v->anim_since;
            light_draw(&LIGHT_ANIMS[anim], anim == BOARD_ANIM_THINKING ? t % LIGHT_ANIMS[anim].len_ms : t, &about, out);
            return;
        }
        light_frame_t deco = {0};
        decoration(l, now, deco);
        uint64_t meant = render_backend(link, now, out);
        for (int sq = 0; sq < 64; sq++) {
            if (!(meant >> sq & 1)) {
                memcpy(out[sq], deco[sq], sizeof(out[sq]));
            }
        }
    }
}
