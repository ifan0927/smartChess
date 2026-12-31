"""Generate main-board.kicad_sch from design.py (net-label style schematic)."""
import re
import sys
import uuid

import design as d

SYMDIR = "/usr/share/kicad/symbols"
NS = uuid.UUID("0c0f7a52-3f0e-4c62-8f3b-7d1f2a9b6e44")
G = 1.27


def uid(*a):
    return str(uuid.uuid5(NS, "/".join(map(str, a))))


def block(text, start):
    depth, quoted, i = 0, False, start
    while True:
        ch = text[i]
        if ch == '"' and text[i - 1] != "\\":
            quoted = not quoted
        if not quoted:
            depth += (ch == "(") - (ch == ")")
            if depth == 0:
                return text[start:i + 1]
        i += 1


def lib_symbol(lib_id):
    """Return the symbol body from the KiCad library, flattening 'extends'."""
    lib, name = lib_id.split(":")
    text = open(f"{SYMDIR}/{lib}.kicad_sym").read()
    body = block(text, text.index(f'(symbol "{name}"'))
    ext = re.search(r'\(extends "([^"]+)"\)', body)
    if ext:
        parent = ext.group(1)
        pbody = block(text, text.index(f'(symbol "{parent}"'))
        for m in re.finditer(r'\(property "([^"]+)"', body):
            prop = block(body, m.start())
            pm = re.search(r'\(property "%s"' % re.escape(m.group(1)), pbody)
            if pm:
                old = block(pbody, pm.start())
                pbody = pbody.replace(old, prop)
        body = pbody.replace(f'"{parent}_', f'"{name}_').replace(
            f'(symbol "{parent}"', f'(symbol "{name}"')
    return body.replace(f'(symbol "{name}"', f'(symbol "{lib_id}"', 1)


def pins(body):
    r = {}
    for m in re.finditer(r"\(pin (\w+) \w+", body):
        b = block(body, m.start())
        x, y, a = map(float, re.search(r"\(at ([-\d.]+) ([-\d.]+) (\d+)\)", b).groups())
        r[re.search(r'\(number "([^"]+)"', b).group(1)] = (x, y, int(a), m.group(1))
    return r


items, libs, done = [], {}, {}
ROOT = uid("root")


def prop(name, val, x, y, hide=False, size=1.27):
    h = " (hide yes)" if hide else ""
    return (f'(property "{name}" "{val}" (at {x:.2f} {y:.2f} 0) '
            f"(effects (font (size {size} {size})) (justify left){h}))")


def symbol(ref, lib_id, value, x, y, fp="", lcsc=None, fit=True, bom=True, off=(0, 0)):
    if lib_id not in libs:
        libs[lib_id] = lib_symbol(lib_id)
    ps = pins(libs[lib_id])
    yn = lambda b: "yes" if b else "no"
    power = lib_id.startswith("power:")
    s = [f'(symbol (lib_id "{lib_id}") (at {x:.2f} {y:.2f} 0) (unit 1) (exclude_from_sim no)'
         f' (in_bom {yn(bom)}) (on_board yes) (dnp {yn(not fit)}) (uuid "{uid(ref)}")',
         prop("Reference", ref, x + off[0], y + off[1], hide=power),
         prop("Value", value, x + off[0], y + off[1] + 2.0),
         prop("Footprint", fp, x, y, True), prop("Datasheet", "~", x, y, True)]
    if lcsc:
        s.append(prop("LCSC", lcsc[0], x, y, True))
        s.append(prop("MPN", lcsc[1], x, y, True))
    s += [f'(pin "{n}" (uuid "{uid(ref, n)}"))' for n in ps]
    s.append(f'(instances (project "main-board" (path "/{ROOT}" (reference "{ref}") (unit 1)))))')
    items.append("\n".join(s))
    return {n: (x + px, y - py, a, t) for n, (px, py, a, t) in ps.items()}


def label(net, x, y, a, text_only=False):
    """Short wire plus a label, pointing away from the symbol."""
    dx, dy = {0: (-1, 0), 180: (1, 0), 270: (0, -1), 90: (0, 1)}[a]
    x2, y2 = x + dx * 2.54, y + dy * 2.54
    items.append(f"(wire (pts (xy {x:.2f} {y:.2f}) (xy {x2:.2f} {y2:.2f})) "
                 f'(stroke (width 0) (type default)) (uuid "{uid("w", x, y)}"))')
    if net in ("GND", "+5V", "+3V3") and not text_only:
        n = done["pwr"] = done.get("pwr", 0) + 1
        lib = f"power:{net}"
        symbol(f"#PWR{n:03d}", lib, net, x2, y2, off=(-1.8, 2.6 if net == "GND" else -6.0))
        return
    rot, just = {0: (180, "right"), 180: (0, "left"), 270: (90, "left"), 90: (270, "right")}[a]
    items.append(f'(global_label "{net}" (shape bidirectional) (at {x2:.2f} {y2:.2f} {rot}) '
                 f"(effects (font (size 1.27 1.27)) (justify {just})) "
                 f'(uuid "{uid("l", x, y)}"))')


