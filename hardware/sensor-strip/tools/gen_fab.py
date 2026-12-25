"""Write JLCPCB BOM and CPL (pick-and-place) files from design.py."""
import csv
import os
import sys

import design as d

out = sys.argv[1]
# JLCPCB's part library is drawn at a different angle than KiCad's footprints.
# These are the commonly used corrections; ALWAYS confirm in JLCPCB's preview.
# LED: LCSC's C2922787 footprint has its pads in the same corners as KiCad's, so 0.
ROT = {"HALL": 180, "BUF": 180, "MCP": 270, "LED": 0}

fit = [p for p in d.parts() if p.fit]
groups = {}
for p in fit:
    groups.setdefault((p.value, p.fp), []).append(p.ref)

with open(os.path.join(out, "bom.csv"), "w", newline="") as f:
    w = csv.writer(f)
    w.writerow(["Comment", "Designator", "Footprint", "LCSC Part #", "MPN"])
    for (value, fp), refs in groups.items():
        w.writerow([value, ",".join(refs), fp.split(":")[1], *d.LCSC[value]])

# KiCad's Gerber origin is the sheet corner with y pointing up.
OX, OY = 60.0, 60.0
with open(os.path.join(out, "cpl.csv"), "w", newline="") as f:
    w = csv.writer(f)
    w.writerow(["Designator", "Mid X", "Mid Y", "Layer", "Rotation"])
    for p in fit:
        w.writerow([p.ref, f"{p.x + OX:.4f}mm", f"{-(p.y + OY):.4f}mm", "Top",
                    (p.rot + ROT.get(p.kind, 0)) % 360])
print(len(fit), "parts,", len(groups), "BOM lines")
