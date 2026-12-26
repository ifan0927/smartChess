#include "net.h"

#include <stdlib.h>
#include <string.h>

#include "app_config.h"
#include "esp_check.h"
#include "esp_event.h"
#include "esp_netif.h"
#include "esp_wifi.h"
#include "freertos/FreeRTOS.h"
#include "freertos/event_groups.h"
#include "freertos/task.h"

#define CONNECT_TIMEOUT_MS 20000
#define RETRY_MS 5000
#define NOT_SEEN (-128)

#define GOT_IP BIT0
#define DISCONNECTED BIT1
#define CHANGED BIT2

static const char *TAG = "wifi";
static EventGroupHandle_t events;
static void (*up_callback)(void);

static const char *explain(uint8_t reason)
{
    switch (reason) {
    case WIFI_REASON_NO_AP_FOUND:
        return "not found (the board only sees 2.4 GHz networks)";
    case WIFI_REASON_AUTH_EXPIRE:
    case WIFI_REASON_AUTH_FAIL:
    case WIFI_REASON_4WAY_HANDSHAKE_TIMEOUT:
    case WIFI_REASON_HANDSHAKE_TIMEOUT:
        return "refused, wrong password?";
    case WIFI_REASON_BEACON_TIMEOUT:
        return "signal lost";
    default:
        return "disconnected";
    }
}

static void on_event(void *arg, esp_event_base_t base, int32_t id, void *data)
{
    if (base == IP_EVENT && id == IP_EVENT_STA_GOT_IP) {
        const ip_event_got_ip_t *e = data;
        ESP_LOGI(TAG, "connected, IP " IPSTR, IP2STR(&e->ip_info.ip));
        xEventGroupClearBits(events, DISCONNECTED);
        xEventGroupSetBits(events, GOT_IP);
        up_callback();
    } else if (base == IP_EVENT && id == IP_EVENT_STA_LOST_IP) {
        xEventGroupClearBits(events, GOT_IP);
        xEventGroupSetBits(events, DISCONNECTED);
    } else if (base == WIFI_EVENT && id == WIFI_EVENT_STA_DISCONNECTED) {
        const wifi_event_sta_disconnected_t *e = data;
        ESP_LOGW(TAG, "\"%.*s\": %s (reason %d)", e->ssid_len, (const char *)e->ssid, explain(e->reason), e->reason);
        xEventGroupClearBits(events, GOT_IP);
        xEventGroupSetBits(events, DISCONNECTED);
    }
}

// Sorts the stored networks by signal strength. Networks the scan did not see go last:
// they may be hidden.
static void sort_by_signal(wifi_network_t *list, int count)
{
    int rssi[WIFI_MAX_NETWORKS];
    for (int i = 0; i < count; i++) {
        rssi[i] = NOT_SEEN;
    }
    if (esp_wifi_scan_start(NULL, true) == ESP_OK) {
        uint16_t found = 0;
        esp_wifi_scan_get_ap_num(&found);
        wifi_ap_record_t *aps = calloc(found ? found : 1, sizeof(*aps));
        if (aps && esp_wifi_scan_get_ap_records(&found, aps) == ESP_OK) {
            for (int a = 0; a < found; a++) {
                for (int i = 0; i < count; i++) {
                    if (!strcmp((const char *)aps[a].ssid, list[i].ssid) && aps[a].rssi > rssi[i]) {
                        rssi[i] = aps[a].rssi;
                    }
                }
            }
        } else {
            esp_wifi_clear_ap_list();
        }
        free(aps);
    }
    for (int i = 1; i < count; i++) {
        for (int j = i; j > 0 && rssi[j] > rssi[j - 1]; j--) {
            wifi_network_t n = list[j];
            int r = rssi[j];
            list[j] = list[j - 1];
            rssi[j] = rssi[j - 1];
            list[j - 1] = n;
            rssi[j - 1] = r;
        }
    }
}

