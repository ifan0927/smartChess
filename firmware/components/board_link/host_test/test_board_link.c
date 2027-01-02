// Runs the protocol logic on a PC with a fake clock and hand-written backend answers.
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#include "board_link.h"
#include "button.h"
#include "cJSON.h"

#define CHECK(cond) do { if (!(cond)) { printf("FAIL %s:%d: %s\n", __FILE__, __LINE__, #cond); exit(1); } } while (0)

#define OK_KEEP "{\"state\":\"await_player\",\"commit\":false,\"leds\":[]}"
#define OK_COMMIT "{\"state\":\"await_player\",\"commit\":true,\"leds\":[]}"
#define SQ(name) (1ULL << board_square_parse(name))

static board_link_t link;
static board_request_t req;
static int64_t now;

static bool has(const char *text) { return strstr(req.body, text) != NULL; }
static bool poll(void) { return board_link_poll(&link, now, &req); }
static void answer(int status, const char *body) { board_link_result(&link, status, body, body ? strlen(body) : 0, now); }

static void boot(void)
{
    now = 1000;
    board_link_init(&link, "0.1.0", "9f2c1a7e", BOARD_LINK_START_OCC);
}

static void go_online(void)
{
    boot();
    CHECK(poll() && !strcmp(req.path, "/v1/hello"));
    answer(200, OK_KEEP);
    CHECK(!poll());
}

static void test_hello(void)
{
    boot();
    CHECK(board_link_effect(&link, now) == BOARD_EFFECT_BOOT);
    CHECK(poll());
    CHECK(!strcmp(req.body, "{\"proto\":1,\"fw\":\"0.1.0\",\"voice_pack\":1,\"boot_id\":\"9f2c1a7e\","
                            "\"occ\":\"0xffff00000000ffff\",\"reason\":\"boot\"}"));
    CHECK(req.len == strlen(req.body));
    CHECK(!poll()); // one request in flight
    answer(200, OK_KEEP);
    CHECK(board_link_effect(&link, now) == BOARD_EFFECT_NONE);
    CHECK(!poll());
}

static void test_move(void)
{
    go_online();
    uint64_t lifted = BOARD_LINK_START_OCC & ~SQ("e2");
    now = 5000;
    board_link_set_occ(&link, lifted, now);
    CHECK(poll() && !strcmp(req.path, "/v1/report"));
    CHECK(!strcmp(req.body, "{\"boot_id\":\"9f2c1a7e\",\"seq\":1,\"occ\":\"0xffff00000000efff\","
                            "\"events\":[{\"sq\":\"e2\",\"op\":\"lift\",\"t\":5000}],\"input\":null}"));
    // Changes made meanwhile wait for the answer.
    now = 5600;
    board_link_set_occ(&link, lifted | SQ("e4"), now);
    board_link_input(&link, BOARD_INPUT_CONFIRM);
    CHECK(!poll());
    CHECK(board_link_effect(&link, now) == BOARD_EFFECT_WAITING);
    answer(200, OK_KEEP);
    // Not committed: the lift is sent again together with the place and the press.
    CHECK(poll());
    CHECK(has("\"seq\":2,\"occ\":\"0xffff00001000efff\""));
    CHECK(has("[{\"sq\":\"e2\",\"op\":\"lift\",\"t\":5000},{\"sq\":\"e4\",\"op\":\"place\",\"t\":5600}]"));
    CHECK(has("\"input\":{\"src\":\"clock\",\"event\":\"press\"}}"));
    // commit removes only what was in the request.
    now = 5700;
    board_link_set_occ(&link, (lifted | SQ("e4")) & ~SQ("d7"), now);
    answer(200, OK_COMMIT);
    CHECK(poll());
    CHECK(has("\"events\":[{\"sq\":\"d7\",\"op\":\"lift\",\"t\":5700}],\"input\":null"));
    answer(200, OK_COMMIT);
    CHECK(!poll());
    board_link_input(&link, BOARD_INPUT_CONFIRM_LONG);
    CHECK(poll() && has("\"events\":[],\"input\":{\"src\":\"clock\",\"event\":\"long\"}"));
    answer(200, OK_KEEP);
    board_link_input(&link, BOARD_INPUT_CHOOSE);
    board_link_input(&link, BOARD_INPUT_CHOOSE_LONG);
    CHECK(poll() && has("\"input\":{\"src\":\"choose\",\"event\":\"press\"}"));
    answer(200, OK_KEEP);
    CHECK(poll() && has("\"input\":{\"src\":\"choose\",\"event\":\"long\"}"));
}

