#include "strips.h"

#include "esp_log.h"
#include "sdkconfig.h"

#if CONFIG_BOARD_STRIPS > 0

#include "sensor_strip.h"

#define DEBOUNCE_SCANS 8        // 80 ms, docs/protocol/README.md section 8

static const char *TAG = "strips";
static sensor_strip_handle_t strips;
static uint64_t seen;

static int square_of(int cell)
{
    int rank = cell / STRIP_CELLS, file = cell % STRIP_CELLS;
#if CONFIG_BOARD_STRIP_1_IS_RANK_8
    rank = 7 - rank;
#endif
#if !CONFIG_BOARD_CELL_1_IS_A_FILE
    file = 7 - file;
#endif
    return rank * 8 + file;
}

static uint64_t squares_of(uint64_t cells)
{
    uint64_t squares = 0;
    for (int cell = 0; cell < CONFIG_BOARD_STRIPS * STRIP_CELLS; cell++) {
        squares |= (cells >> cell & 1) << square_of(cell);
    }
    return squares;
}

void strips_start(void)
{
    const sensor_strip_config_t config = {
        .sda_gpio = CONFIG_BOARD_STRIP_SDA_GPIO,
        .scl_gpio = CONFIG_BOARD_STRIP_SCL_GPIO,
        .led_gpio = CONFIG_BOARD_STRIP_LED_GPIO,
        .strips = CONFIG_BOARD_STRIPS,
        .debounce_samples = DEBOUNCE_SCANS,
        .led_max_ma = CONFIG_BOARD_LED_MAX_MA,
    };
    esp_err_t err = sensor_strip_new(&config, &strips);
    if (err != ESP_OK) {
        ESP_LOGE(TAG, "not available: %s", esp_err_to_name(err));
        strips = NULL;
    }
}

bool strips_enabled(void) { return strips; }

void strips_scan(uint64_t *pieces, uint64_t *squares)
{
    static uint64_t last_occupied;
    static uint8_t last_online;
    sensor_strip_state_t state;
    if (!strips) {
        return;
    }
    sensor_strip_poll(strips, &state);
    for (int i = 0; i < CONFIG_BOARD_STRIPS; i++) {
        seen |= state.online >> i & 1 ? 0xFFULL << (i * STRIP_CELLS) : 0;
    }
    if (state.occupied != last_occupied || state.online != last_online) { // rare, so the loop above stays cheap
        last_occupied = state.occupied;
        last_online = state.online;
        *pieces = squares_of(state.occupied & seen);
        *squares = squares_of(seen);
    }
}

void strips_show(const light_frame_t frame, int brightness)
{
    if (!strips) {
        return;
    }
    for (int cell = 0; cell < CONFIG_BOARD_STRIPS * STRIP_CELLS; cell++) {
        const uint8_t *c = frame[square_of(cell)];
        sensor_strip_set_pixel(strips, cell, c[0], c[1], c[2]);
    }
    sensor_strip_set_brightness(strips, brightness * 255 / 100);
    sensor_strip_show(strips); // an error is logged by the driver, the next frame tries again
}

#else

void strips_start(void) {}
bool strips_enabled(void) { return false; }
void strips_scan(uint64_t *pieces, uint64_t *squares) {}
void strips_show(const light_frame_t frame, int brightness) {}

#endif
