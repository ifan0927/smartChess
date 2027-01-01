#!/usr/bin/env python3
"""Makes the WAV files of the board's sounds from recorded instruments (VCSL, CC0 1.0).

usage: make_sounds.py <checkout of https://github.com/sgossner/VCSL> [output dir]
Needs ffmpeg and numpy. One melody per meaning, one instrument per opponent.
"""
import glob
import os
import re
import subprocess
import sys
import wave

import numpy as np

SR = 44100
SRC = sys.argv[1]
OUT = sys.argv[2] if len(sys.argv) > 2 else os.path.dirname(os.path.abspath(__file__))
S, E = 'Idiophones/Struck Idiophones/', 'Aerophones/Edge-blown Aerophones/'
NAMES = {'C': 0, 'C#': 1, 'D': 2, 'D#': 3, 'E': 4, 'F': 5, 'F#': 6, 'G': 7, 'G#': 8, 'A': 9, 'A#': 10, 'B': 11}


def load(path):
    raw = subprocess.run(['ffmpeg', '-v', 'error', '-i', path, '-ac', '1', '-ar', str(SR), '-f', 'f32le', '-'], capture_output=True, check=True).stdout
    x = np.frombuffer(raw, np.float32).astype(float)
    x = x[max(0, int(np.argmax(np.abs(x) > 0.04 * np.abs(x).max())) - 60):][:SR * 4]
    return x / np.abs(x).max()


def pitch(x, label):
    """Measured pitch as a MIDI number: the label's note in the octave that fits best, plus its tuning."""
    w = x[int(.03 * SR):int(.53 * SR)]
    f = np.abs(np.fft.rfft(w * np.hanning(len(w)), 1 << 18))
    hz = np.fft.rfftfreq(1 << 18, 1 / SR)
    best = None
    for m in (label, label + 12, label + 24):
        c = 440 * 2 ** ((m - 69) / 12)
        b = (hz > c * 2 ** (-.9 / 12)) & (hz < c * 2 ** (.9 / 12))
        i = np.argmax(f * b)
        if best is None or f[i] > 3 * best[0]:
            best = (f[i], 69 + 12 * np.log2(hz[i] / 440))
    return best[1]


class Instrument:
    def __init__(self, pattern, blown=False, gain=1.0):
        self.notes, self.blown, self.gain = {}, blown, gain
        for p in sorted(glob.glob(os.path.join(SRC, pattern))):
            n = re.search(r'_([A-G]#?)(\d)(?=[_.])', os.path.basename(p))
            x = load(p)
            self.notes[pitch(x, NAMES[n[1]] + 12 * (int(n[2]) + 1))] = x
        assert self.notes, pattern

    def play(self, m, dur):
        root = min(self.notes, key=lambda r: abs(r - m) + (1.5 if r < m - 5 else 0))
        x = self.notes[root]
        y = np.interp(np.arange(0, min(len(x) - 1, dur * SR * 2 ** ((m - root) / 12)), 2 ** ((m - root) / 12)), np.arange(len(x)), x)
        fade = min(len(y), int(SR * (.05 if self.blown else min(.25, dur * .5))))
        y[-fade:] *= np.cos(np.linspace(0, np.pi / 2, fade)) ** 2
        rms = np.sqrt(np.mean(y[:int(.15 * SR)] ** 2))
        return y * self.gain * .22 / rms


def hit(name):
    return load(glob.glob(os.path.join(SRC, name))[0])


