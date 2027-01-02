#include "effects.h"

#include <math.h>
#include <stdbool.h>
#include <stddef.h>
#include <stdlib.h>

// Only float, never double: the ESP32-S3 has no hardware for double, the ESP32-C3 for neither.
#define PI 3.14159265f

static const light_t PURPLE = {150, 40, 255}, PINK = {255, 30, 120}; // decoration only
static const light_t RED = {255, 0, 0}, GREEN = {0, 255, 0}, BLUE = {0, 128, 255}, YELLOW = {255, 190, 0};
static const light_t WHITE = {255, 255, 255}, OFF = {0, 0, 0};

static float clamp(float v) { return v < 0 ? 0 : v > 1 ? 1 : v; }

static light_t mul(light_t c, float f)
{
    f = clamp(f);
    return (light_t){c.r * f, c.g * f, c.b * f};
}

static light_t add(light_t a, light_t b)
{
    return (light_t){fminf(255, a.r + b.r), fminf(255, a.g + b.g), fminf(255, a.b + b.b)};
}

static light_t mix(light_t a, light_t b, float f)
{
    f = clamp(f);
    return (light_t){a.r + (b.r - a.r) * f, a.g + (b.g - a.g) * f, a.b + (b.b - a.b) * f};
}

// Pseudo random 0-1, the same numbers as in the reference.
static float rnd(int a, int b)
{
    uint32_t h = (uint32_t)(a + 1) * 0x9E3779B1u ^ (uint32_t)(b + 1) * 0x85EBCA6Bu;
    h = (h ^ h >> 15) * 0x2C1B3C6Du;
    return (float)((h ^ h >> 16) & 0xFFFF) / 65536;
}

static float hue_channel(int n, float h)
{
    float k = fmodf(n + fmodf(h, 360) / 30, 12);
    return 255 * (0.5f - 0.5f * fmaxf(-1, fminf(fminf(k - 3, 9 - k), 1)));
}

static light_t hue(float h) { return (light_t){hue_channel(0, h), hue_channel(8, h), hue_channel(4, h)}; }

static float length(float dx, float dy) { return sqrtf(dx * dx + dy * dy); }
static float dist(int x, int y, const light_about_t *c) { return length(x - c->x, y - c->y); }

// Brightness at distance d of a ring with radius r that is w squares wide on either side.
static float ring(float d, float r, float w) { return fmaxf(0, 1 - fabsf(d - r) / w); }

// One byte per row from the top, the highest bit is the a-file.
static bool picture(const uint8_t rows[8], int x, int y) { return rows[y] >> (7 - x) & 1; }

static const uint8_t SMILE[8] = {0x3C, 0x42, 0xA5, 0x81, 0xA5, 0x99, 0x42, 0x3C};
static const uint8_t CROWN[8] = {0x00, 0x99, 0x99, 0xDB, 0xFF, 0xFF, 0x7E, 0x00};
static const uint8_t WIFI[8] = {0x3C, 0x42, 0x99, 0x24, 0x00, 0x18, 0x18, 0x00};
static const uint8_t EXCLAMATION[8] = {0x18, 0x18, 0x18, 0x18, 0x18, 0x00, 0x18, 0x18};

// ---- A piece moves: decoration ----

static light_t lift(int x, int y, float t, const light_about_t *c)
{
    return mul(PURPLE, ring(dist(x, y, c), 2.4f * (1 - t / 0.5f), 0.9f));
}

static light_t capture(int x, int y, float t, const light_about_t *c)
{
    int dx = abs(x - c->x), dy = abs(y - c->y);
    return dx && dy && dx != dy ? OFF : mul(PINK, ring(dx > dy ? dx : dy, t * 6, 1) * (1 - t));
}

static light_t cross(int x, int y, float t, const light_about_t *c)
{
    if (x != c->x && y != c->y) {
        return OFF;
    }
    float a = dist(x, y, c), r = t / 0.8f * 6;
    return a <= r ? mul(PURPLE, (1 - (r - a) / 2.2f) * (1 - a / 6)) : OFF;
}

