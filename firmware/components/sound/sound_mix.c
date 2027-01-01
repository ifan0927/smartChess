#include "sound_mix.h"

#include <stdio.h>
#include <string.h>

#define HEADER 8

typedef struct {
    char key[SOUND_KEY_SIZE];
    uint32_t offset, samples;
} entry_t;

static const entry_t *entries(const sound_mix_t *m) { return (const entry_t *)(m->pack + HEADER); }

bool sound_mix_init(sound_mix_t *m, const void *pack, size_t size)
{
    memset(m, 0, sizeof(*m));
    m->last = -1;
    const uint8_t *p = pack;
    if (size < HEADER || memcmp(p, "SND1", 4)) {
        return false;
    }
    uint32_t count;
    memcpy(&count, p + 4, sizeof(count));
    if (count > (size - HEADER) / sizeof(entry_t)) {
        return false;
    }
    const entry_t *e = (const entry_t *)(p + HEADER);
    for (uint32_t i = 0; i < count; i++) {
        if (e[i].offset % 2 || e[i].offset > size || e[i].samples > (size - e[i].offset) / 2 || e[i].key[SOUND_KEY_SIZE - 1]) {
            return false;
        }
    }
    m->pack = p;
    m->count = count;
    return true;
}

// Returns the voice, or -1 if there is no such sound.
static int start(sound_mix_t *m, const char *key)
{
    const entry_t *e = NULL;
    for (uint32_t i = 0; i < m->count && !e; i++) {
        if (!strcmp(entries(m)[i].key, key)) {
            e = &entries(m)[i];
        }
    }
    if (!e || !e->samples) {
        return -1;
    }
    int v = 0; // a free voice, or the one that is closest to its end
    for (int i = 1; i < SOUND_VOICES; i++) {
        if (m->voices[i].left < m->voices[v].left) {
            v = i;
        }
    }
    if (m->last == v) {
        m->last = -1;
    }
    m->voices[v] = (sound_voice_t){.pcm = (const int16_t *)(m->pack + e->offset), .left = e->samples};
    return v;
}

static void next_in_list(sound_mix_t *m)
{
    while (m->waiting && (m->last < 0 || !m->voices[m->last].left)) {
        m->last = start(m, m->list[0]);
        m->waiting--;
        memmove(m->list[0], m->list[1], m->waiting * sizeof(m->list[0]));
    }
}

static void silence(sound_mix_t *m)
{
    memset(m->voices, 0, sizeof(m->voices));
    m->last = -1;
    m->stopping = false;
}

void sound_mix_play(sound_mix_t *m, const char *key)
{
    if (m->stopping) {
        silence(m);
    }
    start(m, key);
}

void sound_mix_list(sound_mix_t *m, const char (*keys)[SOUND_KEY_SIZE], int count)
{
    if (m->stopping) {
        silence(m);
    }
    m->waiting = count < SOUND_LIST ? count : SOUND_LIST;
    for (int i = 0; i < m->waiting; i++) {
        snprintf(m->list[i], SOUND_KEY_SIZE, "%s", keys[i]);
    }
    m->last = -1;
    m->stopping = count == 0;
}

bool sound_mix_render(sound_mix_t *m, int16_t *out, int samples, int volume)
{
    next_in_list(m);
    bool playing = false;
    for (int v = 0; v < SOUND_VOICES; v++) {
        playing |= m->voices[v].left > 0;
    }
    memset(out, 0, samples * sizeof(*out));
    if (!playing) {
        m->stopping = false;
        return false;
    }
    for (int i = 0; i < samples; i++) {
        int32_t sum = 0;
        for (int v = 0; v < SOUND_VOICES; v++) {
            if (m->voices[v].left) {
                sum += *m->voices[v].pcm++;
                m->voices[v].left--;
            }
        }
        sum = sum * (volume * volume) / 100; // the ear hears loudness in ratios
        if (m->stopping) {
            sum = sum * (samples - i) / samples; // fade out instead of a click
        }
        out[i] = sum > INT16_MAX ? INT16_MAX : sum < INT16_MIN ? INT16_MIN : sum;
    }
    if (m->stopping) {
        silence(m);
    }
    return true;
}
