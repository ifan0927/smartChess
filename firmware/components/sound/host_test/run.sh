#!/bin/sh
# Host tests for the mixer, with the real sound files. Needs a C compiler and Python 3.
set -e
cd "$(dirname "$0")"
out=$(mktemp -d)
trap 'rm -rf "$out"' EXIT
${CC:-cc} -std=gnu11 -Wall -Wextra -Werror -g -fsanitize=address,undefined -fno-sanitize-recover \
    -I../include test_sound_mix.c ../sound_mix.c -o "$out/test"
for set in low mid; do
    python3 ../../../board/sounds/pack.py "../../../board/sounds/$set" "$out/$set.bin"
    "$out/test" "$out/$set.bin"
done
