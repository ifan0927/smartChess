#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#include "lights.h"
#include "strip_logic.h"

static int failures;
#define CHECK(c) ((c) ? (void)0 : (void)(failures++, printf("%s:%d: %s\n", __FILE__, __LINE__, #c)))

static board_link_t link;
static lights_t lights;
static int64_t now;
static light_frame_t frame;

static void respond(const char *body)
{
    board_request_t req;
    if (!link.need_hello) {
        link.dirty = true;
    }
    CHECK(board_link_poll(&link, now, &req));
    board_link_result(&link, 200, body, strlen(body), now);
}

static void begin(const char *body)
{
    now = 1000;
    memset(&lights, 0, sizeof(lights));
    board_link_init(&link, "test", "0123abcd", BOARD_LINK_START_OCC);
    if (body) {
        respond(body);
    }
}

static const char *move(const char *lift, const char *place)
{
    uint64_t old = link.occ, occ = old;
    occ &= lift ? ~(1ULL << board_square_parse(lift)) : ~0ULL;
    occ |= place ? 1ULL << board_square_parse(place) : 0;
    board_link_set_occ(&link, occ, now);
    return lights_moved(&lights, &link, old, now);
}

static const uint8_t *at(const char *sq)
{
    lights_render(&lights, &link, now, frame);
    return frame[board_square_parse(sq)];
}

static bool is(const char *sq, int r, int g, int b)
{
    const uint8_t *c = at(sq);
    return c[0] == r && c[1] == g && c[2] == b;
}

static int lit(void)
{
    int n = 0;
    lights_render(&lights, &link, now, frame);
    for (int i = 0; i < 64; i++) {
        n += frame[i][0] || frame[i][1] || frame[i][2];
    }
    return n;
}

// ---- The same picture as in the simulator ----

static const struct { const char *name; const light_effect_t *effect; } effects[] = {
    {"LIFT", &LIGHT_LIFT}, {"CAPTURE", &LIGHT_CAPTURE}, {"PLACE0", &LIGHT_PLACE[0]}, {"PLACE1", &LIGHT_PLACE[1]},
    {"PLACE2", &LIGHT_PLACE[2]}, {"PLACE3", &LIGHT_PLACE[3]},
    {"thinking", &LIGHT_ANIMS[BOARD_ANIM_THINKING]}, {"ready", &LIGHT_ANIMS[BOARD_ANIM_READY]},
    {"start", &LIGHT_ANIMS[BOARD_ANIM_START]}, {"celebrate", &LIGHT_ANIMS[BOARD_ANIM_CELEBRATE]},
    {"check", &LIGHT_ANIMS[BOARD_ANIM_CHECK]}, {"promote", &LIGHT_ANIMS[BOARD_ANIM_PROMOTE]},
    {"BOOT", &LIGHT_BOOT}, {"IDLE", &LIGHT_IDLE}, {"OFFLINE", &LIGHT_OFFLINE}, {"ADULT", &LIGHT_ADULT},
    {"SMILE", &LIGHT_SMILE},
};

static bool same(const char *hex, const char *what)
{
    for (int i = 0; i < 192; i++) {
        unsigned want;
        sscanf(hex + 2 * i, "%2x", &want);
        int got = frame[i / 3][i % 3];
        // Rounding, and a value at the limit below which draw() leaves a square dark.
        if (abs(got - (int)want) > 2 && (got > 6 || want > 6)) {
            printf("%s: square %d channel %d is %d, simulator %u\n", what, i / 3, i % 3, got, want);
            failures++;
            return false;
        }
    }
    return true;
}

