if(CONFIG_BOARD_NET_QEMU)
    set(net "net_qemu.c")
else()
    set(net "net_wifi.c")
endif()

idf_component_register(SRCS "main.c" "app_config.c" "backend.c" "console.c" "status_led.c" ${net}
                       PRIV_REQUIRES board_link sensor_strip console nvs_flash esp_http_client
                                     mbedtls esp_wifi esp_netif esp_event esp_eth esp_timer
                                     esp_driver_gpio esp_app_format)
