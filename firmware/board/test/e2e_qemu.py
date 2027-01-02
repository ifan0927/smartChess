#!/usr/bin/env python3
"""Runs the real board firmware in QEMU against the real Go backend.

A small proxy between them injects faults: lost answers, 5xx, an unreachable backend.
Needs ESP-IDF v5.5 with QEMU (idf_tools.py install qemu-riscv32) and Go. See README.md.

    idf.py -B build-qemu -DSDKCONFIG=build-qemu/sdkconfig \
        -DSDKCONFIG_DEFAULTS="sdkconfig.defaults;sdkconfig.qemu" -DIDF_TARGET=esp32c3 build
    test/e2e_qemu.py build-qemu
"""
import http.client
import http.server
import json
import os
import pathlib
import queue
import re
import shutil
import signal
import socket
import subprocess
import sys
import tempfile
import threading
import time
import urllib.request

BACKEND_DIR = pathlib.Path(os.environ.get("BACKEND_DIR", pathlib.Path(__file__).resolve().parents[3] / "backend"))
START = "0xffff00000000ffff"


def free_port():
    with socket.socket() as s:
        s.bind(("127.0.0.1", 0))
        return s.getsockname()[1]


class Proxy(http.server.ThreadingHTTPServer):
    """Forwards to the backend. `faults` are used up one per request; `down` drops them all."""

    daemon_threads = True

    def __init__(self, backend_port):
        super().__init__(("127.0.0.1", 0), ProxyHandler)
        self.backend_port, self.faults, self.down = backend_port, [], False
        self.requests = []  # (path, body, status, connection)
        threading.Thread(target=self.serve_forever, daemon=True).start()

    def reports(self):
        return [json.loads(b) for p, b, _, _ in self.requests if p == "/v1/report"]


