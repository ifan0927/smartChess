#include "console.h"

#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#include "app_config.h"
#include "esp_console.h"
#include "esp_system.h"
#include "freertos/FreeRTOS.h"
#include "freertos/task.h"
#include "net.h"
#include "sound.h"

static console_callbacks_t board;
static uint64_t occ;            // the simulated pieces, only used by the console task

static int usage(const char *text)
{
    printf("usage: %s\n", text);
    return 1;
}

static int report(esp_err_t err, const char *ok)
{
    printf("%s\n", err == ESP_OK ? ok : esp_err_to_name(err));
    return err != ESP_OK;
}

// ---- Setup ----

static int cmd_wifi(int argc, char **argv)
{
    if (argc == 2 && !strcmp(argv[1], "list")) {
        wifi_network_t list[WIFI_MAX_NETWORKS];
        int count = app_config_wifi(list);
        for (int i = 0; i < count; i++) {
            printf("  %s\n", list[i].ssid);
        }
        printf("%d of %d stored, %s\n", count, WIFI_MAX_NETWORKS, net_is_up() ? "connected" : "not connected");
        return 0;
    }
    if ((argc == 3 || argc == 4) && !strcmp(argv[1], "add")) {
        esp_err_t err = app_config_wifi_add(argv[2], argc == 4 ? argv[3] : "");
        if (err == ESP_ERR_INVALID_ARG) {
            printf("the name has 1-32 characters, the password 8-63\n");
            return 1;
        }
        if (err == ESP_ERR_NO_MEM) {
            printf("only %d networks fit, remove one first\n", WIFI_MAX_NETWORKS);
            return 1;
        }
        net_networks_changed();
        return report(err, "saved");
    }
    if (argc == 3 && !strcmp(argv[1], "remove")) {
        esp_err_t err = app_config_wifi_remove(argv[2]);
        net_networks_changed();
        return report(err, "removed");
    }
    return usage("wifi list | wifi add <name> [password] | wifi remove <name>   (use \"quotes\" around spaces)");
}

static int cmd_backend(int argc, char **argv)
{
    backend_config_t config;
    if (argc == 1) {
        if (app_config_backend(&config)) {
            printf("url %s\nboard id %s\ntoken (hidden)\n", config.url, config.board_id);
        } else {
            printf("not set\n");
        }
        return 0;
    }
    if (argc != 4) {
        return usage("backend | backend <url> <board-id> <token>");
    }
    memset(&config, 0, sizeof(config));
    if (strlcpy(config.url, argv[1], sizeof(config.url)) >= sizeof(config.url)
        || strlcpy(config.board_id, argv[2], sizeof(config.board_id)) >= sizeof(config.board_id)
        || strlcpy(config.token, argv[3], sizeof(config.token)) >= sizeof(config.token)
        || app_config_set_backend(&config) == ESP_ERR_INVALID_ARG) {
        printf("not saved: use https://... (http://... only with a board id that starts with sim-),\n"
               "and a board id of a-z, 0-9, - and _\n");
        return 1;
    }
    printf("saved, now type: restart\n");
    return 0;
}

static int cmd_restart(int argc, char **argv)
{
    esp_restart();
    return 0;
}

// ---- Simulated board ----

static void lift(int sq) { board.set_occ(occ &= ~(1ULL << sq)); }
static void place(int sq) { board.set_occ(occ |= 1ULL << sq); }

static int cmd_lift(int argc, char **argv)
{
    int sq = argc == 2 ? board_square_parse(argv[1]) : -1;
    if (sq < 0) {
        return usage("lift <square>");
    }
    lift(sq);
    return 0;
}

static int cmd_place(int argc, char **argv)
{
    int sq = argc == 2 ? board_square_parse(argv[1]) : -1;
    if (sq < 0) {
        return usage("place <square>");
    }
    place(sq);
    return 0;
}

