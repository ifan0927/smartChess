#!/bin/sh
# Host tests for the protocol logic. Needs a C compiler and the cJSON source from ESP-IDF:
# load ESP-IDF first (it sets IDF_PATH), or run this inside the espressif/idf Docker image.
set -e
cd "$(dirname "$0")"
json=${CJSON_DIR:-${IDF_PATH:?load ESP-IDF first, or set CJSON_DIR}/components/json/cJSON}
out=$(mktemp -d)
trap 'rm -rf "$out"' EXIT
${CC:-cc} -std=gnu11 -Wall -Wextra -Werror -g -fsanitize=address,undefined -fno-sanitize-recover \
    -I../include -I"$json" test_board_link.c ../board_link.c ../button.c "$json/cJSON.c" -lm -o "$out/test"
"$out/test" ../../../../docs/protocol/examples
