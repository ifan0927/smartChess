if(CONFIG_BOARD_NET_QEMU)
    set(net "net_qemu.c")
else()
    set(net "net_wifi.c")
endif()

idf_component_register(SRCS "main.c" "app_config.c" "backend.c" "console.c" "status_led.c" "strips.c" ${net}
                       PRIV_REQUIRES board_link lights sensor_strip sound console nvs_flash esp_http_client
                                     mbedtls esp_wifi esp_netif esp_event esp_eth esp_timer
                                     esp_driver_gpio esp_app_format)

# The image of the partition "sounds", flashed together with the firmware.
if(CONFIG_BOARD_SOUND)
    if(CONFIG_BOARD_SOUND_MID)
        set(sounds "${CMAKE_CURRENT_LIST_DIR}/../sounds/mid")
    else()
        set(sounds "${CMAKE_CURRENT_LIST_DIR}/../sounds/low")
    endif()
    idf_build_get_property(python PYTHON)
    file(GLOB wavs CONFIGURE_DEPENDS "${sounds}/*.wav")
    set(pack "${CMAKE_CURRENT_LIST_DIR}/../sounds/pack.py")
    set(image "${CMAKE_BINARY_DIR}/sounds.bin")
    partition_table_get_partition_info(size "--partition-name sounds" "size")
    add_custom_command(OUTPUT "${image}" COMMAND ${python} "${pack}" "${sounds}" "${image}" ${size}
                       DEPENDS "${pack}" ${wavs} VERBATIM)
    add_custom_target(sounds_image ALL DEPENDS "${image}")
    esptool_py_flash_to_partition(flash sounds "${image}")
    add_dependencies(flash sounds_image)
endif()
