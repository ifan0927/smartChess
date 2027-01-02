// The sensor strips under the squares: where the pieces stand, and one LED per square.
// Call everything from one task. Squares: a1 = 0 ... h8 = 63.
#pragma once

#include <stdbool.h>
#include <stdint.h>

#include "effects.h"

void strips_start(void);
bool strips_enabled(void);      // false: none configured, or the driver did not start

// Call every 10 ms. squares: those with a strip that has answered since the start. A strip that
// stops answering keeps its last pieces, so a loose cable does not lift 8 pieces.
void strips_scan(uint64_t *pieces, uint64_t *squares);

void strips_show(const light_frame_t frame, int brightness); // brightness 0-100