marimba = Instrument(S + 'Marimba/*_med_01.wav')
vibes = Instrument(S + 'Vibraphone/Soft Mallets/*_v2_*.wav', gain=.9)
chimes = Instrument(S + 'Hand Chimes/*.wav', gain=.9)
glock = Instrument(S + 'Glockenspiel/*.wav', gain=.6)
ocarina = Instrument(E + 'Ocarina, Typical/Sustains/Sus/*.wav', blown=True, gain=.75)
CLICK, SHAKE, ROLL, TREE = (hit(S + n) for n in ('Woodblock/wood_click_mp.wav', 'Shaker, Small/Mid_Shaker_Slap_rr1.wav', 'Shaker, Small/Mid_Shaker_Roll_Fast_rr1.wav', 'Bell Tree/Stroke/*.wav'))
DRUM = [hit(S + f'Slit Drum/LogDrum{n}_MedM_v2_rr1_Sum.wav') for n in ('Hi', 'Lo')]

SYSTEM = vibes  # plays everything that is not about the opponent
# who: instrument, base note, seconds per beat, note length
WHO = {
    'beginner': (glock, 79, .11, .8),
    'easy': (marimba, 70, .2, .7),
    'strong': (ocarina, 71, .25, .22),
    'family': (chimes, 72, .14, 1.2),
}
PITCH = {'low': 0, 'mid': 5}  # semitones above the notes in this file


class Mix:
    def __init__(self, who, up):
        self.ins, self.base, self.beat, self.dur = WHO[who]
        self.up, self.ev = up, []

    def raw(self, t, x, vol, dur=1.5):
        x = x[:int(dur * SR)].copy(); n = min(len(x), int(.2 * SR)); x[-n:] *= np.linspace(1, 0, n)
        self.ev.append((t, x * vol))

    def n(self, t, m, vol=.6, dur=1.0): self.ev.append((t, SYSTEM.play(m + self.up, dur) * vol))

    def tune(self, ms, t, step, vol=.6, dur=1.0):
        for i, m in enumerate(ms): self.n(t + i * step, m, vol, dur)

    def say(self, steps, t=0, vol=.8):
        for i, s in enumerate(steps): self.ev.append((t + i * self.beat, self.ins.play(self.base + self.up + s, self.dur) * vol))

    def out(self):
        y = np.zeros(int((max(t + len(x) / SR for t, x in self.ev) + .35) * SR))
        for t, x in self.ev: i = int(t * SR); y[i:i + len(x)] += x
        r = np.random.default_rng(1).standard_normal(int(.3 * SR)) * np.exp(-np.arange(int(.3 * SR)) / (.07 * SR))  # a small room
        r = np.convolve(r, np.ones(6) / 6, 'same'); r /= np.sqrt(np.sum(r ** 2))
        L = len(y) + len(r)
        y = y + .13 * np.fft.irfft(np.fft.rfft(y, L) * np.fft.rfft(r, L), L)[:len(y)]
        y = np.tanh(y * 1.5)
        end = np.nonzero(np.abs(y) > .004)[0][-1]; y = y[:end + 1]; f = min(len(y), int(.03 * SR)); y[-f:] *= np.linspace(1, 0, f)
        return y


def check(m, t0=0):
    m.say([11, 12, 11, 12], t0)
    for i, t in enumerate((.9, 1.15, 1.75, 2.0)): m.raw(t0 + max(t, m.beat * 4 + t - .9), DRUM[i % 2], .55 if i % 2 else .75, .5)


def illegal(m):
    m.n(0, 74, .6, .3); m.n(.2, 69, .7, .6)


def f_take(m): m.say([12, 7, 0]); m.raw(m.beat * 2, CLICK, .3, .3)
def f_your(m): m.raw(.02, SHAKE, .35, .4); [m.n(.02, x, .55, 1) for x in (60, 67, 72)]; m.say([7, 3], .42, .6)
def f_promote(m): m.tune(SCALE, 0, .08, .4, .6); m.raw(.25, TREE, .22, 2); [m.n(.75, x, .5, 1.4) for x in (67, 72, 79)]
def f_start(m): m.tune([60, 64, 67], 0, .22, .6); [m.n(.7, x, .5, 1.2) for x in (60, 67, 72)]; m.say([0, 4, 7, 12], 1.3)
def f_win(m):
    for i, t in enumerate((0, 1.05, 2.1)):
        m.raw(t, ROLL, .12, .36); m.raw(t + .35, SHAKE, .3, .4); [m.n(t + .35, 60 + 2 * i + s, .5, .9) for s in (0, 4, 7, 12)]
    m.raw(3.2, TREE, .25, 2.2); m.tune([67, 67, 72], 3.3, .16, .6, .6); [m.n(3.78, x, .5, 1.5) for x in (64, 72, 76)]; m.say([0, 4, 7, 12], 4.4)
