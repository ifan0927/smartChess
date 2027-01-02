#include "board_link.h"

#include <inttypes.h>
#include <stdarg.h>
#include <stdio.h>
#include <string.h>

#include "cJSON.h"

#define MAX_BACKOFF_MS 8000

static int64_t backoff_ms(int failures)
{
    return failures > 3 ? MAX_BACKOFF_MS : (int64_t)1000 << (failures - 1);
}

int board_square_parse(const char *s)
{
    if (!s || s[0] < 'a' || s[0] > 'h' || s[1] < '1' || s[1] > '8' || s[2]) {
        return -1;
    }
    return (s[1] - '1') * 8 + (s[0] - 'a');
}

void board_square_name(int sq, char out[3])
{
    out[0] = 'a' + sq % 8;
    out[1] = '1' + sq / 8;
    out[2] = 0;
}

const char *board_effect_name(board_effect_t effect)
{
    static const char *const names[] = {"online", "boot", "waiting", "connecting", "offline", "error"};
    return names[effect];
}

void board_link_init(board_link_t *l, const char *fw, const char *boot_id, uint64_t occ)
{
    memset(l, 0, sizeof(*l));
    snprintf(l->fw, sizeof(l->fw), "%s", fw);
    snprintf(l->boot_id, sizeof(l->boot_id), "%s", boot_id);
    l->occ = occ;
    l->need_hello = true;
    l->failing_since = -1;
    l->view.volume = 6;
    l->view.brightness = 40;
}

// ---- Board side ----

static void add_event(board_link_t *l, int sq, bool place, int64_t now)
{
    if (l->event_count == BOARD_LINK_MAX_EVENTS) {
        l->dropped_id = l->events[0].id;
        memmove(l->events, l->events + 1, (BOARD_LINK_MAX_EVENTS - 1) * sizeof(l->events[0]));
        l->event_count--;
    }
    // After a resync the backend drops events by time, so no two events may share one.
    int64_t t = now > l->last_event_t ? now : l->last_event_t + 1;
    l->last_event_t = t;
    l->events[l->event_count++] = (board_event_t){.id = ++l->last_event_id, .t = t, .sq = sq, .place = place};
    l->dirty = true;
}

void board_link_set_occ(board_link_t *l, uint64_t occ, int64_t now)
{
    uint64_t lifted = l->occ & ~occ, placed = occ & ~l->occ;
    // A piece moved between two calls was lifted before it was placed.
    for (int sq = 0; sq < 64; sq++) {
        if (lifted >> sq & 1) {
            add_event(l, sq, false, now);
            l->lift_id[sq] = l->last_event_id;
        }
    }
    for (int sq = 0; sq < 64; sq++) {
        if (placed >> sq & 1) {
            add_event(l, sq, true, now);
            l->lift_id[sq] = 0;
        }
    }
    l->occ = occ;
}

void board_link_input(board_link_t *l, board_input_t input)
{
    // A press made while offline must not fire minutes later.
    if (l->mode == BOARD_LINK_ONLINE && l->input_count < BOARD_LINK_MAX_INPUTS) {
        l->inputs[l->input_count++] = input;
    }
}

// ---- Requests ----

static void append(board_link_t *l, const char *fmt, ...) __attribute__((format(printf, 2, 3)));

static void append(board_link_t *l, const char *fmt, ...)
{
    // BOARD_LINK_REQUEST_SIZE fits a full event buffer; the check only guards mistakes.
    size_t room = sizeof(l->body) - l->body_len;
    va_list args;
    va_start(args, fmt);
    int n = vsnprintf(l->body + l->body_len, room, fmt, args);
    va_end(args);
    l->body_len += n < 0 ? 0 : (size_t)n < room ? (size_t)n : room - 1;
}

static void build_hello(board_link_t *l)
{
    l->is_hello = true;
    l->sent_event_id = l->last_event_id; // through occ
    l->body_len = 0;
    append(l, "{\"proto\":%d,\"fw\":\"%s\",\"voice_pack\":%d,\"boot_id\":\"%s\",\"occ\":\"0x%016" PRIx64 "\",\"reason\":\"%s\"}",
           BOARD_LINK_PROTO, l->fw, BOARD_LINK_VOICE_PACK, l->boot_id, l->occ, l->had_hello ? "resync" : "boot");
}

