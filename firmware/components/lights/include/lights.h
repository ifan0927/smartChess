// Decides what every LED shows now: the backend's frame, the board's own effects and free play
// (docs/protocol/README.md, sections 5 and 8). Port of simulator/js/lights.js and of the light
// part of simulator/js/firmware.js.
//
// Pure logic like board_link: no I/O, the caller passes the time (ms since boot).
#pragma once

#include "board_link.h"
#include "effects.h"

#define LIGHTS_IDLE_MS (5 * 60 * 1000)
#define LIGHTS_DARK_MS (30 * 60 * 1000)
#define LIGHTS_MAX_EFFECTS 3    // at the same time

typedef struct {
    int64_t touched;            // last lift, place or press
    uint8_t in_hand[64];        // squares emptied since a piece was last put down, oldest first
    int in_hand_count;
    struct {
        const light_effect_t *effect;
        int64_t since;
        light_about_t about;
    } effects[LIGHTS_MAX_EFFECTS]; // running decoration, oldest first
    int effect_count;
    board_anim_t free_anim;     // free play only
    int64_t free_anim_since;
    int place;                  // index in LIGHT_PLACE for free play
} lights_t;                     // all zero = just switched on

// Call these after board_link_set_occ() and board_link_input(). They return the key of a sound
// that free play adds (docs/protocol/sounds.md), or NULL.
const char *lights_moved(lights_t *l, const board_link_t *link, uint64_t old_occ, int64_t now);
const char *lights_pressed(lights_t *l, const board_link_t *link, board_input_t input, int64_t now);

void lights_render(const lights_t *l, const board_link_t *link, int64_t now, light_frame_t out);
