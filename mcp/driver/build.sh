#!/bin/sh
# Builds the MIDI port with MinGW-w64 and puts it where the Go program embeds it.
set -e
cd "$(dirname "$0")"
out=../internal/setup/assets/driver/upstroke_midi.dll
x86_64-w64-mingw32-windres upstroke_midi.rc -O coff -o upstroke_midi.res
x86_64-w64-mingw32-gcc -Os -s -Wall -Wextra -Werror -shared -nostartfiles -Wl,--entry=DllMain \
  -Wl,--no-insert-timestamp -Wl,--dynamicbase -Wl,--high-entropy-va -Wl,--nxcompat \
  -o "$out" upstroke_midi.c upstroke_midi.def upstroke_midi.res -lwinmm -ladvapi32 -lkernel32
chmod 644 "$out"
rm -f upstroke_midi.res
