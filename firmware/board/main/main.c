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

static void print_leds(void)
{
    static const char *const anims[] = {"", " anim=thinking", " anim=celebrate"};
    printf("state=%s%s leds=", board.view.state, anims[board.view.anim]);
    const char *sep = "";
    for (int sq = 0; sq < 64; sq++) {
        const board_led_t *led = &board.view.leds[sq];
        if (led->on) {
            char name[3];
            board_square_name(sq, name);
            printf("%s%s#%02X%02X%02X%s", sep, name, led->r, led->g, led->b, led->blink ? "*" : "");
            sep = ",";
        }
    }
    printf("\n");
}

static void show(void)
{
    printf("\n     o = piece, [ ] = lit square (* = blinking)\n");
    for (int rank = 7; rank >= 0; rank--) {
        printf("  %d ", rank + 1);
        for (int file = 0; file < 8; file++) {
            int sq = rank * 8 + file;
            const board_led_t *led = &board.view.leds[sq];
            char piece = board.occ >> sq & 1 ? 'o' : '.';
            printf(led->on ? led->blink ? "[%c*" : "[%c]" : " %c ", piece);
        }
        printf("\n");
    }
    printf("     a  b  c  d  e  f  g  h\n");
    print_leds();
    printf("connection=%s network=%s\n", configured ? board_effect_name(board_link_effect(&board, now_ms())) : "not set up",
           net_is_up() ? "up" : "down");
    if (board.view.game.active) {
        printf("game=%s level=%d side=%c fen=%s\n", board.view.game.mode, board.view.game.level, board.view.game.side, board.view.game.fen);
    }
}

// Prints what changed. LEDs and sound will be driven from here once they are connected.
static void render(int64_t now)
{
    static uint32_t rev, voice_rev, settings_rev;
    static board_effect_t effect = BOARD_EFFECT_BOOT;
    const board_view_t *v = &board.view;

    if (v->rev != rev) {
        rev = v->rev;
        print_leds();
    }
    if (v->voice_rev != voice_rev) {
        voice_rev = v->voice_rev;
        printf("voice=");
        for (int i = 0; i < v->voice_count; i++) {
            printf("%s%s%s", i ? "," : "", v->voice[i].ai ? "ai:" : "", v->voice[i].id);
        }
        printf("\n");
    }
    if (v->settings_rev != settings_rev) {
        settings_rev = v->settings_rev;
        app_config_save_settings(v->volume, v->brightness);
    }
    board_effect_t e = board_link_effect(&board, now);
    if (e != effect) {
        effect = e;
        printf("connection=%s\n", board_effect_name(e));
    }
    status_led_show(configured, e, now);
}

static void handle(const message_t *m, int64_t now)
{
    switch (m->type) {
    case MSG_OCC:
        board_link_set_occ(&board, m->occ, now);
        break;
    case MSG_INPUT:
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

static void board_task(void *arg)
{
    button_t button = {0};
    for (;;) {
        message_t m;
        if (xQueueReceive(messages, &m, pdMS_TO_TICKS(10))) {
            handle(&m, now_ms());
        }
        int64_t now = now_ms();
        if (CONFIG_BOARD_BUTTON_GPIO >= 0) {
            button_event_t e = button_update(&button, gpio_get_level(CONFIG_BOARD_BUTTON_GPIO) == 0, now);
            if (e != BUTTON_NONE) {
                printf("button %s\n", e == BUTTON_LONG ? "long" : "press");
                board_link_input(&board, e == BUTTON_LONG ? BOARD_INPUT_LONG : BOARD_INPUT_PRESS);
            }
        }
        board_request_t request;
        if (configured && board_link_poll(&board, now, &request)) {
            backend_send(&request);
        }
        render(now);
    }
}

void app_main(void)
{
    ESP_ERROR_CHECK(app_config_init());
    messages = xQueueCreate(16, sizeof(message_t));
    ESP_ERROR_CHECK(messages ? ESP_OK : ESP_ERR_NO_MEM);

    if (CONFIG_BOARD_BUTTON_GPIO >= 0) {
        const gpio_config_t button = {
            .pin_bit_mask = 1ULL << (CONFIG_BOARD_BUTTON_GPIO & 63),
            .mode = GPIO_MODE_INPUT,
            .pull_up_en = GPIO_PULLUP_ENABLE,
        };
        ESP_ERROR_CHECK(gpio_config(&button));
    }
    status_led_init(CONFIG_BOARD_STATUS_LED_GPIO);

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
