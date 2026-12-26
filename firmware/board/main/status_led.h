// The RGB LED on the dev board shows the connection status.
#pragma once

#include <stdbool.h>
#include <stdint.h>

#include "board_link.h"

void status_led_init(int gpio); // -1 = no LED
void status_led_show(bool configured, board_effect_t effect, int64_t now);