static void build_report(board_link_t *l)
{
    l->is_hello = false;
    l->body_len = 0;
    append(l, "{\"boot_id\":\"%s\",\"seq\":%" PRId64 ",\"occ\":\"0x%016" PRIx64 "\",\"events\":[",
           l->boot_id, ++l->seq, l->occ);
    for (int i = 0; i < l->event_count; i++) {
        const board_event_t *e = &l->events[i];
        char sq[3];
        board_square_name(e->sq, sq);
        append(l, "%s{\"sq\":\"%s\",\"op\":\"%s\",\"t\":%" PRId64 "}", i ? "," : "", sq, e->place ? "place" : "lift", e->t);
    }
    append(l, "]");
    if (l->dropped_id > l->committed_id) {
        append(l, ",\"overflow\":true");
    }
    if (l->input_count) {
        board_input_t in = l->inputs[0];
        append(l, ",\"input\":{\"src\":\"%s\",\"event\":\"%s\"}}",
               in == BOARD_INPUT_CHOOSE || in == BOARD_INPUT_CHOOSE_LONG ? "choose" : "clock",
               in == BOARD_INPUT_CONFIRM_LONG || in == BOARD_INPUT_CHOOSE_LONG ? "long" : "press");
        l->input_count--;
        memmove(l->inputs, l->inputs + 1, l->input_count * sizeof(l->inputs[0]));
    } else {
        append(l, ",\"input\":null}");
    }
    l->sent_event_id = l->last_event_id;
    l->dirty = false;
    l->poll_at = 0;
}

bool board_link_poll(board_link_t *l, int64_t now, board_request_t *out)
{
    if (l->mode == BOARD_LINK_HALTED || l->phase == BOARD_LINK_IN_FLIGHT) {
        return false;
    }
    if (l->phase == BOARD_LINK_BACKOFF) {
        if (now < l->retry_at) {
            return false;
        }
        // The identical body goes out again.
    } else if (l->need_hello) {
        if (now < l->hello_at) {
            return false;
        }
        build_hello(l);
        l->failures = 0;
    } else if (l->input_count || l->dirty || (l->poll_at && now >= l->poll_at)) {
        build_report(l);
        l->failures = 0;
    } else {
        return false;
    }
    l->phase = BOARD_LINK_IN_FLIGHT;
    l->sent_at = now;
    *out = (board_request_t){.path = l->is_hello ? "/v1/hello" : "/v1/report", .body = l->body, .len = l->body_len};
    return true;
}

// ---- Responses ----

static const char *str(const cJSON *o, const char *key)
{
    return cJSON_GetStringValue(cJSON_GetObjectItemCaseSensitive(o, key));
}

static void copy(char *dst, size_t size, const char *src)
{
    snprintf(dst, size, "%s", src ? src : "");
}

// Position of value in names, or 0 (the default) if it is missing or unknown.
static int lookup(const char *value, const char *const names[], int count)
{
    for (int i = 1; value && i < count; i++) {
        if (!strcmp(value, names[i])) {
            return i;
        }
    }
    return 0;
}

static bool parse_color(const char *s, unsigned *rgb)
{
    return s && strlen(s) == 7 && sscanf(s, "#%6x", rgb) == 1;
}

static void parse_led(const cJSON *item, board_led_t leds[64])
{
    static const char *const fx[] = {"solid", "blink", "breathe", "glow"};
    int sq = board_square_parse(str(item, "sq"));
    unsigned rgb;
    if (sq >= 0 && parse_color(str(item, "c"), &rgb)) {
        leds[sq] = (board_led_t){.on = true, .fx = lookup(str(item, "fx"), fx, 4), .r = rgb >> 16, .g = rgb >> 8, .b = rgb};
    }
}

