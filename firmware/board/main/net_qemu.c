#include "net.h"

#include "esp_check.h"
#include "esp_eth.h"
#include "esp_eth_mac_openeth.h"
#include "esp_event.h"
#include "esp_netif.h"

static const char *TAG = "net";
static volatile bool up;
static void (*up_callback)(void);

static void on_event(void *arg, esp_event_base_t base, int32_t id, void *data)
{
    up = base == IP_EVENT && id == IP_EVENT_ETH_GOT_IP;
    if (up) {
        ESP_LOGI(TAG, "network up (QEMU)");
        up_callback();
    }
}

esp_err_t net_start(void (*on_up)(void))
{
    up_callback = on_up;
    ESP_RETURN_ON_ERROR(esp_netif_init(), TAG, "netif");
    ESP_RETURN_ON_ERROR(esp_event_loop_create_default(), TAG, "event loop");
    ESP_RETURN_ON_ERROR(esp_event_handler_register(IP_EVENT, IP_EVENT_ETH_GOT_IP, on_event, NULL), TAG, "handler");
    ESP_RETURN_ON_ERROR(esp_event_handler_register(ETH_EVENT, ETHERNET_EVENT_DISCONNECTED, on_event, NULL), TAG, "handler");

    esp_netif_config_t netif_config = ESP_NETIF_DEFAULT_ETH();
    esp_netif_t *netif = esp_netif_new(&netif_config);
    eth_mac_config_t mac_config = ETH_MAC_DEFAULT_CONFIG();
    eth_phy_config_t phy_config = ETH_PHY_DEFAULT_CONFIG();
    phy_config.autonego_timeout_ms = 100;
    esp_eth_config_t config = ETH_DEFAULT_CONFIG(esp_eth_mac_new_openeth(&mac_config), esp_eth_phy_new_dp83848(&phy_config));
    esp_eth_handle_t eth;
    ESP_RETURN_ON_ERROR(esp_eth_driver_install(&config, &eth), TAG, "driver");
    ESP_RETURN_ON_ERROR(esp_netif_attach(netif, esp_eth_new_netif_glue(eth)), TAG, "attach");
    return esp_eth_start(eth);
}

bool net_is_up(void) { return up; }
void net_networks_changed(void) {}
