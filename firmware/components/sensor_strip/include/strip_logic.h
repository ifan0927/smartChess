// Hardware-independent parts of the strip driver. Plain C so they can be tested on a PC.
#pragma once

#include <stddef.h>
#include <stdint.h>

#define STRIP_CELLS 8
#define STRIP_MAX_COUNT 8
#define STRIP_MAX_CELLS (STRIP_CELLS * STRIP_MAX_COUNT)

// Approximate SK6812MINI-HS current, used to keep a frame within the power budget.
#define STRIP_LED_MA_PER_CHANNEL 12
#define STRIP_LED_MA_IDLE 1

// Convert the two MCP23017 port values to a cell bitmap: bit 0 = cell 1, 1 = magnet present.
// The sensors pull their output low when they see a magnet.
uint8_t strip_decode_ports(uint8_t gpioa, uint8_t gpiob);

typedef struct {
    uint64_t stable;
    uint8_t samples;                  // identical samples needed to accept a change
    uint8_t count[STRIP_MAX_CELLS];
} strip_debounce_t;

void strip_debounce_init(strip_debounce_t *d, uint8_t samples);

// Accept `raw` immediately for the cells in `mask` (first sample after power-up or reconnect).
void strip_debounce_prime(strip_debounce_t *d, uint64_t raw, uint64_t mask);

// Feed one sample. Cells outside `mask` were not read and keep their last stable value.
uint64_t strip_debounce_update(strip_debounce_t *d, uint64_t raw, uint64_t mask);

// Scale colour bytes by `brightness` (0-255), then dim the whole frame further if its
// estimated current exceeds `max_ma` (0 = no limit). Returns the estimated current in mA.
uint32_t strip_render(const uint8_t *in, uint8_t *out, size_t leds, uint8_t brightness, uint32_t max_ma);