static board_trail_t parse_trail(const cJSON *trail)
{
    board_trail_t t = {0};
    unsigned rgb;
    if (!parse_color(str(trail, "c"), &rgb)) {
        return t;
    }
    t.r = rgb >> 16;
    t.g = rgb >> 8;
    t.b = rgb;
    const cJSON *times = cJSON_GetObjectItemCaseSensitive(trail, "times"), *item;
    t.times = cJSON_IsNumber(times) && times->valueint > 0 ? times->valueint : 0;
    cJSON_ArrayForEach(item, cJSON_GetObjectItemCaseSensitive(trail, "path")) {
        int sq = board_square_parse(cJSON_GetStringValue(item));
        if (sq < 0 || t.len == sizeof(t.path)) {
            return (board_trail_t){0};
        }
        t.path[t.len++] = sq;
    }
    return t;
}

static bool same_trail(const board_trail_t *a, const board_trail_t *b)
{
    return a->len == b->len && !memcmp(a->path, b->path, a->len) && a->r == b->r && a->g == b->g && a->b == b->b
           && a->times == b->times;
}

static bool same_leds(const board_led_t a[64], const board_led_t b[64])
{
    for (int i = 0; i < 64; i++) {
        if (a[i].on != b[i].on || a[i].fx != b[i].fx || a[i].r != b[i].r || a[i].g != b[i].g || a[i].b != b[i].b) {
            return false;
        }
    }
    return true;
}

// The lights of a response. An animation or trail that plays once goes on to its end if the
// response (an answer to polling, for example) changes nothing about the lights.
static void apply_lights(board_link_t *l, const cJSON *root, const cJSON *leds, int64_t now)
{
    static const char *const anims[] = {"", "thinking", "ready", "start", "celebrate", "check", "promote"};
    static const int duration[] = {0, 0, 1700, 1700, 3300, 1200, 1800};
    board_view_t *v = &l->view;
    board_led_t frame[64] = {0};
    const cJSON *item;
    cJSON_ArrayForEach(item, leds) {
        parse_led(item, frame);
    }
    board_anim_t anim = lookup(str(root, "anim"), anims, 7);
    board_trail_t trail = parse_trail(cJSON_GetObjectItemCaseSensitive(root, "trail"));

    bool same = same_leds(frame, v->leds), new_trail = !same_trail(&trail, &v->trail);
    bool keep_anim = same && anim == BOARD_ANIM_NONE && (!trail.len || !new_trail) && duration[v->anim]
                     && now < l->anim_until;
    bool keep_trail = same && anim == BOARD_ANIM_NONE && !trail.len && v->trail.times && now < l->trail_until;
    memcpy(v->leds, frame, sizeof(frame));
    if (!keep_anim) {
        if (anim != v->anim || duration[anim]) { // a loop goes on without a jump
            v->anim_since = now;
        }
        v->anim = anim;
        v->anim_at = board_square_parse(str(root, "anim_at"));
        l->anim_until = now + duration[anim];
    }
    // LEDs and trail begin when the animation that hides them is over.
    int64_t since = keep_anim || duration[anim] ? l->anim_until : now;
    if (!same) {
        v->leds_changed = now;
    }
    if (!same || duration[anim] || v->leds_since > since) {
        v->leds_since = since;
    }
    if (!keep_trail) {
        if (new_trail || trail.times || duration[anim] || v->trail_since > since) {
            v->trail_since = since;
        }
        v->trail = trail;
        l->trail_until = v->trail_since + (int64_t)trail.times * BOARD_LINK_TRAIL_MS;
    }
    for (int sq = 0; sq < 64; sq++) {
        if (l->lift_id[sq] <= l->sent_event_id) {
            l->lift_id[sq] = 0; // this frame already knows about the lift
        }
    }
}

