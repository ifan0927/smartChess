// Board side of the board <-> backend protocol v1 (docs/protocol/README.md, section 8):
// event buffer, one request in flight, retries with the same seq, resync and going offline.
//
// Pure logic: no I/O and no clock. The caller passes the time (ms since boot), sends the
// requests that board_link_poll() hands out and reports back with board_link_result().
// Not thread safe: call it from one task.
#pragma once

#include <stdbool.h>
#include <stddef.h>
#include <stdint.h>

#define BOARD_LINK_PROTO 1
#define BOARD_LINK_VOICE_PACK 1
#define BOARD_LINK_START_OCC 0xffff00000000ffffULL

#define BOARD_LINK_TIMEOUT_MS 10000       // for one attempt, enforced by the caller
#define BOARD_LINK_WAITING_MS 500         // show the "waiting" effect after this long
#define BOARD_LINK_OFFLINE_AFTER_MS 30000
#define BOARD_LINK_RECONNECT_MS 15000

#define BOARD_LINK_TRAIL_MS 1500          // one run of a trail and the pause after it

#define BOARD_LINK_MAX_EVENTS 128
#define BOARD_LINK_MAX_INPUTS 8
#define BOARD_LINK_MAX_SOUNDS 8
#define BOARD_LINK_REQUEST_SIZE 6144

typedef enum {
    BOARD_INPUT_CONFIRM,        // white button
    BOARD_INPUT_CONFIRM_LONG,   // held for a second
    BOARD_INPUT_CHOOSE,         // black button
    BOARD_INPUT_CHOOSE_LONG,
} board_input_t;

// Local status, shown on top of the backend's LED frame.
typedef enum {
    BOARD_EFFECT_NONE,
    BOARD_EFFECT_BOOT,          // no successful /hello yet
    BOARD_EFFECT_WAITING,       // the answer takes longer than usual
    BOARD_EFFECT_CONNECTING,    // retrying a failed request
    BOARD_EFFECT_OFFLINE,
    BOARD_EFFECT_ERROR,         // token or protocol version refused: needs an adult
} board_effect_t;

// THINKING loops, the others play once.
typedef enum { BOARD_ANIM_NONE, BOARD_ANIM_THINKING, BOARD_ANIM_READY, BOARD_ANIM_START, BOARD_ANIM_CELEBRATE,
               BOARD_ANIM_CHECK, BOARD_ANIM_PROMOTE } board_anim_t;

typedef enum { BOARD_FX_SOLID, BOARD_FX_BLINK, BOARD_FX_BREATHE, BOARD_FX_GLOW } board_fx_t;

typedef struct {
    bool on;
    board_fx_t fx;
    uint8_t r, g, b;
} board_led_t;

// A light that runs along the path, on top of the LEDs.
typedef struct {
    int len;                    // 0 = no trail
    uint8_t path[8];
    uint8_t r, g, b;
    int times;                  // 0 = for as long as the screen is shown
} board_trail_t;

typedef struct {
    bool active;
    char id[40];
    char fen[100];
    char side;                  // 'w' or 'b'
    char mode[16];
    int level;
    bool flip;                  // the white pieces stand on the far side: fen is turned by 180 degrees
} board_game_t;

// What the board should show. Compare the *_rev counters to notice changes.
// The times are in ms since boot. `*_since` is when a light begins: in the future while an
// animation that plays once still hides it.
typedef struct {
    uint32_t rev;               // +1 for every accepted response
    char state[24];             // for logs only
    bool free_play;             // the board makes all lights and sounds itself (protocol 8.9);
                                // set it after board_link_init() to go on after a power-on
    board_led_t leds[64];       // the backend's frame, a1 = 0 ... h8 = 63; show board_link_led()
    int64_t leds_since, leds_changed;
    board_anim_t anim;          // read it through board_link_anim()
    int anim_at;                // the square CHECK and PROMOTE are about, else -1
    int64_t anim_since;
    board_trail_t trail;        // read it through board_link_trail()
    int64_t trail_since;
    board_game_t game;          // last known game, for playing on offline
    uint32_t sound_rev;         // +1: play this list of keys (docs/protocol/sounds.md), 0 = silence
    int sound_count;
    char sounds[BOARD_LINK_MAX_SOUNDS][32];
    uint32_t settings_rev;
    int volume, brightness;
} board_view_t;

typedef struct {
    const char *path;
    const char *body;           // stays valid until board_link_result()
    size_t len;
} board_request_t;

typedef struct {
    uint32_t id;
    int64_t t;
    uint8_t sq;
    bool place;
} board_event_t;

// Fields are private except `view`. Large: keep it in static memory.
typedef struct {
    board_view_t view;

    char fw[24];
    char boot_id[17];
    uint64_t occ;
    int64_t seq;
    enum { BOARD_LINK_IDLE, BOARD_LINK_IN_FLIGHT, BOARD_LINK_BACKOFF } phase;
    enum { BOARD_LINK_ONLINE, BOARD_LINK_OFFLINE, BOARD_LINK_HALTED } mode;

    board_event_t events[BOARD_LINK_MAX_EVENTS]; // oldest first
    int event_count;
    uint32_t last_event_id;     // newest event
    uint32_t committed_id;      // newest event the backend has absorbed
    uint32_t dropped_id;        // newest event lost to a full buffer
    int64_t last_event_t;
    uint32_t lift_id[64];       // event of a lift the backend has not answered yet, 0 = none
    bool dirty;                 // something changed since the last report

    board_input_t inputs[BOARD_LINK_MAX_INPUTS];
    int input_count;

    bool need_hello, had_hello;
    int64_t hello_at;           // do not send the next /hello before this time
    int64_t poll_at;            // 0 = no poll requested
    int conflicts;              // 409s in a row

    // The current request.
    bool is_hello;
    char body[BOARD_LINK_REQUEST_SIZE];
    size_t body_len;
    uint32_t sent_event_id;     // newest event this request knows about
    int failures;
    int64_t sent_at, retry_at;
    int64_t failing_since;      // -1 = not failing

    int64_t anim_until, trail_until;
} board_link_t;

// boot_id: 8-16 lowercase hex digits, random for every boot. occ: the pieces standing on
// the board right now (they do not count as events).
void board_link_init(board_link_t *link, const char *fw, const char *boot_id, uint64_t occ);

// Debounced occupancy, a1 = bit 0. Every changed square becomes a lift or place event.
void board_link_set_occ(board_link_t *link, uint64_t occ, int64_t now);
void board_link_input(board_link_t *link, board_input_t input);

// Returns true when a request has to be sent now. Called again only after
// board_link_result(), it returns false while the request is in flight.
bool board_link_poll(board_link_t *link, int64_t now, board_request_t *out);

// status: HTTP status, or 0 when there was no complete answer (timeout, no network).
void board_link_result(board_link_t *link, int status, const char *body, size_t len, int64_t now);

// The network came (back) up: do not wait for the next retry.
void board_link_network_up(board_link_t *link, int64_t now);

board_effect_t board_link_effect(const board_link_t *link, int64_t now);
board_anim_t board_link_anim(const board_link_t *link, int64_t now);
const board_trail_t *board_link_trail(const board_link_t *link, int64_t now); // NULL = none

// What one square shows: the backend's LED, or a soft yellow while a piece was just lifted
// there and the backend has not answered yet.
board_led_t board_link_led(const board_link_t *link, int sq);

const char *board_effect_name(board_effect_t effect);

// "e2" <-> 12. Returns -1 for anything that is not a square.
int board_square_parse(const char *name);
void board_square_name(int sq, char out[3]);
