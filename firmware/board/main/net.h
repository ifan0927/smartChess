// Network connection: Wi-Fi on the board, emulated Ethernet in QEMU.
#pragma once

#include <stdbool.h>

#include "esp_err.h"

// Connects in the background and keeps reconnecting. on_up is called from another task
// each time the board gets an IP address.
esp_err_t net_start(void (*on_up)(void));
bool net_is_up(void);
void net_networks_changed(void); // the stored Wi-Fi list was edited