static void apply_game(board_game_t *g, const cJSON *game)
{
    memset(g, 0, sizeof(*g));
    if (!cJSON_IsObject(game)) {
        return;
    }
    const char *side = str(game, "side");
    const cJSON *level = cJSON_GetObjectItemCaseSensitive(game, "level");
    g->active = true;
    copy(g->id, sizeof(g->id), str(game, "id"));
    copy(g->fen, sizeof(g->fen), str(game, "fen"));
    copy(g->mode, sizeof(g->mode), str(game, "mode"));
    g->side = side ? side[0] : 'w';
    g->level = cJSON_IsNumber(level) ? level->valueint : 0;
    g->flip = cJSON_IsTrue(cJSON_GetObjectItemCaseSensitive(game, "flip"));
}

static void apply_sounds(board_view_t *v, const cJSON *list)
{
    const cJSON *item;
    v->sound_count = 0;
    v->sound_rev++;
    cJSON_ArrayForEach(item, list) {
        const char *key = str(item, "sys");
        if (key && v->sound_count < BOARD_LINK_MAX_SOUNDS) {
            copy(v->sounds[v->sound_count++], sizeof(v->sounds[0]), key);
        }
    }
}

static void play_local(board_link_t *l, const char *key)
{
    l->view.sound_rev++;
    l->view.sound_count = 1;
    copy(l->view.sounds[0], sizeof(l->view.sounds[0]), key);
}

static void apply_settings(board_view_t *v, const cJSON *settings)
{
    const cJSON *volume = cJSON_GetObjectItemCaseSensitive(settings, "volume");
    const cJSON *brightness = cJSON_GetObjectItemCaseSensitive(settings, "brightness");
    if (cJSON_IsNumber(volume) && volume->valueint >= 0 && volume->valueint <= 10) {
        v->volume = volume->valueint;
        v->settings_rev++;
    }
    if (cJSON_IsNumber(brightness) && brightness->valueint >= 0 && brightness->valueint <= 100) {
        v->brightness = brightness->valueint;
        v->settings_rev++;
    }
}

static void commit_events(board_link_t *l)
{
    int done = 0;
    while (done < l->event_count && l->events[done].id <= l->sent_event_id) {
        done++;
    }
    l->event_count -= done;
    memmove(l->events, l->events + done, l->event_count * sizeof(l->events[0]));
    l->committed_id = l->sent_event_id;
}

// Applies a 200 body. Returns false, without changing anything, if it is not a response of
// this protocol (for example the login page of a guest Wi-Fi).
static bool apply_response(board_link_t *l, const char *body, size_t len, int64_t now)
{
    cJSON *root = cJSON_ParseWithLength(body, len);
    const char *state = str(root, "state");
    const cJSON *commit = cJSON_GetObjectItemCaseSensitive(root, "commit");
    const cJSON *leds = cJSON_GetObjectItemCaseSensitive(root, "leds");
    if (!state || !cJSON_IsBool(commit) || !cJSON_IsArray(leds)) {
        cJSON_Delete(root);
        return false;
    }
    if (l->mode == BOARD_LINK_OFFLINE && !l->view.free_play) {
        play_local(l, "online"); // unless the response has sounds of its own
    }
    board_view_t *v = &l->view;
    v->rev++;
    copy(v->state, sizeof(v->state), state);
    v->free_play = !strcmp(state, "free_play");
    apply_lights(l, root, leds, now);
    if (!l->is_hello && cJSON_IsTrue(commit)) {
        commit_events(l);
    }

    const cJSON *voice = cJSON_GetObjectItemCaseSensitive(root, "voice");
    if (cJSON_IsArray(voice)) {
        apply_sounds(v, voice);
    }
    const cJSON *game = cJSON_GetObjectItemCaseSensitive(root, "game");
    if (game) {
        apply_game(&v->game, game);
    }
    apply_settings(v, cJSON_GetObjectItemCaseSensitive(root, "settings"));

    const cJSON *poll = cJSON_GetObjectItemCaseSensitive(root, "poll_ms");
    l->poll_at = cJSON_IsNumber(poll) && poll->valueint > 0 ? now + poll->valueint : 0;
    cJSON_Delete(root);
    return true;
}

