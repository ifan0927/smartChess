// Runs the strip driver on a PC against simulated MCP23017 chips and a captured LED frame.
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#include "driver/i2c_master.h"
#include "led_chain.h"
#include "sensor_strip.h"

#define CHECK(cond) do { if (!(cond)) { printf("FAIL %s:%d: %s\n", __FILE__, __LINE__, #cond); exit(1); } } while (0)

// --- simulated hardware ---

struct fake_mcp {
    bool connected;
    uint8_t reg[0x16];
    uint8_t magnets;   // bit 0 = cell 1
} chips[8];

static int64_t now_us;
static uint8_t sent[STRIP_MAX_CELLS * 3];
static size_t sent_len;

static void connect_chip(int i)
{
    memset(&chips[i], 0, sizeof(chips[i]));
    chips[i].connected = true;
    chips[i].reg[0x00] = chips[i].reg[0x01] = 0xFF;   // power-on default: all inputs
}

int64_t esp_timer_get_time(void) { return now_us; }
esp_err_t i2c_new_master_bus(const i2c_master_bus_config_t *c, i2c_master_bus_handle_t *out) { (void)c; *out = (void *)chips; return ESP_OK; }
esp_err_t i2c_del_master_bus(i2c_master_bus_handle_t b) { (void)b; return ESP_OK; }
esp_err_t i2c_master_bus_rm_device(i2c_master_dev_handle_t d) { (void)d; return ESP_OK; }

esp_err_t i2c_master_bus_add_device(i2c_master_bus_handle_t b, const i2c_device_config_t *c, i2c_master_dev_handle_t *out)
{
    (void)b;
    CHECK(c->device_address >= 0x20 && c->device_address <= 0x27);
    *out = &chips[c->device_address - 0x20];
    return ESP_OK;
}

esp_err_t i2c_master_probe(i2c_master_bus_handle_t b, uint16_t address, int t)
{
    (void)b; (void)t;
    return chips[address - 0x20].connected ? ESP_OK : ESP_ERR_NOT_FOUND;
}

esp_err_t i2c_master_transmit(i2c_master_dev_handle_t d, const uint8_t *data, size_t len, int t)
{
    (void)t;
    if (!d->connected) return ESP_FAIL;
    for (size_t i = 1; i < len; i++) d->reg[data[0] + i - 1] = data[i];
    return ESP_OK;
}

esp_err_t i2c_master_transmit_receive(i2c_master_dev_handle_t d, const uint8_t *tx, size_t tx_len, uint8_t *rx, size_t rx_len, int t)
{
    (void)t;
    if (!d->connected) return ESP_FAIL;
    CHECK(tx_len == 1 && tx[0] == 0x12 && rx_len == 2);
    // Wiring from hardware/sensor-strip/tools/design.py. GPA7 and GPB1-7 read as noise.
    rx[0] = (~d->magnets & 0x7F) | (rand() & 0x80);
    rx[1] = (~d->magnets >> 7 & 0x01) | (rand() & 0xFE);
    return ESP_OK;
}

esp_err_t led_chain_new(int gpio, int mem_blocks, led_chain_handle_t *out) { (void)gpio, (void)mem_blocks; *out = (void *)sent; return ESP_OK; }
esp_err_t led_chain_write(led_chain_handle_t c, const uint8_t *grb, size_t len)
{
    (void)c;
    memcpy(sent, grb, len);
    sent_len = len;
    return ESP_OK;
}

// --- tests ---

static sensor_strip_state_t poll(sensor_strip_handle_t s)
{
    sensor_strip_state_t state;
    now_us += 10000;
    sensor_strip_poll(s, &state);
    return state;
}

static sensor_strip_handle_t new_strip(int strips)
{
    sensor_strip_config_t config = {.sda_gpio = 4, .scl_gpio = 5, .led_gpio = 6, .strips = strips,
                                    .debounce_samples = 3, .brightness = 255};
    sensor_strip_handle_t s;
    CHECK(sensor_strip_new(&config, &s) == ESP_OK);
    return s;
}