static light_t ripple(int x, int y, float t, const light_about_t *c)
{
    float r = t * 5;
    return mul(PURPLE, ring(dist(x, y, c), r, 1.1f) * (1 - r / 4));
}

// A light with a tail, `head` squares after it left the square the piece came from.
static float runner(int x, int y, float head, const light_about_t *c)
{
    int dx = c->x - c->from_x, dy = c->y - c->from_y;
    int n = abs(dx) > abs(dy) ? abs(dx) : abs(dy);
    n = n ? n : 1;
    for (int i = n; i >= 0; i--) {
        // Rounds halves up, like Math.round().
        if (floorf(c->from_x + (float)(dx * i) / n + 0.5f) == x && floorf(c->from_y + (float)(dy * i) / n + 0.5f) == y) {
            return head >= i ? clamp(1 - (head - i) / 3) : 0;
        }
    }
    return 0;
}

static light_t comet(int x, int y, float t, const light_about_t *c)
{
    float u = t - 0.45f;
    return add(mul(PURPLE, runner(x, y, t * 9, c)),
               mul(PINK, u > 0 ? ring(dist(x, y, c), u * 4, 0.9f) * (1 - u / 0.65f) * 0.8f : 0));
}

static light_t stars(int x, int y, float t, const light_about_t *c)
{
    float d = dist(x, y, c);
    if (d > 2.9f || (d > 0 && rnd(y * 8 + x, c->x * 8 + c->y) > 0.6f)) {
        return OFF;
    }
    float e = (t - (d > 0 ? rnd(x * 8 + y, c->y) * 0.54f : 0)) / 0.36f;
    return e > 0 && e < 1 ? mul(PURPLE, sinf(PI * e)) : OFF;
}

const light_effect_t LIGHT_LIFT = {500, lift};
const light_effect_t LIGHT_CAPTURE = {1000, capture};
const light_effect_t LIGHT_PLACE[LIGHT_PLACE_COUNT] = {{800, cross}, {800, ripple}, {1100, comet}, {900, stars}};

// ---- `anim` of the protocol ----

static light_t thinking(int x, int y, float t, const light_about_t *c)
{
    static const uint8_t circle[12] = {0x22, 0x32, 0x42, 0x52, 0x53, 0x54, 0x55, 0x45, 0x35, 0x25, 0x24, 0x23};
    (void)c;
    for (int i = 0; i < 12; i++) {
        if (circle[i] == (x << 4 | y)) {
            int a = ((int)(t / 0.09f) - i + 12) % 12;
            return a < 4 ? mul(BLUE, 1 - a * 0.24f) : OFF;
        }
    }
    return OFF;
}

static light_t ready(int x, int y, float t, const light_about_t *c)
{
    return (int)(t / 0.28f) % 2 == 0 && c->pieces >> ((7 - y) * 8 + x) & 1 ? WHITE : OFF;
}

static light_t start(int x, int y, float t, const light_about_t *c)
{
    (void)c;
    if (t < 0.7f) {
        return mul(GREEN, ring(y < 7 - y ? y : 7 - y, t / 0.7f * 3.5f, 1.1f));
    }
    return mul(GREEN, ring(length(x - 3.5f, y - 3.5f), (t - 0.7f) * 6, 1.3f) * (1.7f - t));
}

static light_t burst(int x, int y, float t, int cx, int cy, float h)
{
    if (t <= 0 || t >= 0.9f) {
        return OFF;
    }
    float d = length(x - cx, y - cy);
    return mul(hue(h + d * 15), ring(d, t * 4, 1) * (1 - t / 0.9f));
}

static light_t celebrate(int x, int y, float t, const light_about_t *about)
{
    static const int8_t rockets[3][2] = {{2, 2}, {5, 1}, {4, 4}};
    light_t c = OFF;
    (void)about;
    for (int i = 0; i < 3; i++) {
        int cx = rockets[i][0], cy = rockets[i][1];
        float u = t - i * 1.05f;
        if (x == cx && u > 0 && u < 0.35f) {
            c = add(c, mul(WHITE, ring(y, 8 - u / 0.35f * (8 - cy), 1) * 0.8f));
        }
        c = add(c, burst(x, y, u - 0.35f, cx, cy, i * 120 + 300));
    }
    return c;
}

