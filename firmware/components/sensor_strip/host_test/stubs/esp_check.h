#pragma once
#include "esp_err.h"
#define ESP_RETURN_ON_ERROR(x, tag, ...) do { (void)(tag); esp_err_t e_ = (x); if (e_ != ESP_OK) return e_; } while (0)
#define ESP_RETURN_ON_FALSE(x, err, tag, ...) do { (void)(tag); if (!(x)) return (err); } while (0)
#define ESP_GOTO_ON_ERROR(x, label, tag, ...) do { (void)(tag); ret = (x); if (ret != ESP_OK) goto label; } while (0)