static void test_events_have_distinct_times(void)
{
    go_online();
    board_link_set_occ(&link, (BOARD_LINK_START_OCC & ~SQ("h1")) | SQ("a4"), 2000);
    CHECK(poll() && has("{\"sq\":\"h1\",\"op\":\"lift\",\"t\":2000},{\"sq\":\"a4\",\"op\":\"place\",\"t\":2001}"));
}

static void test_retry_same_body(void)
{
    go_online();
    board_link_input(&link, BOARD_INPUT_CONFIRM);
    CHECK(poll());
    char first[BOARD_LINK_REQUEST_SIZE];
    strcpy(first, req.body);
    static const int waits[] = {1000, 2000, 4000, 8000, 8000};
    for (int i = 0; i < 5; i++) {
        answer(i % 2 ? 500 : 0, NULL);
        CHECK(board_link_effect(&link, now) == BOARD_EFFECT_CONNECTING);
        board_link_set_occ(&link, i % 2 ? BOARD_LINK_START_OCC : 0, now); // must not leak into the retry
        now += waits[i] - 1;
        CHECK(!poll());
        now += 1;
        CHECK(poll() && !strcmp(req.body, first));
    }
    answer(200, OK_KEEP);
    CHECK(board_link_effect(&link, now) == BOARD_EFFECT_NONE);
    CHECK(poll() && has("\"seq\":2"));
}

static void send_and_answer(const char *body)
{
    board_link_input(&link, BOARD_INPUT_CONFIRM);
    CHECK(poll());
    answer(200, body);
}

// Two people playing freely do not need a network: no sound about it.
static void test_offline_in_free_play(void)
{
    go_online();
    send_and_answer("{\"state\":\"free_play\",\"commit\":true,\"leds\":[]}");
    CHECK(link.view.free_play);
    uint32_t sounds = link.view.sound_rev;
    board_link_set_occ(&link, BOARD_LINK_START_OCC & ~SQ("e2"), now);
    CHECK(poll());
    while (link.mode == BOARD_LINK_ONLINE) {
        now += 300;
        answer(0, NULL);
        while (link.mode == BOARD_LINK_ONLINE && !poll()) {
            now += 10;
        }
    }
    CHECK(link.view.sound_rev == sounds && link.view.free_play);
}

static void test_offline_and_back(void)
{
    go_online();
    now = 10000;
    board_link_set_occ(&link, BOARD_LINK_START_OCC & ~SQ("e2"), now);
    uint32_t sounds = link.view.sound_rev;
    int64_t start = now;
    CHECK(poll());
    while (link.mode == BOARD_LINK_ONLINE) {
        now += 300;
        answer(0, NULL);
        while (link.mode == BOARD_LINK_ONLINE && !poll()) {
            now += 10;
        }
        CHECK(now - start < 45000);
    }
    CHECK(now - start >= 30000);
    CHECK(board_link_effect(&link, now) == BOARD_EFFECT_OFFLINE);
    CHECK(link.view.sound_rev == sounds + 1 && !strcmp(link.view.sounds[0], "offline_mode"));

    board_link_input(&link, BOARD_INPUT_CONFIRM); // dropped
    now += 14999;
    CHECK(!poll());
    now += 1;
    CHECK(poll() && !strcmp(req.path, "/v1/hello") && has("\"reason\":\"resync\""));
    answer(503, NULL);
    CHECK(!poll());
    CHECK(link.view.sound_rev == sounds + 1); // said only once
    board_link_network_up(&link, now);
    CHECK(poll() && has("resync"));
    CHECK(board_link_effect(&link, now) == BOARD_EFFECT_OFFLINE);
    answer(200, OK_KEEP);
    CHECK(link.view.sound_rev == sounds + 2 && !strcmp(link.view.sounds[0], "online"));
    CHECK(board_link_effect(&link, now) == BOARD_EFFECT_NONE);
    // The uncommitted event follows at once, seq keeps counting, the press is gone.
    CHECK(poll() && has("\"seq\":2") && has("\"sq\":\"e2\"") && has("\"input\":null"));
}

