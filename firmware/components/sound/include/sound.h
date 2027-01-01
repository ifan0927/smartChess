// Plays the board's sounds from flash through the I2S amplifier (MAX98357A on the main board).
// Every call returns at once and may come from any task. Without sound hardware or without
// the flash partition "sounds" they do nothing.
#pragma once

#include "esp_err.h"
#include "sound_mix.h"

typedef struct {
    int data_gpio, bclk_gpio, lrclk_gpio; // data_gpio < 0: no sound hardware
    int amp_gpio;                         // high = amplifier on, -1 = always on
} sound_config_t;

esp_err_t sound_start(const sound_config_t *config);

void sound_play(const char *key);                                       // one sound, on top of the others
void sound_play_list(const char (*keys)[SOUND_KEY_SIZE], int count);    // see sound_mix_list()
void sound_set_volume(int volume);                                      // 0-10
