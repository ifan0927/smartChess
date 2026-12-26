// Serial console: setup commands and a simulated board (pieces and confirm button), until
// the sensor strips are connected.
#pragma once

#include <stdint.h>

#include "board_link.h"
#include "esp_err.h"

typedef struct {
    void (*set_occ)(uint64_t occ);
    void (*input)(board_input_t input);
    void (*show)(void);
} console_callbacks_t;

esp_err_t console_start(const console_callbacks_t *callbacks);
