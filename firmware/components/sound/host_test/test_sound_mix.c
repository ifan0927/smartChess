#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#include "sound_mix.h"

#define CHECK(x) \
    do { \
        if (!(x)) { \
            printf("%s:%d: %s\n", __FILE__, __LINE__, #x); \
            exit(1); \
        } \
    } while (0)

static sound_mix_t mix;
static int16_t out[256];

static bool render(int volume) { return sound_mix_render(&mix, out, 256, volume); }

static int peak(void)
{
    int max = 0;
    for (int i = 0; i < 256; i++) {
        max = abs(out[i]) > max ? abs(out[i]) : max;
    }
    return max;
}

static int blocks_until_silence(int volume)
{
    int n = 0;
    while (render(volume)) {
        CHECK(++n < 10000);
    }
    CHECK(peak() == 0);
    return n;
}

static void list(const char *a, const char *b)
{
    char keys[2][SOUND_KEY_SIZE] = {0};
    snprintf(keys[0], sizeof(keys[0]), "%s", a ? a : "");
    snprintf(keys[1], sizeof(keys[1]), "%s", b ? b : "");
    sound_mix_list(&mix, keys, !!a + !!b);
}

// Two hand-made sounds: "a" = 300 samples of 1000, "b" = 300 samples of 30000.
static void test_mixing(void)
{
    static _Alignas(4) uint8_t pack[8 + 2 * 40 + 1200];
    uint32_t count = 2, samples = 300;
    memcpy(pack, "SND1", 4);
    memcpy(pack + 4, &count, 4);
    for (uint32_t i = 0; i < 2; i++) {
        uint32_t offset = 88 + i * 600;
        pack[8 + i * 40] = 'a' + i;
        memcpy(pack + 8 + i * 40 + 32, &offset, 4);
        memcpy(pack + 8 + i * 40 + 36, &samples, 4);
        for (int s = 0; s < 300; s++) {
            ((int16_t *)(pack + offset))[s] = i ? 30000 : 1000;
        }
    }
    CHECK(!sound_mix_init(&mix, pack, sizeof(pack) - 1)); // cut off
    CHECK(!render(10));
    CHECK(!sound_mix_init(&mix, "\xff\xff\xff\xff\xff\xff\xff\xff", 8)); // empty flash
    CHECK(sound_mix_init(&mix, pack, sizeof(pack)));
    CHECK(!render(10));

    sound_mix_play(&mix, "a");
    CHECK(render(10) && out[0] == 1000 && out[255] == 1000);
    sound_mix_play(&mix, "a"); // on top
    CHECK(render(10) && out[0] == 2000 && out[43] == 2000 && out[44] == 1000);
    CHECK(render(10) && out[43] == 1000 && out[44] == 0);
    CHECK(!render(10));

    sound_mix_play(&mix, "a");
    CHECK(render(5) && out[0] == 250);
    CHECK(render(0) && peak() == 0);

    sound_mix_play(&mix, "b");
    sound_mix_play(&mix, "b");
    CHECK(render(10) && out[0] == INT16_MAX); // limited, no overflow
    for (int i = 0; i < 20; i++) {
        sound_mix_play(&mix, "b"); // more than there are voices
    }
    CHECK(render(10) && peak() == INT16_MAX);
    blocks_until_silence(10);

    list("a", "b"); // one after the other
    CHECK(render(10) && out[0] == 1000);
    CHECK(render(10) && out[0] == 1000 && out[255] == 0);
    CHECK(render(10) && out[0] == 30000);
    list("a", NULL); // a new list starts at once, "b" rings out
    CHECK(render(10) && out[0] == 31000 && out[44] == 1000);
    blocks_until_silence(10);

    list("a", "b");
    render(10);
    list("a", NULL); // replaces the waiting "b"
    while (render(10)) {
        CHECK(peak() <= 2000);
    }

    list("unknown", "a");
    CHECK(render(10) && out[0] == 1000);
    list(NULL, NULL);
    CHECK(render(10) && out[0] > 900 && out[43] < 900 && peak() <= 1000); // fades
    CHECK(!render(10));
    sound_mix_play(&mix, "a");
    CHECK(render(10));
}

static void test_real_sounds(const char *path)
{
    FILE *f = fopen(path, "rb");
    CHECK(f);
    fseek(f, 0, SEEK_END);
    long size = ftell(f);
    rewind(f);
    void *pack = malloc(size);
    CHECK(fread(pack, 1, size, f) == (size_t)size);
    fclose(f);
    CHECK(sound_mix_init(&mix, pack, size) && mix.count == 56);
    list("player_captures_easy", "opponent_moved_easy");
    int n = blocks_until_silence(10) * 256;
    CHECK(n > 2 * SOUND_RATE && n < 3 * SOUND_RATE);
    for (uint32_t i = 0; i < mix.count; i++) {
        const char *key = (const char *)pack + 8 + 40 * i;
        sound_mix_play(&mix, key);
        int max = 0;
        while (render(10)) {
            max = peak() > max ? peak() : max;
        }
        if (max < 1500 || max >= INT16_MAX) { // silent or clipped
            printf("%s: peak %d\n", key, max);
            exit(1);
        }
    }
    free(pack);
}

int main(int argc, char **argv)
{
    CHECK(argc == 2);
    test_mixing();
    test_real_sounds(argv[1]);
    printf("sound: all tests passed\n");
}
