#include "led_chain.h"

#include <stdlib.h>

#include "driver/rmt_encoder.h"
#include "driver/rmt_tx.h"
#include "esp_check.h"
#include "esp_rom_sys.h"

#define RMT_HZ 10000000   // one tick = 0.1 us
#define LATCH_US 300      // low time that ends a frame

static const char *TAG = "led_chain";

struct led_chain {
    rmt_channel_handle_t channel;
    rmt_encoder_handle_t encoder;
};

esp_err_t led_chain_new(int gpio, int mem_blocks, led_chain_handle_t *out)
{
    ESP_RETURN_ON_FALSE(out, ESP_ERR_INVALID_ARG, TAG, "no output handle");
    esp_err_t ret = ESP_OK;
    struct led_chain *chain = calloc(1, sizeof(*chain));
    ESP_RETURN_ON_FALSE(chain, ESP_ERR_NO_MEM, TAG, "out of memory");

    rmt_tx_channel_config_t channel_config = {
        .gpio_num = gpio,
        .clk_src = RMT_CLK_SRC_DEFAULT,
        .resolution_hz = RMT_HZ,
        .mem_block_symbols = SOC_RMT_MEM_WORDS_PER_CHANNEL * mem_blocks,
        .trans_queue_depth = 1,
        .intr_priority = 3, // refilling the memory is urgent: a gap of 80 us ends the frame
    };
    // Timing that suits both SK6812 and WS2812B: 0 = 0.3/0.9 us, 1 = 0.7/0.6 us (high/low).
    rmt_bytes_encoder_config_t encoder_config = {
        .bit0 = {.level0 = 1, .duration0 = 3, .level1 = 0, .duration1 = 9},
        .bit1 = {.level0 = 1, .duration0 = 7, .level1 = 0, .duration1 = 6},
        .flags.msb_first = 1,
    };
    ESP_GOTO_ON_ERROR(rmt_new_tx_channel(&channel_config, &chain->channel), err, TAG, "RMT channel");
    ESP_GOTO_ON_ERROR(rmt_new_bytes_encoder(&encoder_config, &chain->encoder), err, TAG, "RMT encoder");
    ESP_GOTO_ON_ERROR(rmt_enable(chain->channel), err, TAG, "RMT enable");
    *out = chain;
    return ESP_OK;

err:
    if (chain->encoder) {
        rmt_del_encoder(chain->encoder);
    }
    if (chain->channel) {
        rmt_del_channel(chain->channel);
    }
    free(chain);
    return ret;
}

esp_err_t led_chain_write(led_chain_handle_t chain, const uint8_t *grb, size_t len)
{
    rmt_transmit_config_t config = {.flags.queue_nonblocking = true};
    ESP_RETURN_ON_ERROR(rmt_transmit(chain->channel, chain->encoder, grb, len, &config), TAG, "transmit");
    ESP_RETURN_ON_ERROR(rmt_tx_wait_all_done(chain->channel, 100), TAG, "transmit timeout");
    esp_rom_delay_us(LATCH_US);
    return ESP_OK;
}
