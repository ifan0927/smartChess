// Mixes the board's sounds. Pure logic: no I/O, call it from one task.
//
// The sounds come as one block of memory (the flash partition "sounds", made by
// firmware/board/sounds/pack.py): "SND1", uint32 count, then for every sound
// char key[32], uint32 offset, uint32 samples, then 16 kHz mono 16-bit samples. Little endian.
#pragma once

#include <stdbool.h>
#include <stddef.h>
#include <stdint.h>

#define SOUND_RATE 16000
#define SOUND_KEY_SIZE 32
#define SOUND_VOICES 6      // sounds that can be heard at the same time
#define SOUND_LIST 8

typedef struct {
    const int16_t *pcm;     // NULL = free
    uint32_t left;
} sound_voice_t;

typedef struct {
    const uint8_t *pack;    // NULL = no sounds
    uint32_t count;
    sound_voice_t voices[SOUND_VOICES];
    char list[SOUND_LIST][SOUND_KEY_SIZE]; // waiting, played one after another
    int waiting;
    int last;               // voice that the list waits for, -1 = none
    bool stopping;
} sound_mix_t;

// Returns false, and plays nothing from then on, if this is not a complete pack. It has to
// stay in memory and be aligned to 4 bytes.
bool sound_mix_init(sound_mix_t *mix, const void *pack, size_t size);

// Plays one sound now, on top of everything else. An unknown key is skipped.
void sound_mix_play(sound_mix_t *mix, const char *key);

// Starts a list now. It replaces what was waiting; a sound that is playing rings out.
// An empty list stops all sound.
void sound_mix_list(sound_mix_t *mix, const char (*keys)[SOUND_KEY_SIZE], int count);

// Writes the next samples. volume: 0-10. Returns false if nothing is playing (all zero).
bool sound_mix_render(sound_mix_t *mix, int16_t *out, int samples, int volume);