def f_lose(m): b = m.beat * 3 + .35; m.say([0, 4, 7]); m.tune([76, 74, 72, 67], b, .28, .5); [m.n(b + 1.2, x, .5, 1.6) for x in (60, 64, 72)]


SCALE = [60, 62, 64, 67, 69, 72, 74, 76]
# Keys as in docs/protocol/sounds.md.
COMMON = {
    'boot': lambda m: (m.tune([55, 60, 64, 67], 0, .5, .5, 2), m.n(2, 72, .6, 2), m.raw(1.9, TREE, .12, 2)),
    'lift': lambda m: m.n(0, 79, .3, .25),
    'place': lambda m: (m.raw(0, CLICK, .22, .2), m.n(0, 72, .6, .7)),
    'press': lambda m: m.tune([72, 79], 0, .08, .5, .7),
    'offline_mode': lambda m: (m.tune([74, 67], 0, .35, .5), m.tune([74, 67], 1.5, .35, .3)),
    'online': lambda m: m.tune([67, 72, 76], 0, .16, .6),
    'need_adult': lambda m: (m.tune([72] * 3, 0, .18, .6, .4), m.tune([72] * 3, 1.1, .18, .6, .4)),
    'choose_side': lambda m: (m.tune([67, 74], 0, .22), m.tune([67, 74], 1.1, .22)),
    'illegal_move': illegal,
    'out_of_sync': lambda m: (m.tune([76, 72, 67], 0, .09, .5, .3), m.tune([67, 74], .55, .22)),
    'promote_queen': f_promote,
    'draw': lambda m: [m.n(t, x, .5, 1.3) for t in (0, .55) for x in (60, 64, 67)],
    **{f'setup_{i + 1}': lambda m, x=x: m.n(0, x, .6, .7) for i, x in enumerate(SCALE)},
}
BOTH = {
    'opponent': lambda m: m.say([0, 4, 7, 12]),
    'game_start': f_start,
    'your_turn': lambda m: m.say([7, 12]),
    'player_captures': f_your,
    'check': check,
    'win': f_win,
}
COMPUTER = {
    'opponent_moved': lambda m: m.say([0, 4, 7]),
    'opponent_captures': f_take,
    'player_checks': lambda m: (m.tune([67, 74], 0, .1, .5), m.say([12, 5], .45)),
    'lose': f_lose,
}


def write_wav(path, y):
    """16 kHz mono 16-bit, what the board and the simulator play."""
    pcm = subprocess.run(['ffmpeg', '-v', 'error', '-f', 'f32le', '-ar', str(SR), '-ac', '1', '-i', '-', '-ar', '16000', '-f', 's16le', '-'],
                         input=y.astype(np.float32).tobytes(), capture_output=True, check=True).stdout
    with wave.open(path, 'wb') as w:
        w.setnchannels(1), w.setsampwidth(2), w.setframerate(16000), w.writeframes(pcm)


if __name__ == '__main__':
    clips = [(k, f, 'family') for k, f in COMMON.items()]
    clips += [(f'{k}_{who}', f, who) for who in WHO for k, f in (BOTH if who == 'family' else {**BOTH, **COMPUTER}).items()]
    for name, up in PITCH.items():
        os.makedirs(f'{OUT}/{name}', exist_ok=True)
        for key, f, who in clips:
            m = Mix(who, up)
            f(m)
            write_wav(f'{OUT}/{name}/{key}.wav', m.out())