static void test_reference(const char *path)
{
    static char line[2000];
    int compared = 0, seen = 0;
    FILE *f = fopen(path, "r");
    if (!f) {
        printf("no reference\n");
        exit(1);
    }
    while (fgets(line, sizeof(line), f) && failures < 10) {
        char name[20], sq[3], from[3], hex[400], what[80];
        int t;
        line[strcspn(line, "\n")] = 0;
        if (sscanf(line, "effect %19s %2s %2s %d %399s", name, sq, from, &t, hex) == 5) {
            light_about_t about = light_about(board_square_parse(sq), board_square_parse(from));
            about.pieces = BOARD_LINK_START_OCC;
            memset(frame, 0, sizeof(frame));
            for (size_t i = 0; i < sizeof(effects) / sizeof(effects[0]); i++) {
                if (!strcmp(name, effects[i].name)) {
                    light_draw(effects[i].effect, t, &about, frame);
                    seen |= 1 << i;
                }
            }
            snprintf(what, sizeof(what), "%s %s %d ms", name, sq, t);
            compared += same(hex, what);
        } else if (!strncmp(line, "response ", 9)) {
            static char body[sizeof(line)];
            strcpy(body, line + 9);
            begin(body);
            lights.touched = now;
            memset(sq, 0, sizeof(sq));
        } else if (sscanf(line, "frame %d %2s %399s", &t, from, hex) == 3) {
            if (from[0] != '-' && !sq[0]) {
                strcpy(sq, from);
                now = 1000;
                move(sq, NULL);
            }
            now = 1000 + t;
            lights_render(&lights, &link, now, frame);
            snprintf(what, sizeof(what), "response, lifted %s, %d ms", from, t);
            compared += same(hex, what);
        }
    }
    fclose(f);
    CHECK(seen == (1 << sizeof(effects) / sizeof(effects[0])) - 1);
    CHECK(compared > 1000);
    printf("%d pictures compared with the simulator\n", compared);
}

// ---- Rules ----

#define HEAD "{\"state\":\"await_player\",\"commit\":true,\"leds\":["

static void test_moves(void)
{
    begin(HEAD "]}");
    CHECK(!move("e2", NULL) && lights.effects[0].effect == &LIGHT_LIFT);
    CHECK(is("e2", 0x66, 0x4C, 0));
    now += 300;
    CHECK(!move(NULL, "e4") && lights.effect_count == 1 && lights.effects[0].effect == &LIGHT_PLACE[0]);
    CHECK(lights.effects[0].about.from_y == 6);
    now += 2000;
    CHECK(lit() == 1 && is("e2", 0x66, 0x4C, 0)); // until the backend answers
    respond(HEAD "]}");
    CHECK(lit() == 0);
    // Put back: no effect.
    move("d2", NULL);
    move(NULL, "d2");
    CHECK(lights.effect_count == 0);
    // Capture, in either order of lifting.
    move("d7", NULL), move("e4", NULL), move(NULL, "d7");
    CHECK(lights.effect_count == 1 && lights.effects[0].effect == &LIGHT_CAPTURE);
    now += 2000;
    move("a2", NULL), move("b8", NULL), move(NULL, "b8");
    CHECK(lights.effect_count == 1 && lights.effects[0].effect == &LIGHT_CAPTURE);
}

static void test_backend_wins(void)
{
    // d2 is where the ring of e2 is, and is dark in the second half of the blink.
    begin(HEAD "{\"sq\":\"d2\",\"c\":\"#00FF00\",\"fx\":\"blink\"}]}");
    now += 300;
    move("e2", NULL);
    now += 300;
    CHECK(is("d2", 0, 0, 0) && at("f2")[2] > 50);
    now -= 250;
    CHECK(is("d2", 0, 255, 0));
}

static void test_poll_during_animation(void)
{
    begin(HEAD "{\"sq\":\"a1\",\"c\":\"#00FF00\",\"fx\":\"blink\"}],\"anim\":\"start\",\"trail\":{\"path\":[\"a1\",\"a2\"],\"c\":\"#0000FF\"}}");
    now += 1000;
    respond(HEAD "{\"sq\":\"a1\",\"c\":\"#00FF00\",\"fx\":\"blink\"}],\"trail\":{\"path\":[\"a1\",\"a2\"],\"c\":\"#0000FF\"}}");
    CHECK(board_link_anim(&link, now) == BOARD_ANIM_START);
    CHECK(link.view.leds_since == 2700 && link.view.trail_since == 2700);
    now = 4800; // the same screen again does not restart the trail
    respond(HEAD "{\"sq\":\"a1\",\"c\":\"#00FF00\",\"fx\":\"blink\"}],\"trail\":{\"path\":[\"a1\",\"a2\"],\"c\":\"#0000FF\"}}");
    CHECK(link.view.leds_since == 2700 && link.view.trail_since == 2700);
    // Another screen stops an animation, and its lights begin at once.
    respond(HEAD "],\"anim\":\"celebrate\"}");
    now += 100;
    respond(HEAD "{\"sq\":\"b1\",\"c\":\"#00FF00\"}]}");
    CHECK(link.view.leds_since == now && link.view.trail_since == now && is("b1", 0, 255, 0));
    // Thinking goes on without a jump.
    respond(HEAD "],\"anim\":\"thinking\"}");
    int64_t since = now;
    now += 500;
    respond(HEAD "],\"anim\":\"thinking\"}");
    CHECK(link.view.anim_since == since);
}

