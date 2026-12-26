// Confirm button: debouncing, short press and long press.
#pragma once

#include <stdbool.h>
#include <stdint.h>

#define BUTTON_DEBOUNCE_MS 30
#define BUTTON_LONG_MS 1000

typedef enum { BUTTON_NONE, BUTTON_PRESS, BUTTON_LONG } button_event_t;

typedef struct {
    bool raw, down, long_sent;
    int64_t raw_since, down_since;
} button_t;

// Call it often (every 10 ms). PRESS is reported on release. LONG is reported once while
// the button is still held, and no PRESS follows.
button_event_t button_update(button_t *button, bool pressed, int64_t now);