class ProxyHandler(http.server.BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"
    timeout = 5  # closes idle connections, as servers do

    def do_POST(self):
        body = self.rfile.read(int(self.headers["Content-Length"]))
        proxy = self.server
        fault = "down" if proxy.down else proxy.faults.pop(0) if proxy.faults else None
        status, answer = 0, b""
        if fault in (None, "lost"):
            c = http.client.HTTPConnection("127.0.0.1", proxy.backend_port, timeout=10)
            headers = {k: self.headers[k] for k in ("Authorization", "X-Board-Id", "Content-Type")}
            c.request("POST", self.path, body, headers)
            r = c.getresponse()
            status, answer = r.status, r.read()
            c.close()
        elif isinstance(fault, tuple):
            status, answer = fault
        proxy.requests.append((self.path, body, status, self.client_address))
        if fault in ("down", "lost"):
            self.close_connection = True
            self.connection.shutdown(socket.SHUT_RDWR)
            return
        self.send_response(status)
        self.send_header("Content-Length", str(len(answer)))
        self.end_headers()
        self.wfile.write(answer)

    def log_message(self, *args):
        pass


class Board:
    """The firmware in QEMU, driven through its serial console."""

    def __init__(self, build, work):
        flash = bytearray(b"\xff" * (4 << 20))
        for offset, name in json.loads((build / "flasher_args.json").read_text())["flash_files"].items():
            data = (build / name).read_bytes()
            flash[int(offset, 0):int(offset, 0) + len(data)] = data
        (work / "flash.bin").write_bytes(flash)
        efuse = bytearray(1024)
        efuse[38] = 0x0C  # chip revision 0.3
        (work / "efuse.bin").write_bytes(efuse)
        self.process = subprocess.Popen(
            [os.environ.get("QEMU", "qemu-system-riscv32"), "-M", "esp32c3", "-display", "none",
             "-serial", "stdio", "-monitor", "none",
             "-drive", f"file={work}/flash.bin,if=mtd,format=raw",
             "-drive", f"file={work}/efuse.bin,if=none,format=raw,id=efuse",
             "-global", "driver=nvram.esp32c3.efuse,property=drive,value=efuse",
             "-global", "driver=timer.esp32c3.timg,property=wdt_disable,value=true",
             "-nic", "user,model=open_eth"],
            stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.STDOUT)
        self.lines, self.log, self.state, self.leds = queue.Queue(), [], None, {}
        threading.Thread(target=self._read, daemon=True).start()

    def _read(self):
        for raw in self.process.stdout:
            line = re.sub(r"\x1b\[[0-9;]*[A-Za-z]", "", raw.decode(errors="replace")).strip()
            self.log.append(line)
            self.lines.put(line)

    def send(self, command):
        self.process.stdin.write(command.encode() + b"\n")
        self.process.stdin.flush()

    def wait(self, pattern, timeout=15):
        """Reads on until a line matches. Keeps the last LED frame."""
        end = time.time() + timeout
        while True:
            try:
                line = self.lines.get(timeout=max(0.01, end - time.time()))
            except queue.Empty:
                raise AssertionError(f"timeout waiting for {pattern!r}") from None
            assert "Guru Meditation" not in line and "abort()" not in line, line
            m = re.search(r"state=(\S+).*leds=(\S*)", line)
            if m:
                self.state = m[1]
                self.leds = {x[:2]: x[2:] for x in m[2].split(",") if x}
            if re.search(pattern, line):
                return line

    def lights(self):
        """What the LEDs show at this moment, effects included: {square: RRGGBB}."""
        self.send("leds")
        rows = [self.wait(rf"^rank{rank}( \S{{6}}){{8}}$").split() for rank in range(8, 0, -1)]
        return {"abcdefgh"[i] + row[0][4:]: c for row in rows for i, c in enumerate(row[1:]) if c != "......"}

    def drain(self):
        while not self.lines.empty():
            self.wait("")


def step(text):
    print(f"[{time.time() - T0:5.1f}s] {text}", flush=True)


def play_opponent_move(board):
    """Moves the piece the backend shows: solid = from, blinking = to."""
    line = board.wait("state=await_opponent_sync", 20)
    assert "trail=" in line, line
    source = [sq for sq, c in board.leds.items() if not c.endswith("*")]
    target = [sq for sq, c in board.leds.items() if c.endswith("*")]
    assert len(source) == len(target) == 1, board.leds
    board.send(f"move {source[0]} {target[0]}")
    board.wait("state=await_player")


def test(board, proxy):
    step("first boot: set the backend over the console")
    board.wait("backend not set")
    board.wait("network up")
    assert len(board.lights()) > 5  # the sunrise
    board.send(f"backend http://10.0.2.2:{proxy.server_port} nephew-01 dev")
    board.wait("not saved")  # no plain http for a real board
    board.send(f"backend http://10.0.2.2:{proxy.server_port} sim-qemu dev")
    board.wait("saved")
    board.send("restart")
    board.wait("network up")
    board.wait("state=setup")
    hello = json.loads(proxy.requests[0][1])
    assert hello["reason"] == "boot" and hello["fw"] == "0.4.0" and hello["occ"] == "0x" + "0" * 16, hello

    step("set up, choose the side with the black button, start, first move")
    board.send("setup")
    board.wait("state=choose_side.*anim=ready")
    assert board.leds.get("a1") == "#FFFFFF" and "a8" not in board.leds, board.leds
    board.send("choose")
    board.wait("state=choose_side")
    assert board.leds.get("a8") == "#FFFFFF" and "a1" not in board.leds, board.leds
    assert proxy.reports()[-1]["input"] == {"src": "choose", "event": "press"}
    board.send("choose")
    board.wait("state=choose_side")
    assert "a1" in board.leds, board.leds
    board.send("press")
    board.wait("state=await_player.*anim=start")
    board.wait("sound=game_start_easy")
    assert board.leds["e2"] == "#FFBE00+", board.leds
    board.send("lift e2")
    board.wait("local=e2#664C00")  # before the backend has answered
    board.wait("state=await_player")
    assert board.leds.get("e4") == "#00FF00" and "e2" not in board.leds, board.leds
    board.send("place e4")
    board.wait("state=await_player")
    assert board.leds == {"e4": "#FFFFFF~"}, board.leds
    time.sleep(1.5)  # the cross of light is over
    lit = board.lights()
    assert set(lit) == {"e4"} and len(set(re.findall("..", lit["e4"]))) == 1, lit
    board.send("press")
    play_opponent_move(board)

    step("answer lost: the same request is repeated, the move counts once")
    board.send("move d2 d3")
    time.sleep(1)
    proxy.faults = ["lost", "lost", (500, b"{}")]
    before = len(proxy.requests)
    board.send("press")
    board.wait("connection=connecting")
    play_opponent_move(board)
    bodies = [b for _, b, _, _ in proxy.requests[before:before + 4]]
    assert len(set(bodies)) == 1, bodies
    assert b'"press"' in bodies[0]

    step("idle connection closed by the server: no visible retry")
    board.drain()
    seen = len(board.log)
    time.sleep(6)
    board.send("move a2 a3")
    board.wait("state=await_player")
    time.sleep(0.5)
    board.drain()
    assert not any("connection=connecting" in x for x in board.log[seen:]), board.log[seen:]

    step("409 need_hello: resync, events are sent again")
    before = len(proxy.requests)
    proxy.faults = [(409, b'{"error":{"code":"need_hello","message":"injected"}}')]
    board.send("press")
    time.sleep(2)  # the same screen again is not printed
    paths = [p for p, _, _, _ in proxy.requests[before:before + 3]]
    assert paths[:2] == ["/v1/report", "/v1/hello"], paths
    time.sleep(0.5)
    board.drain()
    board.send("press")  # the injected 409 swallowed the first one
    play_opponent_move(board)

    step("backend gone for more than 30 s: offline, then back by itself (about 45 s)")
    proxy.down = True
    board.send("move h2 h3")
    board.wait("connection=connecting")
    started = time.time()
    board.wait("sound=offline_mode", 50)
    assert time.time() - started > 25
    board.wait("connection=offline")
    assert {"c8", "d8", "b7", "d2", "e3"} <= set(board.lights()), "the Wi-Fi sign"
    proxy.down = False
    board.wait("sound=online", 25)
    board.wait("connection=online")
    time.sleep(1)
    board.drain()
    last = proxy.reports()[-1]
    assert [(e["sq"], e["op"]) for e in last["events"]] == [("h2", "lift"), ("h3", "place")], last
    board.send("press")
    play_opponent_move(board)
    board.send("show")
    fen = board.wait("game=")
    assert re.search(r"fen=\S+ w \S+ \S+ \d+ 5$", fen), fen  # 4 moves each, none lost or doubled

    step("restart during a game: a new game")
    board.send("restart")
    board.wait("network up")
    board.wait("state=setup")
    assert proxy.requests[-1][0] == "/v1/hello"

    step("free play: lights and sounds of the board itself, also after a restart without a backend")
    card = urllib.request.Request(f"http://127.0.0.1:{proxy.backend_port}/c/dev.two.sim-qemu", data=b"", method="POST")
    assert urllib.request.urlopen(card, timeout=10).status == 200
    board.send("place e5")
    board.wait("state=free_play")
    board.send("setup")
    board.wait("sound=game_start_family")
    assert all(c[:2] == c[4:] == "00" for c in board.lights().values()), "green"
    board.send("move e2 e7")  # a capture
    board.wait("sound=player_captures_family")
    board.send("press")
    board.wait("sound=win_family")
    time.sleep(0.5)
    proxy.down = True
    board.send("restart")
    board.wait("network up")
    board.send("press")
    board.wait("sound=win_family")
    time.sleep(3.8)
    lit = board.lights()
    assert len(lit) == 26 and set(lit.values()) == {"FFBE00"}, lit  # the smile


def main():
    build = pathlib.Path(sys.argv[1]).resolve()
    work = pathlib.Path(tempfile.mkdtemp())
    port = free_port()
    subprocess.run(["go", "build", "-o", work / "server", "./cmd/server"], cwd=BACKEND_DIR, check=True)
    backend = subprocess.Popen([work / "server", "-dev", "-addr", f"127.0.0.1:{port}", "-data", "memory", "-engine", "builtin"],
                               cwd=BACKEND_DIR, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    proxy = Proxy(port)
    board = Board(build, work)
    try:
        test(board, proxy)
        step("all checks passed")
    except AssertionError:
        print("--- board log ---", *board.log[-60:], "--- requests ---", *proxy.requests[-8:], sep="\n")
        raise
    finally:
        board.process.send_signal(signal.SIGKILL)
        backend.terminate()
        shutil.rmtree(work, ignore_errors=True)


if __name__ == "__main__":
    T0 = time.time()
    main()