static void test_offline_boot(void)
{
    boot();
    while (link.mode == BOARD_LINK_ONLINE) {
        if (poll()) {
            answer(0, NULL);
        }
        now += 100;
        CHECK(now < 60000);
    }
    board_link_network_up(&link, now);
    CHECK(poll() && has("\"reason\":\"boot\"")); // still the first hello of this boot
}

static void test_network_up_skips_backoff(void)
{
    boot();
    CHECK(poll());
    answer(0, NULL);
    CHECK(!poll());
    board_link_network_up(&link, now);
    CHECK(poll());
}

static void test_client_errors(void)
{
    go_online();
    now = 2000;
    board_link_set_occ(&link, BOARD_LINK_START_OCC & ~SQ("e2"), now);
    CHECK(poll());
    answer(409, "{\"error\":{\"code\":\"need_hello\",\"message\":\"\"}}");
    CHECK(poll() && !strcmp(req.path, "/v1/hello") && has("resync"));
    answer(200, OK_KEEP);
    CHECK(poll() && has("\"sq\":\"e2\""));
    answer(409, "{}"); // twice in a row: slow down
    CHECK(!poll());
    now += 1000;
    CHECK(poll() && !strcmp(req.path, "/v1/hello"));
    answer(200, OK_KEEP);
    CHECK(poll());
    answer(400, "{}"); // not retried, goes on with the next change
    now += 60000;
    CHECK(!poll());
    board_link_input(&link, BOARD_INPUT_CONFIRM);
    CHECK(poll() && has("\"sq\":\"e2\"") && has("press"));
    answer(401, "{}");
    now += 600000;
    board_link_network_up(&link, now);
    CHECK(!poll());
    CHECK(board_link_effect(&link, now) == BOARD_EFFECT_ERROR);
    CHECK(!strcmp(link.view.sounds[0], "need_adult"));
}

static void test_foreign_answers_are_failures(void)
{
    static const char *const bodies[] = {"<html>Log in to this Wi-Fi</html>", "", "{}", "[]", "{\"state\":\"menu\",\"commit\":true,\"leds\":["};
    for (int i = 0; i < 5; i++) {
        go_online();
        uint32_t rev = link.view.rev;
        board_link_input(&link, BOARD_INPUT_CONFIRM);
        CHECK(poll());
        answer(200, bodies[i]);
        CHECK(link.view.rev == rev && board_link_effect(&link, now) == BOARD_EFFECT_CONNECTING);
    }
    static const int statuses[] = {302, 403, 404, 429};
    for (int i = 0; i < 4; i++) {
        go_online();
        board_link_input(&link, BOARD_INPUT_CONFIRM);
        CHECK(poll());
        answer(statuses[i], "{}");
        now += 1000;
        CHECK(poll() && has("\"seq\":1"));
    }
}

