#include "strip_logic.h"

#include <string.h>

uint8_t strip_decode_ports(uint8_t gpioa, uint8_t gpiob)
{
    // Cells 1-7 are GPA0-GPA6 and cell 8 is GPB0: GPA7 and GPB7 cannot be used as inputs.
    uint8_t levels = (gpioa & 0x7F) | ((gpiob & 0x01) << 7);
    return (uint8_t)~levels;
}

void strip_debounce_init(strip_debounce_t *d, uint8_t samples)
{
    memset(d, 0, sizeof(*d));
    d->samples = samples ? samples : 1;
}

void strip_debounce_prime(strip_debounce_t *d, uint64_t raw, uint64_t mask)
{
    d->stable = (d->stable & ~mask) | (raw & mask);
    for (int i = 0; i < STRIP_MAX_CELLS; i++) {
        if (mask >> i & 1) {
            d->count[i] = 0;
        }
    }
}

uint64_t strip_debounce_update(strip_debounce_t *d, uint64_t raw, uint64_t mask)
{
    uint64_t changed = (raw ^ d->stable) & mask;
    for (int i = 0; i < STRIP_MAX_CELLS; i++) {
        if (!(changed >> i & 1)) {
            d->count[i] = 0;
        } else if (++d->count[i] >= d->samples) {
            d->stable ^= 1ULL << i;
            d->count[i] = 0;
        }
    }
    return d->stable;
}

uint32_t strip_render(const uint8_t *in, uint8_t *out, size_t leds, uint8_t brightness, uint32_t max_ma)
{
    size_t bytes = leds * 3;
    uint32_t sum = 0;
    for (size_t i = 0; i < bytes; i++) {
        out[i] = (uint8_t)((uint32_t)in[i] * brightness / 255);
        sum += out[i];
    }

    uint32_t idle_ma = (uint32_t)leds * STRIP_LED_MA_IDLE;
    if (max_ma) {
        // Largest sum of colour bytes that still fits in the budget.
        uint32_t max_sum = max_ma > idle_ma ? (max_ma - idle_ma) * 255 / STRIP_LED_MA_PER_CHANNEL : 0;
        if (sum > max_sum) {
            uint32_t scaled = 0;
            for (size_t i = 0; i < bytes; i++) {
                out[i] = (uint8_t)((uint32_t)out[i] * max_sum / sum);
                scaled += out[i];
            }
            sum = scaled;
        }
    }
    return idle_ma + (sum * STRIP_LED_MA_PER_CHANNEL + 254) / 255;
}
