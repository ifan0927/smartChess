// Main board firmware. The board task owns the protocol state and the outputs. Every other
// task (network, backend, console) only sends it messages.
#include <inttypes.h>
#include <stdio.h>
#include <string.h>

#include "app_config.h"
#include "backend.h"
#include "board_link.h"
#include "button.h"
#include "console.h"
#include "driver/gpio.h"
#include "esp_app_desc.h"
#include "esp_log.h"
#include "esp_random.h"
#include "esp_timer.h"
#include "freertos/FreeRTOS.h"
#include "freertos/queue.h"
#include "freertos/task.h"
#include "net.h"
#include "sound.h"
#include "status_led.h"

static const char *TAG = "board";

typedef struct {
    enum { MSG_OCC, MSG_INPUT, MSG_SHOW, MSG_NETWORK_UP, MSG_RESULT } type;
    uint64_t occ;
    board_input_t input;
    int status;
    const char *body;
    size_t len;
} message_t;

static QueueHandle_t messages;
static board_link_t board;
static bool configured;

static int64_t now_ms(void) { return esp_timer_get_time() / 1000; }

static void post(message_t m) { xQueueSend(messages, &m, portMAX_DELAY); }
static void on_occ(uint64_t occ) { post((message_t){.type = MSG_OCC, .occ = occ}); }
static void on_input(board_input_t input) { post((message_t){.type = MSG_INPUT, .input = input}); }
static void on_show(void) { post((message_t){.type = MSG_SHOW}); }
static void on_network_up(void) { post((message_t){.type = MSG_NETWORK_UP}); }

static void on_result(int status, const char *body, size_t len)
{
    post((message_t){.type = MSG_RESULT, .status = status, .body = body, .len = len});
}

// Indexed by board_fx_t: solid, blink, breathe, glow
static const char *const fx_marks[] = {"", "*", "~", "+"};

static void print_lights(int64_t now)
{
    static const char *const anims[] = {"", "thinking", "ready", "start", "celebrate", "check", "promote"};
    char name[3];
    printf("state=%s leds=", board.view.state);
    const char *sep = "";
    for (int sq = 0; sq < 64; sq++) {
        board_led_t led = board_link_led(&board, sq);
        if (led.on) {
            board_square_name(sq, name);
            printf("%s%s#%02X%02X%02X%s", sep, name, led.r, led.g, led.b, fx_marks[led.fx]);
            sep = ",";
        }
    }
    board_anim_t anim = board_link_anim(&board, now);
    if (anim != BOARD_ANIM_NONE) {
        printf(" anim=%s", anims[anim]);
    }
    const board_trail_t *trail = board_link_trail(&board, now);
    for (int i = 0; trail && i < trail->len; i++) {
        board_square_name(trail->path[i], name);
        printf("%s%s", i ? ">" : " trail=", name);
    }
    printf("\n");
}

static void show(void)
{
    int64_t now = now_ms();
    printf("\n     o = piece, [ ] = lit square (* blinks, ~ breathes, + glows now and then)\n");
    for (int rank = 7; rank >= 0; rank--) {
        printf("  %d ", rank + 1);
        for (int file = 0; file < 8; file++) {
            int sq = rank * 8 + file;
            board_led_t led = board_link_led(&board, sq);
            char piece = board.occ >> sq & 1 ? 'o' : '.';
            if (led.on) {
                printf("[%c%s", piece, led.fx == BOARD_FX_SOLID ? "]" : fx_marks[led.fx]);
            } else {
                printf(" %c ", piece);
            }
        }
        printf("\n");
    }
    printf("     a  b  c  d  e  f  g  h\n");
    print_lights(now);
    printf("connection=%s network=%s\n", configured ? board_effect_name(board_link_effect(&board, now)) : "not set up",
           net_is_up() ? "up" : "down");
    if (board.view.game.active) {
        printf("game=%s level=%d side=%c%s fen=%s\n", board.view.game.mode, board.view.game.level, board.view.game.side,
               board.view.game.flip ? " (white on the far side)" : "", board.view.game.fen);
    }
}

// Prints what changed and plays the sounds. LEDs will be driven from here once connected.
static void render(int64_t now)
{
    static uint32_t rev, sound_rev, settings_rev;
    static board_effect_t effect = BOARD_EFFECT_BOOT;
    const board_view_t *v = &board.view;

    if (v->rev != rev) {
        rev = v->rev;
        print_lights(now);
    }
    if (v->sound_rev != sound_rev) {
        sound_rev = v->sound_rev;
        printf("sound=");
        for (int i = 0; i < v->sound_count; i++) {
            printf("%s%s", i ? "," : "", v->sounds[i]);
        }
        printf("\n");
        sound_play_list(v->sounds, v->sound_count);
    }
    if (v->settings_rev != settings_rev) {
        settings_rev = v->settings_rev;
        sound_set_volume(v->volume);
        app_config_save_settings(v->volume, v->brightness);
    }
    board_effect_t e = board_link_effect(&board, now);
    if (e != effect) {
        effect = e;
        printf("connection=%s\n", board_effect_name(e));
    }
    status_led_show(configured, e, now);
}