static void test_poll_ms(void)
{
    go_online();
    board_link_input(&link, BOARD_INPUT_CONFIRM);
    CHECK(poll());
    answer(200, "{\"state\":\"opponent_thinking\",\"commit\":true,\"leds\":[],\"anim\":\"thinking\",\"poll_ms\":500}");
    CHECK(board_link_anim(&link, now) == BOARD_ANIM_THINKING);
    now += 499;
    CHECK(!poll());
    now += 1;
    CHECK(poll() && has("\"seq\":2") && has("\"events\":[],\"input\":null"));
    answer(200, "{\"state\":\"game_over\",\"commit\":true,\"leds\":[],\"anim\":\"celebrate\"}");
    CHECK(board_link_anim(&link, now) == BOARD_ANIM_CELEBRATE);
    now += 5000;
    CHECK(!poll());
    CHECK(board_link_anim(&link, now) == BOARD_ANIM_NONE);
}

static bool local_light(const char *name)
{
    board_led_t led = board_link_led(&link, board_square_parse(name));
    return led.on && led.fx == BOARD_FX_SOLID && led.r == 0x66 && led.g == 0x4C && led.b == 0;
}

static void test_lifted_square_lights_at_once(void)
{
    go_online();
    board_link_input(&link, BOARD_INPUT_CONFIRM);
    CHECK(poll());
    answer(200, "{\"state\":\"await_player\",\"commit\":true,\"leds\":[{\"sq\":\"e2\",\"c\":\"#FFBE00\",\"fx\":\"glow\"},"
                "{\"sq\":\"d7\",\"c\":\"#FF0000\",\"fx\":\"blink\"}]}");
    CHECK(!local_light("e2"));
    board_link_input(&link, BOARD_INPUT_CHOOSE);
    CHECK(poll());
    uint64_t occ = BOARD_LINK_START_OCC & ~SQ("e2");
    board_link_set_occ(&link, occ, now);
    CHECK(local_light("e2"));
    answer(200, OK_KEEP); // belongs to a request from before the lift
    CHECK(local_light("e2"));
    CHECK(poll() && has("\"sq\":\"e2\""));
    answer(0, NULL); // stays while the request is repeated
    CHECK(local_light("e2"));
    now += 1000;
    CHECK(poll());
    answer(200, "{\"state\":\"await_player\",\"commit\":false,\"leds\":[{\"sq\":\"e4\",\"c\":\"#00FF00\"}]}");
    CHECK(!board_link_led(&link, board_square_parse("e2")).on);
    CHECK(board_link_led(&link, board_square_parse("e4")).g == 0xFF);

    // Put back before the answer: off again.
    board_link_set_occ(&link, occ & ~SQ("d2"), now);
    CHECK(local_light("d2"));
    board_link_set_occ(&link, occ, now);
    CHECK(!board_link_led(&link, board_square_parse("d2")).on);

    // Anything else the backend shows there wins: red means "take this away".
    answer(200, "{\"state\":\"await_opponent_sync\",\"commit\":false,\"leds\":[{\"sq\":\"d7\",\"c\":\"#FF0000\",\"fx\":\"blink\"}]}");
    CHECK(poll());
    answer(200, "{\"state\":\"await_opponent_sync\",\"commit\":false,\"leds\":[{\"sq\":\"d7\",\"c\":\"#FF0000\",\"fx\":\"blink\"}]}");
    board_link_set_occ(&link, occ & ~SQ("d7"), now);
    CHECK(!local_light("d7") && board_link_led(&link, board_square_parse("d7")).r == 0xFF);

    // Lifted while offline: a resync answer knows about it through occ.
    link.need_hello = true;
    board_link_set_occ(&link, link.occ & ~SQ("a1"), now);
    CHECK(poll() && !strcmp(req.path, "/v1/hello") && local_light("a1"));
    answer(200, OK_KEEP);
    CHECK(!local_light("a1") && link.event_count > 0);
}