static void request_failed(board_link_t *l, int64_t now)
{
    if (l->failing_since < 0) {
        l->failing_since = l->sent_at;
    }
    if (l->mode != BOARD_LINK_OFFLINE && now - l->failing_since < BOARD_LINK_OFFLINE_AFTER_MS) {
        l->phase = BOARD_LINK_BACKOFF;
        l->retry_at = now + backoff_ms(++l->failures);
        return;
    }
    // Give this request up. Its events are still in the buffer and go out again after the
    // resync; the backend recognises the ones it already has.
    if (l->mode != BOARD_LINK_OFFLINE) {
        l->mode = BOARD_LINK_OFFLINE;
        l->input_count = 0;
        if (!l->view.free_play) { // two people can go on without a network
            play_local(l, "offline_mode");
        }
    }
    l->need_hello = true;
    l->hello_at = now + BOARD_LINK_RECONNECT_MS;
}

void board_link_result(board_link_t *l, int status, const char *body, size_t len, int64_t now)
{
    if (l->phase != BOARD_LINK_IN_FLIGHT) {
        return;
    }
    l->phase = BOARD_LINK_IDLE;

    if (status == 200 && apply_response(l, body, len, now)) {
        l->mode = BOARD_LINK_ONLINE;
        l->failing_since = -1;
        if (l->is_hello) {
            l->need_hello = false;
            l->had_hello = true;
            l->dirty = l->event_count > 0; // the backend may have missed them
        } else {
            l->conflicts = 0;
        }
        return;
    }
    if (status == 401 || status == 426) {
        l->mode = BOARD_LINK_HALTED;
        l->input_count = 0;
        play_local(l, "need_adult");
        return;
    }
    if (!l->is_hello && status == 400) {
        l->failing_since = -1;
        return; // sending it again would not help: go on with the next change
    }
    if (!l->is_hello && status == 409) {
        l->failing_since = -1;
        l->need_hello = true;
        l->hello_at = l->conflicts ? now + backoff_ms(l->conflicts) : now; // never loop at full speed
        l->conflicts++;
        return;
    }
    // No answer, 5xx, or an answer that did not come from our backend.
    request_failed(l, now);
}

void board_link_network_up(board_link_t *l, int64_t now)
{
    if (l->phase == BOARD_LINK_BACKOFF) {
        l->retry_at = now;
    } else if (l->mode == BOARD_LINK_OFFLINE) {
        l->hello_at = now;
    }
}

board_effect_t board_link_effect(const board_link_t *l, int64_t now)
{
    if (l->mode == BOARD_LINK_HALTED) {
        return BOARD_EFFECT_ERROR;
    }
    if (l->mode == BOARD_LINK_OFFLINE) {
        return BOARD_EFFECT_OFFLINE;
    }
    if (l->phase != BOARD_LINK_IDLE && l->failures) {
        return BOARD_EFFECT_CONNECTING;
    }
    if (!l->had_hello) {
        return BOARD_EFFECT_BOOT;
    }
    if (l->phase == BOARD_LINK_IN_FLIGHT && now - l->sent_at >= BOARD_LINK_WAITING_MS) {
        return BOARD_EFFECT_WAITING;
    }
    return BOARD_EFFECT_NONE;
}

board_anim_t board_link_anim(const board_link_t *l, int64_t now)
{
    bool over = l->view.anim != BOARD_ANIM_THINKING && now >= l->anim_until;
    return over ? BOARD_ANIM_NONE : l->view.anim;
}

const board_trail_t *board_link_trail(const board_link_t *l, int64_t now)
{
    const board_trail_t *t = &l->view.trail;
    return t->len && (!t->times || now < l->trail_until) ? t : NULL;
}

board_led_t board_link_led(const board_link_t *l, int sq)
{
    board_led_t led = l->view.leds[sq];
    // Only where the backend shows nothing, or the "your turn" glow that is dark most of the time.
    if (l->lift_id[sq] && (!led.on || led.fx == BOARD_FX_GLOW)) {
        return (board_led_t){.on = true, .fx = BOARD_FX_SOLID, .r = 0x66, .g = 0x4C, .b = 0x00};
    }
    return led;
}
