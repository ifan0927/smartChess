#include "button.h"

button_event_t button_update(button_t *b, bool pressed, int64_t now)
{
    if (pressed != b->raw) {
        b->raw = pressed;
        b->raw_since = now;
    }
    if (b->raw != b->down && now - b->raw_since >= BUTTON_DEBOUNCE_MS) {
        b->down = b->raw;
        if (b->down) {
            b->down_since = b->raw_since;
            b->long_sent = false;
        } else if (!b->long_sent) {
            return BUTTON_PRESS;
        }
    }
    if (b->down && b->raw && !b->long_sent && now - b->down_since >= BUTTON_LONG_MS) {
        b->long_sent = true;
        return BUTTON_LONG;
    }
    return BUTTON_NONE;
}