static void test_light_effects(void)
{
#define LEDS_A "\"leds\":[{\"sq\":\"a1\",\"c\":\"#FFFFFF\",\"fx\":\"breathe\"},{\"sq\":\"b1\",\"c\":\"#FFFFFF\",\"fx\":\"sparkle\"}]"
#define HEAD "{\"state\":\"choose_side\",\"commit\":true,"
    go_online();
    send_and_answer(HEAD LEDS_A ",\"anim\":\"ready\",\"trail\":{\"path\":[\"e2\",\"e3\",\"e4\"],\"c\":\"#0080FF\",\"times\":2}}");
    CHECK(link.view.leds[0].fx == BOARD_FX_BREATHE);
    CHECK(link.view.leds[1].on && link.view.leds[1].fx == BOARD_FX_SOLID); // unknown = solid
    const board_trail_t *t = board_link_trail(&link, now);
    CHECK(t && t->len == 3 && t->path[2] == board_square_parse("e4") && t->b == 0xFF && t->times == 2);
    // Polling does not cut them short ...
    now += 1000;
    send_and_answer(HEAD LEDS_A "}");
    CHECK(board_link_anim(&link, now) == BOARD_ANIM_READY && board_link_trail(&link, now));
    now += 700;
    CHECK(board_link_anim(&link, now) == BOARD_ANIM_NONE && board_link_trail(&link, now));
    CHECK(link.view.trail_since == now && link.view.leds_since == now); // they begin after the animation
    now += 3000;
    CHECK(!board_link_trail(&link, now));
    // ... but other lights do.
    send_and_answer(HEAD LEDS_A ",\"anim\":\"start\"}");
    CHECK(board_link_anim(&link, now) == BOARD_ANIM_START);
    send_and_answer(HEAD "\"leds\":[]}");
    CHECK(board_link_anim(&link, now) == BOARD_ANIM_NONE);
    send_and_answer(HEAD "\"leds\":[],\"anim\":\"check\",\"anim_at\":\"e1\"}");
    CHECK(board_link_anim(&link, now) == BOARD_ANIM_CHECK && link.view.anim_at == board_square_parse("e1"));
    now += 1200;
    CHECK(board_link_anim(&link, now) == BOARD_ANIM_NONE && !link.view.free_play);
    // A trail without "times" belongs to the screen.
    send_and_answer(HEAD "\"leds\":[],\"trail\":{\"path\":[\"e2\",\"e4\"],\"c\":\"#0080FF\"}}");
    now += 60000;
    CHECK(board_link_trail(&link, now));
    send_and_answer(HEAD "\"leds\":[]}");
    CHECK(!board_link_trail(&link, now));
    send_and_answer(HEAD "\"leds\":[],\"trail\":{\"path\":[\"e2\",\"z9\"],\"c\":\"#0080FF\"}}");
    CHECK(!board_link_trail(&link, now));
}

static void test_overflow(void)
{
    go_online();
    for (int i = 0; i < 100; i++) {
        board_link_set_occ(&link, link.occ ^ SQ("e2"), now += 100000000);
        board_link_set_occ(&link, link.occ ^ SQ("e4"), now += 100000000);
    }
    CHECK(poll());
    cJSON *body = cJSON_Parse(req.body);
    CHECK(body); // a full buffer fits the request
    CHECK(cJSON_GetArraySize(cJSON_GetObjectItem(body, "events")) == BOARD_LINK_MAX_EVENTS);
    CHECK(cJSON_IsTrue(cJSON_GetObjectItem(body, "overflow")));
    cJSON_Delete(body);
    // Events sent in this request but pushed out meanwhile are not lost.
    board_link_set_occ(&link, link.occ ^ SQ("a2"), now + 1);
    answer(200, OK_COMMIT);
    CHECK(poll() && !has("overflow") && has("[{\"sq\":\"a2\""));
}

