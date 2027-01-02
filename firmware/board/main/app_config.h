// Settings kept in flash (NVS): backend, token, Wi-Fi networks. Entered over the serial
// console, never compiled in.
#pragma once

#include <stdbool.h>

#include "esp_err.h"

#define WIFI_MAX_NETWORKS 5

typedef struct {
    char url[128];              // without a trailing slash
    char board_id[65];
    char token[129];
} backend_config_t;

typedef struct {
    char ssid[33];
    char password[65];
} wifi_network_t;

esp_err_t app_config_init(void);

// False if the backend has not been set up yet.
bool app_config_backend(backend_config_t *out);

// ESP_ERR_INVALID_ARG if the URL or an id is not acceptable. Plain http:// is only for
// simulator boards ("sim-..."), so a real token never travels unencrypted.
esp_err_t app_config_set_backend(const backend_config_t *config);

// Returns the number of stored networks (up to WIFI_MAX_NETWORKS).
int app_config_wifi(wifi_network_t out[WIFI_MAX_NETWORKS]);
esp_err_t app_config_wifi_add(const char *ssid, const char *password); // replaces the same SSID
esp_err_t app_config_wifi_remove(const char *ssid);

// Leaves the values alone that were never saved.
void app_config_load_settings(int *volume, int *brightness);
void app_config_save_settings(int volume, int brightness);

// Free play goes on after a power-on, even without a network.
bool app_config_free_play(void);
void app_config_save_free_play(bool on);