static void test_signs(void)
{
    begin(NULL);
    now = 2500;
    CHECK(lit() > 20); // sunrise
    link.mode = BOARD_LINK_OFFLINE;
    CHECK(at("d2")[2] && is("d1", 0, 0, 0));
    link.mode = BOARD_LINK_HALTED;
    CHECK(is("d8", 255, 0, 0));
}

static void test_idle(void)
{
    begin(HEAD "{\"sq\":\"a1\",\"c\":\"#00FF00\"}]}");
    now += LIGHTS_IDLE_MS;
    CHECK(is("a1", 0, 255, 0));
    now += 1;
    CHECK(at("a1")[1] < 30);
    now += LIGHTS_DARK_MS;
    CHECK(lit() == 0);
    lights_pressed(&lights, &link, BOARD_INPUT_CONFIRM, now);
    CHECK(is("a1", 0, 255, 0));
    now += LIGHTS_DARK_MS + 1;
    CHECK(lit() == 0);
    respond(HEAD "{\"sq\":\"b1\",\"c\":\"#00FF00\"}]}");
    CHECK(is("b1", 0, 255, 0));
}

static void test_free_play(void)
{
    begin("{\"state\":\"free_play\",\"commit\":true,\"leds\":[]}");
    CHECK(lit() == 0);
    move("e2", NULL);
    CHECK(!move(NULL, "e4"));
    move("d7", NULL), move("e4", NULL);
    const char *s = move(NULL, "d7");
    CHECK(s && !strcmp(s, "player_captures_family"));
    link.mode = BOARD_LINK_OFFLINE; // works without a network, and without its sign
    now += 3000;
    CHECK(lit() == 0);
    CHECK(!lights_pressed(&lights, &link, BOARD_INPUT_CHOOSE, now));
    CHECK(lights.place == 1 && lights.effects[0].effect == &LIGHT_PLACE[1]);
    s = lights_pressed(&lights, &link, BOARD_INPUT_CONFIRM, now);
    CHECK(s && !strcmp(s, "win_family"));
    now += 4000;
    CHECK(lit() == 26); // the smile
    now += 2000;
    CHECK(lit() == 0);
    s = move(NULL, "e2");
    CHECK(s && !strcmp(s, "game_start_family") && lights.free_anim == BOARD_ANIM_START);
    now += 300;
    CHECK(lit() > 0);
    CHECK(!move("a2", NULL) && lights.free_anim == BOARD_ANIM_NONE);
    // Remembered after a power-on without a network.
    begin(NULL);
    link.view.free_play = true;
    CHECK(lit() == 0);
}

// The whole board at once (the `setup` command, or a strip that answers late).
static void test_many_pieces(void)
{
    begin(HEAD "]}");
    board_link_set_occ(&link, 0, now);
    lights_moved(&lights, &link, BOARD_LINK_START_OCC, now);
    board_link_set_occ(&link, ~0ULL, now);
    lights_moved(&lights, &link, 0, now);
    CHECK(lights.effect_count == LIGHTS_MAX_EFFECTS);
    lit();
}

static void test_current(void)
{
    uint8_t out[192];
    memset(frame, 255, sizeof(frame));
    CHECK(strip_render(frame[0], out, 64, 255, 1200) <= 1200);
}

int main(int argc, char **argv)
{
    (void)argc;
    test_reference(argv[1]);
    test_moves();
    test_backend_wins();
    test_poll_during_animation();
    test_signs();
    test_idle();
    test_free_play();
    test_many_pieces();
    test_current();
    printf(failures ? "%d FAILED\n" : "lights: all tests passed\n", failures);
    return failures != 0;
}
