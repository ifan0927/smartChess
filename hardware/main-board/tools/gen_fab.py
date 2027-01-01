"""Write JLCPCB BOM and CPL (pick-and-place) files from design.py.

bom.csv / cpl.csv hold every part; the *-no-sound.csv pair leaves out the amplifier
and the speaker terminal.
"""
import csv
import math
import os
import sys

import design as d

out = sys.argv[1]
OX, OY = 60.0, 60.0      # board origin on the KiCad sheet, as in gen_pcb.py

# JLCPCB's part library is drawn at other angles, and from other origins, than KiCad's
# footprints. kind -> (rotation to add, x and y of the part centre in the KiCad footprint).
# Found by matching the pads of LCSC's footprints to ours by pin function (2026-12-26);
# ALWAYS confirm in JLCPCB's preview.
FIX = {
    "USB": (0, 0.0, -1.57),
    "IDEAL": (270, 0.0, 0.0),
    "LDO": (180, 0.0, 0.0),
    "AMP": (270, 0.0, 0.0),
    "LED": (0, 0.0, 0.0),        # LCSC numbers the anode 1, KiCad the cathode
    "XH": (180, 8.75, 0.0),
    "TERM": (0, 2.5, 0.0),
    "SOCK": (270, 0.0, 26.67),
}


def write(parts, suffix):
    groups = {}
    for p in parts:
        groups.setdefault((p.value, p.fp), []).append(p.ref)
    with open(os.path.join(out, f"bom{suffix}.csv"), "w", newline="") as f:
        w = csv.writer(f)
        w.writerow(["Comment", "Designator", "Footprint", "LCSC Part #", "MPN"])
        for (value, fp), refs in groups.items():
            w.writerow([value, ",".join(refs), fp.split(":")[1], *d.LCSC[value]])
    with open(os.path.join(out, f"cpl{suffix}.csv"), "w", newline="") as f:
        w = csv.writer(f)
        w.writerow(["Designator", "Mid X", "Mid Y", "Layer", "Rotation"])
        for p in parts:
            turn, dx, dy = FIX.get(p.kind, (0, 0.0, 0.0))
            a = math.radians(p.rot)
            x = p.x + dx * math.cos(a) + dy * math.sin(a) + OX
            y = p.y - dx * math.sin(a) + dy * math.cos(a) + OY
            w.writerow([p.ref, f"{x:.4f}mm", f"{-y:.4f}mm", "Top", (p.rot + turn) % 360])
    print(f"bom{suffix}.csv: {len(parts)} parts, {len(groups)} lines")


fit = [p for p in d.parts() if p.fit]
write(fit, "")
write([p for p in fit if p.ref not in d.AUDIO], "-no-sound")
