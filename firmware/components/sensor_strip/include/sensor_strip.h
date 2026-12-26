// Driver for the 8-cell sensor strips (hardware/sensor-strip): one MCP23017 with 8 Hall
// sensors and 8 SK6812 LEDs per strip, up to 8 strips chained.
//
// Cell numbers run from 0: cell 0 is "cell 1" on the first strip's silkscreen, cell 8 is
// "cell 1" on the second strip. Strip n must have its address jumpers set to n and must be
// the nth strip in the cable chain, so that its sensors and LEDs get the same numbers.
//
// Not thread safe: call it from one task.
#pragma once

#include <stdbool.h>
#include <stdint.h>

#include "esp_err.h"
#include "strip_logic.h"

typedef struct sensor_strip *sensor_strip_handle_t;

typedef struct {
    int sda_gpio;
    int scl_gpio;
    int led_gpio;
    uint8_t strips;             // number of chained strips, 1-8
    uint32_t i2c_hz;            // 0 = 100 kHz
    uint8_t debounce_samples;   // identical polls needed to accept a change
    uint8_t brightness;         // 0-255, applied to every colour
    uint32_t led_max_ma;        // dims the frame above this estimated current, 0 = no limit
} sensor_strip_config_t;

typedef struct {
    uint64_t occupied;          // debounced, bit n = cell n has a piece
    uint64_t raw;               // this poll's reading, before debouncing
    uint8_t online;             // bit n = strip n answered; other strips keep their last cells
} sensor_strip_state_t;

// Succeeds even when no strip is connected: strips are found and set up by the poll calls.
esp_err_t sensor_strip_new(const sensor_strip_config_t *config, sensor_strip_handle_t *out);

// Read all strips once. Call it at a fixed interval, for example every 10 ms.
// Strips that do not answer are retried once a second.
void sensor_strip_poll(sensor_strip_handle_t strip, sensor_strip_state_t *out);

// Colours are kept in memory until sensor_strip_show() sends them.
void sensor_strip_set_pixel(sensor_strip_handle_t strip, int cell, uint8_t r, uint8_t g, uint8_t b);
void sensor_strip_clear(sensor_strip_handle_t strip);
void sensor_strip_set_brightness(sensor_strip_handle_t strip, uint8_t brightness);
esp_err_t sensor_strip_show(sensor_strip_handle_t strip);
