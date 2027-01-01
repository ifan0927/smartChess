#include "sound.h"

#include <stdio.h>
#include <string.h>

#include "driver/gpio.h"
#include "driver/i2s_std.h"
#include "esp_check.h"
#include "esp_log.h"
#include "esp_partition.h"
#include "freertos/FreeRTOS.h"
#include "freertos/queue.h"
#include "freertos/task.h"

#define BLOCK 256           // samples, 16 ms
#define AMP_OFF_BLOCKS 30   // switch the amplifier off after half a second of silence

static const char *TAG = "sound";

typedef struct {
    bool is_list;
    int count;
    char keys[SOUND_LIST][SOUND_KEY_SIZE];
} command_t;

static QueueHandle_t commands;      // NULL = no sound
static i2s_chan_handle_t i2s;
static int amp_gpio;
static volatile int volume = 6;
static sound_mix_t mix;

static void amp(bool on)
{
    if (amp_gpio >= 0) {
        gpio_set_level(amp_gpio, on);
    }
}

static void sound_task(void *arg)
{
    static command_t c;
    static int16_t block[BLOCK];
    int silent = AMP_OFF_BLOCKS;
    size_t written;
    for (;;) {
        bool idle = silent >= AMP_OFF_BLOCKS;
        while (xQueueReceive(commands, &c, idle ? portMAX_DELAY : 0)) {
            idle = false;
            if (c.is_list) {
                sound_mix_list(&mix, c.keys, c.count);
            } else {
                sound_mix_play(&mix, c.keys[0]);
            }
        }
        if (silent >= AMP_OFF_BLOCKS) {
            i2s_channel_enable(i2s); // the clock has to run before the amplifier starts
            amp(true);
            memset(block, 0, sizeof(block)); // it needs a few ms to wake up
            i2s_channel_write(i2s, block, sizeof(block), &written, portMAX_DELAY);
        }
        silent = sound_mix_render(&mix, block, BLOCK, volume) ? 0 : silent >= AMP_OFF_BLOCKS ? 1 : silent + 1;
        i2s_channel_write(i2s, block, sizeof(block), &written, portMAX_DELAY);
        if (silent >= AMP_OFF_BLOCKS) {
            amp(false);
            i2s_channel_disable(i2s);
        }
    }
}

static esp_err_t start_i2s(const sound_config_t *config)
{
    i2s_chan_config_t channel = I2S_CHANNEL_DEFAULT_CONFIG(I2S_NUM_AUTO, I2S_ROLE_MASTER);
    channel.auto_clear = true; // silence, not a repeated block, if we are ever late
    ESP_RETURN_ON_ERROR(i2s_new_channel(&channel, &i2s, NULL), TAG, "channel");
    i2s_std_config_t std = {
        .clk_cfg = I2S_STD_CLK_DEFAULT_CONFIG(SOUND_RATE),
        // Mono goes out on both slots, so it does not matter which one the amplifier plays.
        .slot_cfg = I2S_STD_PHILIPS_SLOT_DEFAULT_CONFIG(I2S_DATA_BIT_WIDTH_16BIT, I2S_SLOT_MODE_MONO),
        .gpio_cfg = {
            .mclk = I2S_GPIO_UNUSED,
            .bclk = config->bclk_gpio,
            .ws = config->lrclk_gpio,
            .dout = config->data_gpio,
            .din = I2S_GPIO_UNUSED,
        },
    };
    std.slot_cfg.slot_mask = I2S_STD_SLOT_BOTH;
    ESP_RETURN_ON_ERROR(i2s_channel_init_std_mode(i2s, &std), TAG, "pins");
    amp_gpio = config->amp_gpio;
    if (amp_gpio >= 0) {
        const gpio_config_t out = {.pin_bit_mask = 1ULL << (amp_gpio & 63), .mode = GPIO_MODE_OUTPUT};
        ESP_RETURN_ON_ERROR(gpio_config(&out), TAG, "amplifier pin");
        amp(false);
    }
    return ESP_OK;
}

esp_err_t sound_start(const sound_config_t *config)
{
    if (config->data_gpio < 0) {
        return ESP_OK;
    }
    const esp_partition_t *p = esp_partition_find_first(ESP_PARTITION_TYPE_DATA, ESP_PARTITION_SUBTYPE_ANY, "sounds");
    const void *pack;
    esp_partition_mmap_handle_t handle;
    if (!p || esp_partition_mmap(p, 0, p->size, ESP_PARTITION_MMAP_DATA, &pack, &handle) != ESP_OK
        || !sound_mix_init(&mix, pack, p->size)) {
        ESP_LOGW(TAG, "no sounds in flash, the board stays silent");
        return ESP_OK;
    }
    ESP_RETURN_ON_ERROR(start_i2s(config), TAG, "I2S");
    commands = xQueueCreate(8, sizeof(command_t));
    if (!commands || xTaskCreate(sound_task, "sound", 4096, NULL, 10, NULL) != pdPASS) {
        return ESP_ERR_NO_MEM;
    }
    ESP_LOGI(TAG, "%u sounds", (unsigned)mix.count);
    return ESP_OK;
}

void sound_play(const char *key)
{
    command_t c = {.count = 1};
    snprintf(c.keys[0], SOUND_KEY_SIZE, "%s", key);
    if (commands) {
        xQueueSend(commands, &c, 0); // better lose a sound than hold up the board
    }
}

void sound_play_list(const char (*keys)[SOUND_KEY_SIZE], int count)
{
    command_t c = {.is_list = true, .count = count < SOUND_LIST ? count : SOUND_LIST};
    memcpy(c.keys, keys, c.count * sizeof(c.keys[0]));
    if (commands) {
        xQueueSend(commands, &c, 0);
    }
}

void sound_set_volume(int v) { volume = v < 0 ? 0 : v > 10 ? 10 : v; }