static bool try_connect(const wifi_network_t *network)
{
    wifi_config_t config = {0};
    memcpy(config.sta.ssid, network->ssid, strlen(network->ssid));
    memcpy(config.sta.password, network->password, strlen(network->password));
    config.sta.scan_method = WIFI_ALL_CHANNEL_SCAN; // the strongest access point of a mesh
    config.sta.sort_method = WIFI_CONNECT_AP_BY_SIGNAL;
    config.sta.sae_pwe_h2e = WPA3_SAE_PWE_BOTH;
    // Never join an open network that only borrows the name of a protected one.
    config.sta.threshold.authmode = network->password[0] ? WIFI_AUTH_WPA_PSK : WIFI_AUTH_OPEN;

    ESP_LOGI(TAG, "connecting to \"%s\"", network->ssid);
    xEventGroupClearBits(events, GOT_IP | DISCONNECTED);
    if (esp_wifi_set_config(WIFI_IF_STA, &config) != ESP_OK || esp_wifi_connect() != ESP_OK) {
        return false;
    }
    EventBits_t bits = xEventGroupWaitBits(events, GOT_IP | DISCONNECTED, pdFALSE, pdFALSE, pdMS_TO_TICKS(CONNECT_TIMEOUT_MS));
    if (bits & GOT_IP) {
        return true;
    }
    if (!(bits & DISCONNECTED)) {
        ESP_LOGW(TAG, "\"%s\": no IP address in time", network->ssid);
        esp_wifi_disconnect();
        xEventGroupWaitBits(events, DISCONNECTED, pdFALSE, pdFALSE, pdMS_TO_TICKS(1000));
    }
    return false;
}

static void wifi_task(void *arg)
{
    for (;;) {
        wifi_network_t list[WIFI_MAX_NETWORKS];
        xEventGroupClearBits(events, CHANGED);
        int count = app_config_wifi(list);
        if (!count) {
            ESP_LOGW(TAG, "no network stored yet, use: wifi add <name> <password>");
            xEventGroupWaitBits(events, CHANGED, pdFALSE, pdFALSE, portMAX_DELAY);
            continue;
        }
        sort_by_signal(list, count);
        bool connected = false;
        for (int i = 0; i < count && !connected; i++) {
            connected = try_connect(&list[i]);
        }
        if (connected) {
            xEventGroupWaitBits(events, DISCONNECTED, pdFALSE, pdFALSE, portMAX_DELAY);
            esp_wifi_disconnect(); // after a lost IP address the radio link may still be up
        } else {
            xEventGroupWaitBits(events, CHANGED, pdFALSE, pdFALSE, pdMS_TO_TICKS(RETRY_MS));
        }
    }
}

esp_err_t net_start(void (*on_up)(void))
{
    up_callback = on_up;
    events = xEventGroupCreate();
    ESP_RETURN_ON_FALSE(events, ESP_ERR_NO_MEM, TAG, "event group");
    ESP_RETURN_ON_ERROR(esp_netif_init(), TAG, "netif");
    ESP_RETURN_ON_ERROR(esp_event_loop_create_default(), TAG, "event loop");
    esp_netif_create_default_wifi_sta();
    wifi_init_config_t init = WIFI_INIT_CONFIG_DEFAULT();
    ESP_RETURN_ON_ERROR(esp_wifi_init(&init), TAG, "init");
    ESP_RETURN_ON_ERROR(esp_event_handler_register(WIFI_EVENT, WIFI_EVENT_STA_DISCONNECTED, on_event, NULL), TAG, "handler");
    ESP_RETURN_ON_ERROR(esp_event_handler_register(IP_EVENT, ESP_EVENT_ANY_ID, on_event, NULL), TAG, "handler");
    ESP_RETURN_ON_ERROR(esp_wifi_set_storage(WIFI_STORAGE_RAM), TAG, "storage");
    ESP_RETURN_ON_ERROR(esp_wifi_set_mode(WIFI_MODE_STA), TAG, "mode");
    ESP_RETURN_ON_ERROR(esp_wifi_start(), TAG, "start");
    ESP_RETURN_ON_ERROR(esp_wifi_set_ps(WIFI_PS_NONE), TAG, "power save"); // mains powered: answer quickly
    return xTaskCreate(wifi_task, "wifi", 4096, NULL, 4, NULL) == pdPASS ? ESP_OK : ESP_ERR_NO_MEM;
}

bool net_is_up(void) { return events && (xEventGroupGetBits(events) & GOT_IP); }

void net_networks_changed(void)
{
    if (events) {
        xEventGroupSetBits(events, CHANGED);
    }
}