static void set_occ(uint64_t occ, int64_t now)
{
    uint64_t lifted = board.occ & ~occ;
    if (occ != board.occ) {
        sound_play(occ & ~board.occ ? "place" : "lift");
    }
    board_link_set_occ(&board, occ, now);
    for (int sq = 0; sq < 64; sq++) {
        if (lifted >> sq & 1 && board.lift_id[sq]) {
            char name[3];
            board_square_name(sq, name);
            board_led_t led = board_link_led(&board, sq);
            printf("local=%s#%02X%02X%02X\n", name, led.r, led.g, led.b);
        }
    }
}

static void handle(const message_t *m, int64_t now)
{
    switch (m->type) {
    case MSG_OCC:
        set_occ(m->occ, now);
        break;
    case MSG_INPUT:
        sound_play("press");
        board_link_input(&board, m->input);
        break;
    case MSG_SHOW:
        show();
        break;
    case MSG_NETWORK_UP:
        board_link_network_up(&board, now);
        break;
    case MSG_RESULT:
        board_link_result(&board, m->status, m->body, m->len, now);
        break;
    }
}

static bool is_pressed(int gpio) { return gpio >= 0 && gpio_get_level(gpio) == 0; }

static void on_button(button_event_t event, const char *name, board_input_t press, board_input_t held)
{
    if (event != BUTTON_NONE) {
        printf("button %s%s\n", name, event == BUTTON_LONG ? " (held)" : "");
        sound_play("press");
        board_link_input(&board, event == BUTTON_LONG ? held : press);
    }
}

static void board_task(void *arg)
{
    button_pair_t buttons = {0};
    for (;;) {
        message_t m;
        if (xQueueReceive(messages, &m, pdMS_TO_TICKS(10))) {
            handle(&m, now_ms());
        }
        int64_t now = now_ms();
        button_event_t confirm, choose;
        button_pair_update(&buttons, is_pressed(CONFIG_BOARD_CONFIRM_GPIO), is_pressed(CONFIG_BOARD_CHOOSE_GPIO), now,
                           &confirm, &choose);
        on_button(confirm, "confirm", BOARD_INPUT_CONFIRM, BOARD_INPUT_CONFIRM_LONG);
        on_button(choose, "choose", BOARD_INPUT_CHOOSE, BOARD_INPUT_CHOOSE_LONG);
        board_request_t request;
        if (configured && board_link_poll(&board, now, &request)) {
            backend_send(&request);
        }
        render(now);
    }
}

static void button_init(int gpio)
{
    if (gpio >= 0) {
        const gpio_config_t config = {
            .pin_bit_mask = 1ULL << (gpio & 63),
            .mode = GPIO_MODE_INPUT,
            .pull_up_en = GPIO_PULLUP_ENABLE,
        };
        ESP_ERROR_CHECK(gpio_config(&config));
    }
}

void app_main(void)
{
    ESP_ERROR_CHECK(app_config_init());
    messages = xQueueCreate(16, sizeof(message_t));
    ESP_ERROR_CHECK(messages ? ESP_OK : ESP_ERR_NO_MEM);

    button_init(CONFIG_BOARD_CONFIRM_GPIO);
    button_init(CONFIG_BOARD_CHOOSE_GPIO);
    status_led_init(CONFIG_BOARD_STATUS_LED_GPIO);
#if CONFIG_BOARD_SOUND
    const sound_config_t sound = {
        .data_gpio = CONFIG_BOARD_I2S_DATA_GPIO,
        .bclk_gpio = CONFIG_BOARD_I2S_BCLK_GPIO,
        .lrclk_gpio = CONFIG_BOARD_I2S_LRCLK_GPIO,
        .amp_gpio = CONFIG_BOARD_AMP_GPIO,
    };
    ESP_ERROR_CHECK(sound_start(&sound));
    sound_play("boot");
#endif

    ESP_ERROR_CHECK(net_start(on_network_up)); // also turns on the radio, the source of esp_random()
    char boot_id[17];
    snprintf(boot_id, sizeof(boot_id), "%08" PRIx32 "%08" PRIx32, esp_random(), esp_random());
    board_link_init(&board, esp_app_get_description()->version, boot_id, 0);

    backend_config_t backend;
    configured = app_config_backend(&backend);
    if (configured) {
        ESP_LOGI(TAG, "firmware %s, board %s, backend %s", board.fw, backend.board_id, backend.url);
        ESP_ERROR_CHECK(backend_start(&backend, on_result));
    } else {
        ESP_LOGW(TAG, "backend not set, use: backend <url> <board-id> <token>");
    }
    ESP_ERROR_CHECK(xTaskCreate(board_task, "board", 6144, NULL, 5, NULL) == pdPASS ? ESP_OK : ESP_ERR_NO_MEM);

    const console_callbacks_t callbacks = {.set_occ = on_occ, .input = on_input, .show = on_show};
    ESP_ERROR_CHECK(console_start(&callbacks));
}
