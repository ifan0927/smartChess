// The light effects the board draws by itself. Port of simulator/js/effects.js, which is the
// reference: change both, host_test/run.sh compares them.
#pragma once

#include <stdint.h>

#include "board_link.h"

// r, g, b of every square at full brightness, a1 = 0 ... h8 = 63.
typedef uint8_t light_frame_t[64][3];

typedef struct {
    float r, g, b;              // 0-255
} light_t;

// What an effect is about. x 0-7 = files a-h, y 0-7 = ranks 8-1 (y 7 is next to the buttons).
typedef struct {
    int x, y;
    int from_x, from_y;         // where the piece came from, else the same as x, y
    uint64_t pieces;            // squares with a piece
} light_about_t;

typedef struct {
    int len_ms;                 // of one round if it loops
    light_t (*f)(int x, int y, float t, const light_about_t *about); // t in seconds
} light_effect_t;

#define LIGHT_PLACE_COUNT 4

extern const light_effect_t LIGHT_LIFT, LIGHT_CAPTURE, LIGHT_PLACE[LIGHT_PLACE_COUNT];
extern const light_effect_t LIGHT_ANIMS[]; // indexed by board_anim_t, not for BOARD_ANIM_NONE
extern const light_effect_t LIGHT_BOOT, LIGHT_IDLE, LIGHT_OFFLINE, LIGHT_ADULT, LIGHT_SMILE;

light_about_t light_about(int sq, int from); // from: -1 = unknown

// Adds the effect, t_ms after it began, to the frame. Nothing before its start and after its end.
void light_draw(const light_effect_t *effect, int64_t t_ms, const light_about_t *about, light_frame_t frame);