def nc(x, y):
    items.append(f'(no_connect (at {x:.2f} {y:.2f}) (uuid "{uid("nc", x, y)}"))')


def note(s, x, y, size=2.0):
    items.append(f'(text "{s}" (exclude_from_sim no) (at {x:.2f} {y:.2f} 0) '
                 f"(effects (font (size {size} {size})) (justify left bottom)) "
                 f'(uuid "{uid("t", x, y)}"))')


def place(p, gx, gy, off=(3.0, -1.0)):
    lib = p.sym
    pos = symbol(p.ref, lib, p.value, gx * G, gy * G, p.fp, d.LCSC.get(p.value),
                 bom=p.fit, off=off)
    for n, (x, y, a, t) in pos.items():
        if n in p.nets:
            label(p.nets[n], x, y, a, text_only=p.kind in ("XH", "SOCK"))
        else:
            nc(x, y)


P = {p.ref: p for p in d.parts()}

note("Power input: USB-C 5 V 3 A (5.1k on CC1/CC2 asks the charger for 5 V)", 15, 14)
place(P["J1"], 28, 36, (-8, -24))
place(P["R1"], 52, 40)
place(P["R2"], 62, 40)
place(P["D1"], 74, 30, (-3, -6))
place(P["C1"], 88, 30)
place(P["C2"], 100, 30)
note("Ideal diode: 5 V to the dev board, never back", 150, 14)
place(P["U1"], 128, 30, (-4, -10))
place(P["C3"], 146, 30)
note("3.3 V for the sensor strips, power LED", 215, 20)
place(P["C4"], 172, 30)
place(P["U2"], 190, 28, (-4, -7))
place(P["C5"], 208, 30)
place(P["R3"], 222, 28)
place(P["D2"], 236, 30, (-3, -6))

note("Dev board, lower row. Pin 1 = antenna end", 15, 100)
place(P["J3"], 34, 110, (-2, -31))
for i, n in enumerate(d.LOWER):
    note(n, 34 * G + 5, (110 - 20 + 2 * i) * G + 0.8, 1.27)
note("Dev board, upper row", 115, 100)
place(P["J4"], 100, 110, (-2, -31))
for i, n in enumerate(d.UPPER):
    note(n, 100 * G + 5, (110 - 20 + 2 * i) * G + 0.8, 1.27)

note("To sensor strip 1 (IN), pin 1 to pin 1. I2C pull-ups are on the strips.", 180, 95)
place(P["J2"], 164, 100, (3, -10.5))
place(P["R4"], 190, 98)
note("Two push buttons to GND, pull-ups inside the ESP32", 290, 103)
place(P["R5"], 244, 94)
place(P["J6"], 268, 94, (3, -4))
place(P["R7"], 244, 116)
place(P["J7"], 268, 116, (3, -4))
note("Sound, optional. Gain pin open = 9 dB, AMP_EN low = off", 170, 160)
place(P["U3"], 160, 150, (3, -17))
place(P["R6"], 128, 146)
place(P["C6"], 188, 146)
place(P["C7"], 200, 146)
place(P["J5"], 226, 146, (3, -4))
note("Mounting holes M3, power flags", 15, 190)
for i in range(1, 5):
    place(P[f"H{i}"], 6 + 14 * i, 158, (2.5, -1))
for i, n in enumerate(("+5V", "GND")):
    pos = symbol(f"#FLG{i+1}", "power:PWR_FLAG", "PWR_FLAG", (80 + 16 * i) * G, 160 * G,
                 off=(-4, -6))
    label(n, pos["1"][0], pos["1"][1], 90)

lib = "\n".join(libs.values())
with open(sys.argv[1], "w") as f:
    f.write(f"""(kicad_sch (version 20250114) (generator "smartchess_gen") (generator_version "9.0")
(uuid "{ROOT}") (paper "A3")
(title_block (title "smartChess main board") (rev "0.2") (date "2026-12-31"))
(lib_symbols
{lib}
)
{chr(10).join(items)}
(sheet_instances (path "/" (page "1")))
)
""")
print("saved", sys.argv[1], len(items), "items")
