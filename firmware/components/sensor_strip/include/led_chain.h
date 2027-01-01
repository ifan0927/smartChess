// Minimal driver for a chain of SK6812 / WS2812 LEDs on one GPIO, using the RMT peripheral.
#pragma once

#include <stddef.h>
#include <stdint.h>

#include "esp_err.h"

typedef struct led_chain *led_chain_handle_t;

esp_err_t led_chain_new(int gpio, led_chain_handle_t *out);

// Send colour bytes in wire order (G, R, B per LED) and wait until the LEDs have latched them.
esp_err_t led_chain_write(led_chain_handle_t chain, const uint8_t *grb, size_t len);