static void test_every_cell(void)
{
    memset(chips, 0, sizeof(chips));
    connect_chip(0);
    connect_chip(1);
    sensor_strip_handle_t s = new_strip(2);
    CHECK(poll(s).online == 0x3);
    CHECK(chips[0].reg[0x00] == 0x7F && chips[0].reg[0x01] == 0x7F && chips[0].reg[0x0D] == 0x7E);
    for (int cell = 0; cell < 16; cell++) {
        chips[cell / 8].magnets = 1u << (cell % 8);
        CHECK(poll(s).raw == 1ULL << cell);
        CHECK(poll(s).occupied == 0);
        CHECK(poll(s).occupied == 1ULL << cell);
        chips[cell / 8].magnets = 0;
        poll(s), poll(s);
        CHECK(poll(s).occupied == 0);
    }
}

static void test_bounce_is_ignored(void)
{
    memset(chips, 0, sizeof(chips));
    connect_chip(0);
    sensor_strip_handle_t s = new_strip(1);
    poll(s);
    for (int i = 0; i < 10; i++) {
        chips[0].magnets = i % 3 == 2 ? 0 : 1;   // two samples on, one off
        CHECK(poll(s).occupied == 0);
    }
}

static void test_unplug_and_reconnect(void)
{
    memset(chips, 0, sizeof(chips));
    sensor_strip_handle_t s = new_strip(1);
    CHECK(poll(s).online == 0);

    connect_chip(0);
    chips[0].magnets = 0x81;
    CHECK(poll(s).online == 0);   // retried once a second only
    now_us += 1000000;
    sensor_strip_state_t state = poll(s);
    CHECK(state.online == 1 && state.occupied == 0x81);   // no debounce delay on first read

    chips[0].connected = false;
    state = poll(s);
    CHECK(state.online == 0 && state.occupied == 0x81);   // last known cells are kept

    connect_chip(0);
    now_us += 1000000;
    state = poll(s);
    CHECK(state.online == 1 && state.occupied == 0);
    CHECK(chips[0].reg[0x00] == 0x7F);   // set up again
}

static void test_led_frame(void)
{
    sensor_strip_handle_t s = new_strip(2);
    sensor_strip_set_pixel(s, 9, 10, 20, 30);
    sensor_strip_set_pixel(s, 16, 255, 255, 255);   // out of range
    sensor_strip_set_pixel(s, -1, 255, 255, 255);
    CHECK(sensor_strip_show(s) == ESP_OK);
    CHECK(sent_len == 48);
    for (size_t i = 0; i < sent_len; i++) {
        CHECK(sent[i] == (i == 27 ? 20 : i == 28 ? 10 : i == 29 ? 30 : 0));
    }
    sensor_strip_set_brightness(s, 128);
    sensor_strip_show(s);
    CHECK(sent[27] == 10 && sent[28] == 5 && sent[29] == 15);
}

static void test_power_limit(void)
{
    uint8_t in[64 * 3], out[64 * 3];
    memset(in, 255, sizeof(in));
    CHECK(strip_render(in, out, 8, 255, 0) == 8 * 37 && out[0] == 255);   // no limit
    uint32_t ma = strip_render(in, out, 8, 255, 200);
    CHECK(ma <= 200 && ma > 190);
    ma = strip_render(in, out, 64, 255, 1500);
    CHECK(ma <= 1500 && ma > 1450);
    CHECK(strip_render(in, out, 64, 255, 10) == 64 && out[0] == 0);   // budget below idle
    memset(in, 0, sizeof(in));
    in[0] = 200;
    strip_render(in, out, 8, 255, 200);
    CHECK(out[0] == 200);   // small frames are not dimmed
}

int main(void)
{
    test_every_cell();
    test_bounce_is_ignored();
    test_unplug_and_reconnect();
    test_led_frame();
    test_power_limit();
    printf("sensor_strip: all tests passed\n");
    return 0;
}
