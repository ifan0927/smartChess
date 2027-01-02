#!/bin/sh
# Compares the C lights with the simulator's and tests the rules around them. Needs a C compiler,
# Node.js and the cJSON source from ESP-IDF (load ESP-IDF first, or set CJSON_DIR).
set -e
cd "$(dirname "$0")"
json=${CJSON_DIR:-${IDF_PATH:?load ESP-IDF first, or set CJSON_DIR}/components/json/cJSON}
out=$(mktemp -d)
trap 'rm -rf "$out"' EXIT
node reference.mjs > "$out/reference.txt"
${CC:-cc} -std=gnu11 -Wall -Wextra -Werror -Wdouble-promotion -g -fsanitize=address,undefined -fno-sanitize-recover \
    -I../include -I../../board_link/include -I../../sensor_strip/include \
    test_lights.c ../effects.c ../lights.c ../../sensor_strip/strip_logic.c -x c ../../board_link/board_link.c \
    -I"$json" "$json/cJSON.c" -lm -Wno-double-promotion -o "$out/test"
"$out/test" "$out/reference.txt"
