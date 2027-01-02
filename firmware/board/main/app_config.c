#include "app_config.h"

#include <string.h>

#include "esp_check.h"
#include "nvs.h"
#include "nvs_flash.h"

static const char *TAG = "config";
static nvs_handle_t nvs;

esp_err_t app_config_init(void)
{
    // An unreadable partition is reported, not erased: it holds the token and Wi-Fi passwords.
    ESP_RETURN_ON_ERROR(nvs_flash_init(), TAG, "NVS is unreadable; 'idf.py erase-flash' resets it");
    return nvs_open("board", NVS_READWRITE, &nvs);
}

static bool get_str(const char *key, char *out, size_t size)
{
    return nvs_get_str(nvs, key, out, &size) == ESP_OK && out[0];
}

bool app_config_backend(backend_config_t *out)
{
    memset(out, 0, sizeof(*out));
    return get_str("url", out->url, sizeof(out->url)) && get_str("board_id", out->board_id, sizeof(out->board_id))
           && get_str("token", out->token, sizeof(out->token));
}

static bool valid_board_id(const char *s)
{
    if (!*s) {
        return false;
    }
    for (; *s; s++) {
        if (!((*s >= 'a' && *s <= 'z') || (*s >= '0' && *s <= '9') || *s == '-' || *s == '_')) {
            return false;
        }
    }
    return true;
}

esp_err_t app_config_set_backend(const backend_config_t *c)
{
    bool https = !strncmp(c->url, "https://", 8) && c->url[8];
    bool http = !strncmp(c->url, "http://", 7) && c->url[7] && !strncmp(c->board_id, "sim-", 4);
    if (!(https || http) || !valid_board_id(c->board_id) || !c->token[0]) {
        return ESP_ERR_INVALID_ARG;
    }
    char url[sizeof(c->url)];
    strlcpy(url, c->url, sizeof(url));
    size_t len = strlen(url);
    if (url[len - 1] == '/') {
        url[len - 1] = 0;
    }
    ESP_RETURN_ON_ERROR(nvs_set_str(nvs, "url", url), TAG, "save");
    ESP_RETURN_ON_ERROR(nvs_set_str(nvs, "board_id", c->board_id), TAG, "save");
    ESP_RETURN_ON_ERROR(nvs_set_str(nvs, "token", c->token), TAG, "save");
    return nvs_commit(nvs);
}

int app_config_wifi(wifi_network_t out[WIFI_MAX_NETWORKS])
{
    size_t size = WIFI_MAX_NETWORKS * sizeof(out[0]);
    if (nvs_get_blob(nvs, "wifi", out, &size) != ESP_OK) {
        return 0;
    }
    return size / sizeof(out[0]);
}

static esp_err_t save_wifi(const wifi_network_t *list, int count)
{
    esp_err_t err = count ? nvs_set_blob(nvs, "wifi", list, count * sizeof(list[0])) : nvs_erase_key(nvs, "wifi");
    return err == ESP_OK ? nvs_commit(nvs) : err;
}

esp_err_t app_config_wifi_add(const char *ssid, const char *password)
{
    size_t pw = strlen(password);
    if (!ssid[0] || strlen(ssid) > 32 || (pw && (pw < 8 || pw > 63))) {
        return ESP_ERR_INVALID_ARG;
    }
    wifi_network_t list[WIFI_MAX_NETWORKS];
    int count = app_config_wifi(list), i = 0;
    while (i < count && strcmp(list[i].ssid, ssid)) {
        i++;
    }
    if (i == WIFI_MAX_NETWORKS) {
        return ESP_ERR_NO_MEM;
    }
    memset(&list[i], 0, sizeof(list[i]));
    strlcpy(list[i].ssid, ssid, sizeof(list[i].ssid));
    strlcpy(list[i].password, password, sizeof(list[i].password));
    return save_wifi(list, i == count ? count + 1 : count);
}

esp_err_t app_config_wifi_remove(const char *ssid)
{
    wifi_network_t list[WIFI_MAX_NETWORKS];
    int count = app_config_wifi(list);
    for (int i = 0; i < count; i++) {
        if (!strcmp(list[i].ssid, ssid)) {
            list[i] = list[count - 1];
            return save_wifi(list, count - 1);
        }
    }
    return ESP_ERR_NOT_FOUND;
}

void app_config_load_settings(int *volume, int *brightness)
{
    uint8_t value;
    if (nvs_get_u8(nvs, "volume", &value) == ESP_OK) {
        *volume = value;
    }
    if (nvs_get_u8(nvs, "brightness", &value) == ESP_OK) {
        *brightness = value;
    }
}

bool app_config_free_play(void)
{
    uint8_t value = 0;
    nvs_get_u8(nvs, "free_play", &value);
    return value;
}

void app_config_save_free_play(bool on)
{
    nvs_set_u8(nvs, "free_play", on);
    nvs_commit(nvs);
}

void app_config_save_settings(int volume, int brightness)
{
    // NVS skips the write when the value has not changed.
    nvs_set_u8(nvs, "volume", volume);
    nvs_set_u8(nvs, "brightness", brightness);
    nvs_commit(nvs);
}
