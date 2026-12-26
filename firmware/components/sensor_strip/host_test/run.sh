#!/bin/sh
# Host tests for the strip driver. Needs only a C compiler, not ESP-IDF.
set -e
cd "$(dirname "$0")"
out=$(mktemp -d)
trap 'rm -rf "$out"' EXIT
${CC:-cc} -std=gnu11 -Wall -Wextra -Werror -g -fsanitize=address,undefined -fno-sanitize-recover \
    -Istubs -I../include test_sensor_strip.c ../sensor_strip.c ../strip_logic.c -o "$out/test"
ASAN_OPTIONS=detect_leaks=0 "$out/test"