static light_t check(int x, int y, float t, const light_about_t *c)
{
    float d = dist(x, y, c);
    return d < 0.1f ? RED : mul(RED, ring(d, 6 * (1 - t / 1.2f), 1) * 0.6f);
}

static light_t promote(int x, int y, float t, const light_about_t *c)
{
    if (t < 1.3f) {
        return picture(CROWN, x, y) && t * 8 > 7 - y ? mul(YELLOW, 0.8f) : OFF;
    }
    return mul(YELLOW, ring(dist(x, y, c), 6 * (1 - (t - 1.3f) / 0.5f), 1));
}

const light_effect_t LIGHT_ANIMS[] = {
    [BOARD_ANIM_THINKING] = {1080, thinking},
    [BOARD_ANIM_READY] = {1700, ready},
    [BOARD_ANIM_START] = {1700, start},
    [BOARD_ANIM_CELEBRATE] = {3300, celebrate},
    [BOARD_ANIM_CHECK] = {1200, check},
    [BOARD_ANIM_PROMOTE] = {1800, promote},
};

// ---- The board on its own ----

static light_t boot(int x, int y, float t, const light_about_t *c)
{
    (void)c;
    float h = t * 3.2f - (7 - y) - fabsf(x - 3.5f) * 0.35f;
    return mul(mix(PINK, PURPLE, (7 - y) / 7.0f), fminf(h / 2, 0.55f) * (t > 3.2f ? 1 - (t - 3.2f) / 0.8f : 1));
}

static light_t idle(int x, int y, float t, const light_about_t *c)
{
    (void)c;
    int s = x * 8 + y;
    if (rnd(s, 4) >= 0.3f) {
        return OFF;
    }
    float u = fmodf(t / 8 + rnd(s, 7), 1);
    return u < 0.3f ? mul(PURPLE, 0.3f * sinf(PI * u / 0.3f)) : OFF;
}

static light_t offline(int x, int y, float t, const light_about_t *c)
{
    (void)c;
    return picture(WIFI, x, y) ? mul(PURPLE, 0.6f + 0.4f * cosf(t / 3 * 2 * PI)) : OFF;
}

static light_t adult(int x, int y, float t, const light_about_t *c)
{
    (void)t, (void)c;
    return picture(EXCLAMATION, x, y) ? RED : OFF;
}

static light_t smile(int x, int y, float t, const light_about_t *c)
{
    (void)t, (void)c;
    return picture(SMILE, x, y) ? YELLOW : OFF;
}

const light_effect_t LIGHT_BOOT = {4000, boot};
const light_effect_t LIGHT_IDLE = {8000, idle};
const light_effect_t LIGHT_OFFLINE = {3000, offline};
const light_effect_t LIGHT_ADULT = {1000, adult};
const light_effect_t LIGHT_SMILE = {1700, smile};

// ---- Drawing ----

light_about_t light_about(int sq, int from)
{
    from = from < 0 ? sq : from;
    return (light_about_t){.x = sq % 8, .y = 7 - sq / 8, .from_x = from % 8, .from_y = 7 - from / 8};
}

static uint8_t sum(uint8_t old, float v)
{
    float s = old + v + 0.5f;
    return s > 255 ? 255 : (uint8_t)s;
}

void light_draw(const light_effect_t *effect, int64_t t_ms, const light_about_t *about, light_frame_t frame)
{
    static const light_about_t nothing = {0};
    if (t_ms < 0 || t_ms > effect->len_ms) {
        return;
    }
    for (int sq = 0; sq < 64; sq++) {
        light_t c = effect->f(sq % 8, 7 - sq / 8, t_ms / 1000.0f, about ? about : &nothing);
        if (c.r >= 5 || c.g >= 5 || c.b >= 5) {
            frame[sq][0] = sum(frame[sq][0], c.r);
            frame[sq][1] = sum(frame[sq][1], c.g);
            frame[sq][2] = sum(frame[sq][2], c.b);
        }
    }
}
