#include "status_led.h"

#include <string.h>

#include "esp_log.h"
#include "led_chain.h"

static led_chain_handle_t led;

void status_led_init(int gpio)
{
    if (gpio >= 0 && led_chain_new(gpio, 1, &led) != ESP_OK) {
        ESP_LOGW("led", "status LED not available");
        led = NULL;
    }
}

void status_led_show(bool configured, board_effect_t effect, int64_t now)
{
    static uint8_t shown[3] = {1, 1, 1};
    bool blink_on = now / 400 % 2;
    uint8_t r = 0, g = 0, b = 0; // dim: this LED is blinding at full brightness
    if (!configured) {
        r = b = 8;
    } else {
        switch (effect) {
        case BOARD_EFFECT_NONE: g = 8; break;
        case BOARD_EFFECT_WAITING: g = b = 8; break;
        case BOARD_EFFECT_BOOT:
        case BOARD_EFFECT_CONNECTING: b = blink_on ? 16 : 0; break;
        case BOARD_EFFECT_OFFLINE: r = 12; g = 6; break;
        case BOARD_EFFECT_ERROR: r = blink_on ? 16 : 0; break;
        }
    }
    const uint8_t grb[3] = {g, r, b};
    if (led && memcmp(grb, shown, sizeof(grb)) && led_chain_write(led, grb, sizeof(grb)) == ESP_OK) {
        memcpy(shown, grb, sizeof(grb));
    }
}
