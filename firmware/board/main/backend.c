#include "backend.h"

#include <stdio.h>
#include <string.h>

#include "esp_check.h"
#include "esp_crt_bundle.h"
#include "esp_http_client.h"
#include "esp_timer.h"
#include "freertos/FreeRTOS.h"
#include "freertos/queue.h"
#include "freertos/task.h"
#include "net.h"

static const char *TAG = "backend";
static backend_config_t config;
static backend_done_t done_callback;
static esp_http_client_handle_t client;
static QueueHandle_t requests;
static bool connected;          // the last answer left the connection open
static char response[8192];

static int64_t now_ms(void) { return esp_timer_get_time() / 1000; }

// Gives the next network operation what is left of the time budget.
static bool set_timeout(int64_t deadline)
{
    int64_t left = deadline - now_ms();
    return left > 0 && esp_http_client_set_timeout_ms(client, left) == ESP_OK;
}

// One attempt. Returns the HTTP status, or 0 if there was no complete answer.
static int attempt(const board_request_t *req, int64_t deadline, size_t *len)
{
    *len = 0;
    if (!set_timeout(deadline) || esp_http_client_open(client, req->len) != ESP_OK) {
        return 0;
    }
    for (size_t sent = 0; sent < req->len;) {
        int n = set_timeout(deadline) ? esp_http_client_write(client, req->body + sent, req->len - sent) : -1;
        if (n <= 0) {
            return 0;
        }
        sent += n;
    }
    if (!set_timeout(deadline) || esp_http_client_fetch_headers(client) < 0) {
        return 0;
    }
    for (;;) {
        if (*len == sizeof(response)) {
            ESP_LOGE(TAG, "answer larger than %u bytes", (unsigned)sizeof(response) - 1);
            return 0;
        }
        int n = set_timeout(deadline) ? esp_http_client_read(client, response + *len, sizeof(response) - *len) : -1;
        if (n < 0) {
            return 0;
        }
        if (n == 0) {
            break;
        }
        *len += n;
    }
    // The body may also have ended early because the connection was cut.
    if (!esp_http_client_is_complete_data_received(client)) {
        return 0;
    }
    return esp_http_client_get_status_code(client);
}

static int exchange(const board_request_t *req, size_t *len)
{
    *len = 0;
    if (!net_is_up()) {
        connected = false;
        return 0;
    }
    char url[sizeof(config.url) + 32];
    snprintf(url, sizeof(url), "%s%s", config.url, req->path);
    esp_http_client_set_url(client, url);

    int64_t start = now_ms(), deadline = start + BOARD_LINK_TIMEOUT_MS;
    bool reused = connected;
    int status = attempt(req, deadline, len);
    if (!status && reused && now_ms() < deadline) {
        // The server closes idle connections, which only shows when the next request fails.
        // Repeating it is safe: the backend recognises the seq.
        esp_http_client_close(client);
        status = attempt(req, deadline, len);
    }
    connected = status != 0;
    if (!connected) {
        esp_http_client_close(client);
    }
    ESP_LOGI(TAG, "%s -> %d (%d ms)", req->path, status, (int)(now_ms() - start));
    if (status && status != 200) {
        ESP_LOGW(TAG, "%.*s", (int)(*len < 200 ? *len : 200), response);
    }
    return status;
}

static void backend_task(void *arg)
{
    board_request_t req;
    for (;;) {
        xQueueReceive(requests, &req, portMAX_DELAY);
        size_t len;
        int status = exchange(&req, &len);
        done_callback(status, response, len);
    }
}

esp_err_t backend_start(const backend_config_t *c, backend_done_t done)
{
    config = *c;
    done_callback = done;
    esp_http_client_config_t http = {
        .url = config.url,
        .method = HTTP_METHOD_POST,
        .crt_bundle_attach = esp_crt_bundle_attach,
        .keep_alive_enable = true,
        .disable_auto_redirect = true, // never carry the token to another host
        .buffer_size_tx = 1024,
    };
    client = esp_http_client_init(&http);
    requests = xQueueCreate(1, sizeof(board_request_t));
    ESP_RETURN_ON_FALSE(client && requests, ESP_ERR_NO_MEM, TAG, "init");
    char bearer[sizeof(config.token) + 8];
    snprintf(bearer, sizeof(bearer), "Bearer %s", config.token);
    ESP_RETURN_ON_ERROR(esp_http_client_set_header(client, "Authorization", bearer), TAG, "header");
    ESP_RETURN_ON_ERROR(esp_http_client_set_header(client, "X-Board-Id", config.board_id), TAG, "header");
    ESP_RETURN_ON_ERROR(esp_http_client_set_header(client, "Content-Type", "application/json"), TAG, "header");
    return xTaskCreate(backend_task, "backend", 8192, NULL, 4, NULL) == pdPASS ? ESP_OK : ESP_ERR_NO_MEM;
}

void backend_send(const board_request_t *request)
{
    xQueueSend(requests, request, portMAX_DELAY);
}
