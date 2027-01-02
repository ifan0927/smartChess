// Self-test for the 8-cell sensor strip: a cell lights up while its sensor sees a magnet.
// Results are printed on the serial console (115200 baud); press h there for the commands.
#include <inttypes.h>
#include <stdio.h>
#include <string.h>

#include "driver/gpio.h"
#include "esp_err.h"
#include "esp_rom_sys.h"
#include "esp_timer.h"
#include "freertos/FreeRTOS.h"
#include "freertos/task.h"
#include "led_chain.h"
#include "sdkconfig.h"
#include "sensor_strip.h"

#define STRIPS CONFIG_STRIP_TEST_STRIPS
#define CELLS (STRIPS * STRIP_CELLS)
#define ALL_ONLINE ((1u << STRIPS) - 1)

#define POLL_MS 10
#define DEBOUNCE_SAMPLES 3
#define LED_REFRESH_US 500000    // resend the frame now and then in case the strip was replugged
#define HINT_US 5000000
#define WALK_STEP_US 250000

typedef enum { VIEW_LIVE, VIEW_SOLID, VIEW_WALK } view_t;

static sensor_strip_handle_t strip;
static led_chain_handle_t status_led;
static view_t view = VIEW_WALK;
static uint8_t solid[3];
static uint8_t brightness = 96;
static int64_t walk_start_us;
static uint32_t changes[CELLS];   // debounced changes per cell
static uint32_t raw_edges[CELLS]; // changes before debouncing: much higher means flicker

// v0.2 strips carry two sensor versions so that they can be compared.
static bool is_fa(int cell)
{
    return cell % STRIP_CELLS < 4;
}

static void print_help(void)
{
    printf("\nCommands:\n"
           "  l  live view: cells with a magnet light up (blue = FA, green = AJ sensor)\n"
           "  t  LED test: red, green, blue on each cell in turn, then live view\n"
           "  w r g b  all LEDs white / red / green / blue\n"
           "  + -  brightness\n"
           "  s  status and counters\n"
           "  c  clear counters\n"
           "  h  this help\n\n");
}

static void print_status(const sensor_strip_state_t *state)
{
    printf("\nBrightness %u/255\n", brightness);
    for (int i = 0; i < STRIPS; i++) {
        printf("Strip %d (0x%02x): %s\n", i + 1, 0x20 + i, state->online >> i & 1 ? "connected" : "NOT FOUND");
        printf("  cell  sensor  magnet  changes  raw edges\n");
        for (int c = i * STRIP_CELLS; c < (i + 1) * STRIP_CELLS; c++) {
            printf("  %4d  %6s  %6s  %7" PRIu32 "  %9" PRIu32 "\n", c % STRIP_CELLS + 1, is_fa(c) ? "FA" : "AJ",
                   state->occupied >> c & 1 ? "yes" : "-", changes[c], raw_edges[c]);
        }
    }
    printf("\n");
}

// Tell a missing cable apart from a short. The strip has 10 k pull-ups to its 3V3, which win
// against the chip's weak pull-down, so a connected and powered line reads high.
// Must run before the I2C driver takes over the pins.
static void check_line(const char *name, int gpio)
{
    gpio_reset_pin(gpio);
    gpio_set_direction(gpio, GPIO_MODE_INPUT);
    gpio_set_pull_mode(gpio, GPIO_PULLDOWN_ONLY);
    esp_rom_delay_us(200);
    int with_pulldown = gpio_get_level(gpio);
    gpio_set_pull_mode(gpio, GPIO_PULLUP_ONLY);
    esp_rom_delay_us(200);
    int with_pullup = gpio_get_level(gpio);

    const char *result = with_pulldown ? "ok, pulled up by the strip"
                         : with_pullup ? "nothing connected, or the strip has no 3V3"
                                       : "STUCK LOW: shorted to GND or wired to the wrong pin";
    printf("  %s (GPIO%d): %s\n", name, gpio, result);
}

static void set_status_led(uint8_t r, uint8_t g, uint8_t b)
{
    static uint8_t shown[3] = {1, 1, 1};   // not a colour in use, so the first call always writes
    const uint8_t grb[3] = {g, r, b};
    if (status_led && memcmp(shown, grb, sizeof(grb)) != 0) {
        memcpy(shown, grb, sizeof(grb));
        led_chain_write(status_led, grb, sizeof(grb));
    }
}

static void set_solid(uint8_t r, uint8_t g, uint8_t b)
{
    view = VIEW_SOLID;
    solid[0] = r;
    solid[1] = g;
    solid[2] = b;
}

static void change_brightness(int delta)
{
    int value = brightness + delta;
    brightness = value < 16 ? 16 : value > 255 ? 255 : value;
    sensor_strip_set_brightness(strip, brightness);
    printf("Brightness %u/255\n", brightness);
}

// Returns true if the LEDs may need an update.
static bool handle_key(int key, const sensor_strip_state_t *state)
{
    switch (key) {
    case 'l': view = VIEW_LIVE; printf("Live view\n"); return true;
    case 't': view = VIEW_WALK; walk_start_us = esp_timer_get_time(); printf("LED test\n"); return true;
    case 'w': set_solid(255, 255, 255); printf("All white\n"); return true;
    case 'r': set_solid(255, 0, 0); printf("All red\n"); return true;
    case 'g': set_solid(0, 255, 0); printf("All green\n"); return true;
    case 'b': set_solid(0, 0, 255); printf("All blue\n"); return true;
    case '+': change_brightness(16); return true;
    case '-': change_brightness(-16); return true;
    case 's': print_status(state); return false;
    case 'c':
        memset(changes, 0, sizeof(changes));
        memset(raw_edges, 0, sizeof(raw_edges));
        printf("Counters cleared\n");
        return false;
    case 'h':
    case '?': print_help(); return false;
    default: return false;
    }
}