static void test_examples(const char *dir)
{
    static const char *const files[] = {"01-hello.response.json", "02-report-lift.response.json",
        "03-report-confirm.response.json", "04-report-illegal.response.json", "05-report-thinking.response.json", "09-report-choose.response.json"};
    go_online();
    for (int i = 0; i < 6; i++) {
        char path[512], body[4096];
        snprintf(path, sizeof(path), "%s/%s", dir, files[i]);
        FILE *f = fopen(path, "r");
        CHECK(f);
        body[fread(body, 1, sizeof(body) - 1, f)] = 0;
        fclose(f);
        uint32_t rev = link.view.rev;
        now += 1000;
        board_link_input(&link, BOARD_INPUT_CONFIRM);
        CHECK(poll());
        answer(200, body);
        const board_view_t *v = &link.view;
        CHECK(v->rev == rev + 1);
        if (i == 0) {
            const board_led_t *a1 = &v->leds[board_square_parse("a1")], *a4 = &v->leds[board_square_parse("a4")];
            CHECK(a1->on && a1->fx == BOARD_FX_SOLID && a1->r == 0 && a1->g == 0xFF && a1->b == 0);
            CHECK(a4->on && a4->fx == BOARD_FX_BLINK && !v->leds[1].on);
            CHECK(v->sound_count == 0);
            CHECK(v->game.active && !v->game.flip && v->volume == 6 && v->brightness == 40);
        }
        if (i == 2) {
            CHECK(v->game.active && v->game.side == 'w' && !strcmp(v->game.mode, "vs_ai") && v->game.level == 1);
            CHECK(strstr(v->game.fen, "4p3/4P3") && !strcmp(v->sounds[1], "opponent_moved_strong"));
        }
        if (i == 2) {
            CHECK(board_link_trail(&link, now) && v->trail.len == 3);
        }
        if (i == 5) {
            CHECK(!strcmp(v->state, "choose_side") && v->game.flip && v->leds[63].on);
        }
        if (i >= 3) {
            CHECK(v->game.active); // absent = unchanged
        }
    }
}

static void test_button(void)
{
    button_t b = {0};
    int presses = 0, longs = 0;
    for (int64_t t = 0; t < 10000; t += 10) {
        bool down = (t >= 100 && t < 110)          // glitch
                    || (t >= 1000 && t < 1300)     // short press
                    || (t >= 3000 && t < 5000);    // held
        button_event_t e = button_update(&b, down, t);
        presses += e == BUTTON_PRESS;
        longs += e == BUTTON_LONG;
        CHECK(e != BUTTON_LONG || t == 4000);
    }
    CHECK(presses == 1 && longs == 1);
}

static void test_both_buttons(void)
{
    button_pair_t p = {0};
    int confirms = 0, chooses = 0;
    for (int64_t t = 0; t < 12000; t += 10) {
        bool white = (t >= 500 && t < 700)                                 // alone
                     || (t >= 2000 && t < 2400)                            // overlaps black
                     || (t >= 3000 && t < 6000) || (t >= 6200 && t < 6400) // twice while black is held
                     || (t >= 9000 && t < 9200);
        bool black = (t >= 1000 && t < 1200) || (t >= 2200 && t < 2600) || (t >= 3100 && t < 7000) || (t >= 8000 && t < 9800);
        button_event_t confirm, choose;
        button_pair_update(&p, white, black, t, &confirm, &choose);
        if (confirm != BUTTON_NONE) {
            CHECK(confirm == BUTTON_PRESS && t < 1000);
            confirms++;
        }
        if (choose != BUTTON_NONE) {
            CHECK((choose == BUTTON_PRESS && t < 2000) || (choose == BUTTON_LONG && t == 9000));
            chooses++;
        }
    }
    CHECK(confirms == 1 && chooses == 2);
}

int main(int argc, char **argv)
{
    CHECK(argc == 2);
    test_hello();
    test_move();
    test_events_have_distinct_times();
    test_retry_same_body();
    test_offline_and_back();
    test_offline_in_free_play();
    test_offline_boot();
    test_network_up_skips_backoff();
    test_client_errors();
    test_foreign_answers_are_failures();
    test_poll_ms();
    test_lifted_square_lights_at_once();
    test_light_effects();
    test_overflow();
    test_examples(argv[1]);
    test_button();
    test_both_buttons();
    puts("board_link: all tests passed");
    return 0;
}
