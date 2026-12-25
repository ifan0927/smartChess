"""Generate sensor-strip.kicad_sch from design.py (net-label style schematic)."""
import re
import sys
import uuid

import design as d

SYMDIR = "/usr/share/kicad/symbols"
NS = uuid.UUID("5b1d6f0e-6f0c-4b52-9a55-3f0a4f8b7c11")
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
    s.append(f'(instances (project "sensor-strip" (path "/{ROOT}" (reference "{ref}") (unit 1)))))')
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
                 bom=p.fit or p.kind == "JST", off=off)
    for n, (x, y, a, t) in pos.items():
        if n in p.nets:
            label(p.nets[n], x, y, a, text_only=p.kind == "JST")
        else:
            nc(x, y)


P = {p.ref: p for p in d.parts()}

note("Connectors (hand-soldered on the bottom side)", 15, 14)
place(P["J1"], 32, 26, (3, -10.5))
place(P["J2"], 60, 26, (3, -10.5))
note("LED data: 3.3 V to 5 V buffer, series resistors", 100, 14)
place(P["R6"], 84, 26)
place(P["U2"], 112, 28, (0, -10))
place(P["C2"], 138, 26)
place(P["R7"], 152, 26)
place(P["R8"], 166, 26)
note("Bulk capacitors, I2C pull-ups", 245, 14)
for i, r in enumerate(("C3", "C4", "C5", "R1", "R2")):
    place(P[r], 196 + 14 * i, 26)

note("I/O expander. GPA0-6 = cell 1-7, GPB0 = cell 8. GPA7/GPB7 are output-only.", 15, 57)
place(P["U1"], 40, 80, (3, -29))
place(P["C1"], 72, 70)
note("I2C address straps: open = 0, bridged = 1", 180, 57)
for i, (r, j) in enumerate((("R3", "JP3"), ("R4", "JP2"), ("R5", "JP1"))):
    place(P[r], 146 + 26 * i, 58)
    place(P[j], 146 + 26 * i, 76, (-1, -5.5))
note("Mounting holes M2.5, power flags", 300, 57)
for i in range(1, 5):
    place(P[f"H{i}"], 228 + 14 * i, 54, (2.5, -1))

# PWR_FLAGs: power enters through J1
for i, n in enumerate(("+5V", "+3V3", "GND")):
    pos = symbol(f"#FLG{i+1}", "power:PWR_FLAG", "PWR_FLAG", (242 + 16 * i) * G, 76 * G,
                 off=(-4, -6))
    label(n, pos["1"][0], pos["1"][1], 90)

note("Cells 1-8: Hall sensor (FA in 1-4, AJ in 5-8), pull-up, LED", 15, 144)
for c in range(1, 9):
    col, row = (c - 1) % 4, (c - 1) // 4
    bx, by = 14 + 78 * col, 129 + 44 * row
    note(f"Cell {c}", (bx + 14) * G, (by - 13) * G, 1.8)
    place(P[f"U{10+c}"], bx + 6, by, (0, -10.5))
    place(P[f"R{10+c}"], bx + 24, by - 2)
    place(P[f"C{10+c}"], bx + 34, by - 2)
    place(P[f"D{c}"], bx + 14, by + 22, (3, -9.5))
    place(P[f"C{20+c}"], bx + 34, by + 22)

lib = "\n".join(libs.values())
with open(sys.argv[1], "w") as f:
    f.write(f"""(kicad_sch (version 20250114) (generator "smartchess_gen") (generator_version "9.0")
(uuid "{ROOT}") (paper "A3")
(title_block (title "smartChess 8-cell sensor strip") (rev "0.1") (date "2026-12-25"))
(lib_symbols
{lib}
)
{chr(10).join(items)}
(sheet_instances (path "/" (page "1")))
)
""")
print("saved", sys.argv[1], len(items), "items")