static void draw(uint64_t occupied, int walk_step)
{
    sensor_strip_clear(strip);
    if (view == VIEW_WALK) {
        const int colour = walk_step % 3;
        sensor_strip_set_pixel(strip, walk_step / 3, colour == 0 ? 255 : 0, colour == 1 ? 255 : 0, colour == 2 ? 255 : 0);
    } else {
        for (int c = 0; c < CELLS; c++) {
            if (view == VIEW_SOLID) {
                sensor_strip_set_pixel(strip, c, solid[0], solid[1], solid[2]);
            } else if (occupied >> c & 1) {
                sensor_strip_set_pixel(strip, c, 0, is_fa(c) ? 0 : 255, is_fa(c) ? 255 : 0);
            }
        }
    }
    esp_err_t err = sensor_strip_show(strip);
    if (err != ESP_OK) {
        printf("LED data could not be sent: %s\n", esp_err_to_name(err));
    }
}

static void report_changes(const sensor_strip_state_t *state, const sensor_strip_state_t *previous)
{
    for (int c = 0; c < CELLS; c++) {
        if ((state->raw ^ previous->raw) >> c & 1) {
            raw_edges[c]++;
        }
        if ((state->occupied ^ previous->occupied) >> c & 1) {
            changes[c]++;
            printf("[%8.2f s] strip %d cell %d (%s): %s\n", esp_timer_get_time() / 1e6, c / STRIP_CELLS + 1,
                   c % STRIP_CELLS + 1, is_fa(c) ? "FA" : "AJ", state->occupied >> c & 1 ? "MAGNET" : "empty");
        }
    }
}

static void report_connection(uint8_t online, uint8_t previous)
{
    for (int i = 0; i < STRIPS; i++) {
        if ((online ^ previous) >> i & 1) {
            printf("Strip %d (0x%02x) %s\n", i + 1, 0x20 + i, online >> i & 1 ? "connected" : "DISCONNECTED");
        }
    }
}

void app_main(void)
{
    printf("\n=== Smart chess sensor strip test (strip v0.2) ===\n");
    printf("Checking the I2C lines:\n");
    check_line("SDA", CONFIG_STRIP_TEST_SDA_GPIO);
    check_line("SCL", CONFIG_STRIP_TEST_SCL_GPIO);

    const sensor_strip_config_t config = {
        .sda_gpio = CONFIG_STRIP_TEST_SDA_GPIO,
        .scl_gpio = CONFIG_STRIP_TEST_SCL_GPIO,
        .led_gpio = CONFIG_STRIP_TEST_LED_GPIO,
        .strips = STRIPS,
        .debounce_samples = DEBOUNCE_SAMPLES,
        .brightness = brightness,
        .led_max_ma = CONFIG_STRIP_TEST_LED_MAX_MA,
    };
    ESP_ERROR_CHECK(sensor_strip_new(&config, &strip));
    if (CONFIG_STRIP_TEST_STATUS_LED_GPIO >= 0) {
        ESP_ERROR_CHECK(led_chain_new(CONFIG_STRIP_TEST_STATUS_LED_GPIO, 1, &status_led));
    }
    print_help();

    sensor_strip_state_t previous = {0};
    int64_t last_draw_us = 0, last_hint_us = -HINT_US;
    int last_walk_step = -1;
    walk_start_us = esp_timer_get_time();
    TickType_t wake = xTaskGetTickCount();

    while (true) {
        sensor_strip_state_t state;
        sensor_strip_poll(strip, &state);
        const int64_t now = esp_timer_get_time();

        report_connection(state.online, previous.online);
        report_changes(&state, &previous);
        bool redraw = state.occupied != previous.occupied || state.online != previous.online;

        int key = getchar();
        if (key == EOF) {
            clearerr(stdin);
        } else {
            redraw |= handle_key(key, &state);
        }

        int walk_step = 0;
        if (view == VIEW_WALK) {
            walk_step = (now - walk_start_us) / WALK_STEP_US;
            if (walk_step >= CELLS * 3) {
                view = VIEW_LIVE;
                redraw = true;
                printf("LED test done, live view: put a magnet on a cell\n");
            } else {
                redraw |= walk_step != last_walk_step;
            }
            last_walk_step = walk_step;
        }
        if (redraw || now - last_draw_us >= LED_REFRESH_US) {
            draw(state.occupied, walk_step);
            last_draw_us = now;
        }

        // Onboard LED: green = all strips answer, blinking red = at least one is missing.
        if (state.online == ALL_ONLINE) {
            set_status_led(0, 16, 0);
        } else {
            set_status_led(now / 500000 % 2 ? 16 : 0, 0, 0);
            if (now - last_hint_us >= HINT_US) {
                last_hint_us = now;
                printf("No answer from strip(s):");
                for (int i = 0; i < STRIPS; i++) {
                    if (!(state.online >> i & 1)) {
                        printf(" %d (0x%02x)", i + 1, 0x20 + i);
                    }
                }
                printf(". Unplug USB, check 3V3, GND, SDA, SCL and the address jumpers.\n");
            }
        }

        previous = state;
        xTaskDelayUntil(&wake, pdMS_TO_TICKS(POLL_MS));
    }
}
