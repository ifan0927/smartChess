#!/usr/bin/env python3
"""Packs the WAV files of one set into the image of the flash partition "sounds".

usage: pack.py <folder> <output file> [size of the partition]
Format: see firmware/components/sound/include/sound_mix.h
"""
import pathlib
import struct
import sys
import wave

folder, out = pathlib.Path(sys.argv[1]), pathlib.Path(sys.argv[2])
limit = int(sys.argv[3], 0) if len(sys.argv) > 3 else None

files = sorted(folder.glob("*.wav"))
if not files:
    sys.exit(f"no WAV files in {folder}")
offset = 8 + 40 * len(files)
entries, data = b"", b""
for f in files:
    with wave.open(str(f)) as w:
        if (w.getnchannels(), w.getsampwidth(), w.getframerate()) != (1, 2, 16000):
            sys.exit(f"{f}: has to be 16 kHz, mono, 16-bit")
        pcm = w.readframes(w.getnframes())
    if len(f.stem) > 31:
        sys.exit(f"{f}: the key is longer than 31 characters")
    entries += struct.pack("<32sII", f.stem.encode(), offset + len(data), len(pcm) // 2)
    data += pcm
image = b"SND1" + struct.pack("<I", len(files)) + entries + data
if limit and len(image) > limit:
    sys.exit(f"{len(image)} bytes do not fit into the partition of {limit}")
out.write_bytes(image)