static int cmd_move(int argc, char **argv)
{
    int from = argc == 3 ? board_square_parse(argv[1]) : -1;
    int to = argc == 3 ? board_square_parse(argv[2]) : -1;
    if (from < 0 || to < 0 || from == to) {
        return usage("move <from> <to>");
    }
    if (!(occ >> from & 1)) {
        printf("no piece on %s\n", argv[1]);
        return 1;
    }
    // Like a hand: take the captured piece away, lift the own piece, put it down.
    if (occ >> to & 1) {
        lift(to);
        vTaskDelay(pdMS_TO_TICKS(200));
    }
    lift(from);
    vTaskDelay(pdMS_TO_TICKS(200));
    place(to);
    return 0;
}

static int cmd_setup(int argc, char **argv)
{
    board.set_occ(occ = BOARD_LINK_START_OCC);
    return 0;
}

static int cmd_clear(int argc, char **argv)
{
    board.set_occ(occ = 0);
    return 0;
}

static int cmd_press(int argc, char **argv)
{
    board.input(BOARD_INPUT_CONFIRM);
    return 0;
}

static int cmd_choose(int argc, char **argv)
{
    board.input(BOARD_INPUT_CHOOSE);
    return 0;
}

static int cmd_sound(int argc, char **argv)
{
    if (argc == 3 && !strcmp(argv[1], "volume")) {
        sound_set_volume(atoi(argv[2])); // until the backend sends its settings again
        return 0;
    }
    if (argc != 2) {
        return usage("sound <key> | sound volume <0-10>   (keys: docs/protocol/sounds.md)");
    }
    sound_play(argv[1]);
    return 0;
}

static int cmd_show(int argc, char **argv)
{
    board.show();
    return 0;
}

static int cmd_leds(int argc, char **argv)
{
    board.show_leds();
    return 0;
}

esp_err_t console_start(const console_callbacks_t *callbacks)
{
    static const esp_console_cmd_t commands[] = {
        {.command = "wifi", .help = "Stored Wi-Fi networks: wifi list | add <name> [password] | remove <name>", .func = cmd_wifi},
        {.command = "backend", .help = "Backend: backend <url> <board-id> <token>. Without arguments: show it", .func = cmd_backend},
        {.command = "restart", .help = "Restart the board", .func = cmd_restart},
        {.command = "show", .help = "Show pieces, lit squares and connection", .func = cmd_show},
        {.command = "leds", .help = "Show the colour of every LED right now, effects included", .func = cmd_leds},
        {.command = "sound", .help = "Try the speaker: sound win_easy | sound volume <0-10>", .func = cmd_sound},
        {.command = "setup", .help = "Put all pieces on the start position", .func = cmd_setup},
        {.command = "clear", .help = "Take all pieces off the board", .func = cmd_clear},
        {.command = "lift", .help = "Lift a piece: lift e2", .func = cmd_lift},
        {.command = "place", .help = "Put a piece down: place e4", .func = cmd_place},
        {.command = "move", .help = "Lift and place, captures included: move e2 e4", .func = cmd_move},
        {.command = "press", .help = "Press the white button (confirm)", .func = cmd_press},
        {.command = "choose", .help = "Press the black button (choose)", .func = cmd_choose},
    };
    board = *callbacks;

    esp_console_repl_t *repl;
    esp_console_repl_config_t repl_config = ESP_CONSOLE_REPL_CONFIG_DEFAULT();
    repl_config.prompt = "chess>";
    esp_console_dev_uart_config_t uart = ESP_CONSOLE_DEV_UART_CONFIG_DEFAULT();
    esp_err_t err = esp_console_new_repl_uart(&uart, &repl_config, &repl);
    for (int i = 0; err == ESP_OK && i < sizeof(commands) / sizeof(commands[0]); i++) {
        err = esp_console_cmd_register(&commands[i]);
    }
    return err == ESP_OK ? esp_console_start_repl(repl) : err;
}
