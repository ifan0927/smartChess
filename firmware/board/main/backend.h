// Sends one request at a time to the backend from its own task.
#pragma once

#include <stddef.h>

#include "app_config.h"
#include "board_link.h"
#include "esp_err.h"

// status as for board_link_result(). body stays valid until the next backend_send().
// Called from the backend task.
typedef void (*backend_done_t)(int status, const char *body, size_t len);

esp_err_t backend_start(const backend_config_t *config, backend_done_t done);

// request->body must stay valid until `done` is called.
void backend_send(const board_request_t *request);
