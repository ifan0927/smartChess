#include "sensor_strip.h"

#include <stdlib.h>
#include <string.h>

#include "driver/i2c_master.h"
#include "esp_check.h"
#include "esp_log.h"
#include "esp_timer.h"
#include "led_chain.h"
#include "soc/soc_caps.h"

#define MCP_BASE_ADDR 0x20
#define MCP_REG_IODIRA 0x00
#define MCP_REG_GPPUA 0x0C
#define MCP_REG_GPIOA 0x12

#define I2C_TIMEOUT_MS 20
#define RETRY_US 1000000

static const char *TAG = "sensor_strip";

struct sensor_strip {
    sensor_strip_config_t config;
    i2c_master_bus_handle_t bus;
    i2c_master_dev_handle_t mcp[STRIP_MAX_COUNT];
    led_chain_handle_t leds;
    strip_debounce_t debounce;
    uint64_t raw;
    uint8_t online;
    bool polled;
    int64_t last_retry_us;
    uint8_t pixels[STRIP_MAX_CELLS * 3];   // full brightness, wire order (G, R, B)
    uint8_t frame[STRIP_MAX_CELLS * 3];
};

static void strip_free(struct sensor_strip *s)
{
    for (int i = 0; i < STRIP_MAX_COUNT; i++) {
        if (s->mcp[i]) {
            i2c_master_bus_rm_device(s->mcp[i]);
        }
    }
    if (s->bus) {
        i2c_del_master_bus(s->bus);
    }
    free(s);
}

esp_err_t sensor_strip_new(const sensor_strip_config_t *config, sensor_strip_handle_t *out)
{
    ESP_RETURN_ON_FALSE(config && out && config->strips >= 1 && config->strips <= STRIP_MAX_COUNT,
                        ESP_ERR_INVALID_ARG, TAG, "invalid config");
    esp_err_t ret = ESP_OK;
    struct sensor_strip *s = calloc(1, sizeof(*s));
    ESP_RETURN_ON_FALSE(s, ESP_ERR_NO_MEM, TAG, "out of memory");
    s->config = *config;
    strip_debounce_init(&s->debounce, config->debounce_samples);

    i2c_master_bus_config_t bus_config = {
        .i2c_port = -1,
        .sda_io_num = config->sda_gpio,
        .scl_io_num = config->scl_gpio,
        .clk_source = I2C_CLK_SRC_DEFAULT,
        .glitch_ignore_cnt = 7,
        // The strips have their own pull-ups. These weak ones keep the bus idle without a strip.
        .flags.enable_internal_pullup = true,
    };
    ESP_GOTO_ON_ERROR(i2c_new_master_bus(&bus_config, &s->bus), err, TAG, "I2C bus");
    for (int i = 0; i < config->strips; i++) {
        i2c_device_config_t dev_config = {
            .dev_addr_length = I2C_ADDR_BIT_LEN_7,
            .device_address = MCP_BASE_ADDR + i,
            .scl_speed_hz = config->i2c_hz ? config->i2c_hz : 100000,
        };
        ESP_GOTO_ON_ERROR(i2c_master_bus_add_device(s->bus, &dev_config, &s->mcp[i]), err, TAG, "I2C device");
    }
    ESP_GOTO_ON_ERROR(led_chain_new(config->led_gpio, SOC_RMT_TX_CANDIDATES_PER_GROUP - 1, &s->leds), err, TAG, "LED chain");
    *out = s;
    return ESP_OK;

err:
    strip_free(s);
    return ret;
}

static esp_err_t mcp_setup(struct sensor_strip *s, int i)
{
    esp_err_t err = i2c_master_probe(s->bus, MCP_BASE_ADDR + i, I2C_TIMEOUT_MS);
    if (err != ESP_OK) {
        return err;   // not connected: no log, this repeats every second
    }
    // GPA7 and GPB7 are output only and not connected; everything else is an input.
    // The unconnected inputs GPB1-GPB6 get a pull-up so that they do not float.
    const uint8_t direction[] = {MCP_REG_IODIRA, 0x7F, 0x7F};
    const uint8_t pullups[] = {MCP_REG_GPPUA, 0x00, 0x7E};
    ESP_RETURN_ON_ERROR(i2c_master_transmit(s->mcp[i], direction, sizeof(direction), I2C_TIMEOUT_MS), TAG, "IODIR");
    return i2c_master_transmit(s->mcp[i], pullups, sizeof(pullups), I2C_TIMEOUT_MS);
}

static esp_err_t mcp_read(struct sensor_strip *s, int i, uint8_t *cells)
{
    const uint8_t reg = MCP_REG_GPIOA;
    uint8_t ports[2];
    ESP_RETURN_ON_ERROR(i2c_master_transmit_receive(s->mcp[i], &reg, 1, ports, sizeof(ports), I2C_TIMEOUT_MS),
                        TAG, "read strip %d", i);
    *cells = strip_decode_ports(ports[0], ports[1]);
    return ESP_OK;
}

void sensor_strip_poll(sensor_strip_handle_t s, sensor_strip_state_t *out)
{
    int64_t now = esp_timer_get_time();
    bool retry = !s->polled || now - s->last_retry_us >= RETRY_US;
    if (retry) {
        s->last_retry_us = now;
        s->polled = true;
    }

    uint64_t read_mask = 0;
    for (int i = 0; i < s->config.strips; i++) {
        bool was_online = s->online >> i & 1;
        if (!was_online && (!retry || mcp_setup(s, i) != ESP_OK)) {
            continue;
        }
        uint8_t cells;
        if (mcp_read(s, i, &cells) != ESP_OK) {
            if (was_online) {
                ESP_LOGW(TAG, "strip %d (0x%02x) stopped answering", i, MCP_BASE_ADDR + i);
            }
            s->online &= ~(1u << i);
            continue;
        }
        uint64_t mask = 0xFFULL << (i * STRIP_CELLS);
        s->raw = (s->raw & ~mask) | ((uint64_t)cells << (i * STRIP_CELLS));
        if (was_online) {
            read_mask |= mask;
        } else {
            ESP_LOGI(TAG, "strip %d (0x%02x) found", i, MCP_BASE_ADDR + i);
            s->online |= 1u << i;
            strip_debounce_prime(&s->debounce, s->raw, mask);
        }
    }

    out->occupied = strip_debounce_update(&s->debounce, s->raw, read_mask);
    out->raw = s->raw;
    out->online = s->online;
}

void sensor_strip_set_pixel(sensor_strip_handle_t s, int cell, uint8_t r, uint8_t g, uint8_t b)
{
    if (cell < 0 || cell >= s->config.strips * STRIP_CELLS) {
        return;
    }
    uint8_t *p = &s->pixels[cell * 3];
    p[0] = g;
    p[1] = r;
    p[2] = b;
}

void sensor_strip_clear(sensor_strip_handle_t s)
{
    memset(s->pixels, 0, sizeof(s->pixels));
}

void sensor_strip_set_brightness(sensor_strip_handle_t s, uint8_t brightness)
{
    s->config.brightness = brightness;
}

esp_err_t sensor_strip_show(sensor_strip_handle_t s)
{
    size_t leds = s->config.strips * STRIP_CELLS;
    strip_render(s->pixels, s->frame, leds, s->config.brightness, s->config.led_max_ma);
    return led_chain_write(s->leds, s->frame, leds * 3);
}
