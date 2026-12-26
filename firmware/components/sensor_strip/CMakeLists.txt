idf_component_register(SRCS "sensor_strip.c" "strip_logic.c" "led_chain.c"
                       INCLUDE_DIRS "include"
                       REQUIRES esp_driver_i2c esp_driver_rmt
                       PRIV_REQUIRES esp_rom esp_timer)
