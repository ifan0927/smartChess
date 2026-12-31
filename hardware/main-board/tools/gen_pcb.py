"""Generate main-board.kicad_pcb (placement, routing, zones, silkscreen).

Run with a Python that ships KiCad 9's pcbnew module.
"""
import math
import os
import sys

import pcbnew as k

import design as d

FPDIR = os.environ.get("KICAD9_FOOTPRINT_DIR", "/usr/share/kicad/footprints")
OX, OY = 60.0, 60.0      # board origin on the KiCad sheet
F, B = k.F_Cu, k.B_Cu

out = sys.argv[1]
board = k.NewBoard(out)
mm = k.FromMM


def P(x, y):
    return k.VECTOR2I(mm(x + OX), mm(y + OY))


# Names of the unconnected pins as KiCad builds them, so schematic parity passes
PIN_NAMES = {
    "USB": {"A6": "D+", "A7": "D-", "A8": "SBU1", "B6": "D+", "B7": "D-", "B8": "SBU2"},
    "IDEAL": {"4": "NC", "5": "ST"},
    "AMP": {"2": "GAIN_SLOT", "5": "NC", "6": "NC", "12": "NC", "13": "NC"},
    "SOCK": {str(i): f"Pin_{i}" for i in range(1, 23)},
}
nets = {}


def net(name):
    if name not in nets:
        n = k.NETINFO_ITEM(board, name)
        board.Add(n)
        nets[name] = n
    return nets[name]


def track(name, pts, w=0.2, layer=F):
    for a, b in zip(pts, pts[1:]):
        if a == b:
            continue
        t = k.PCB_TRACK(board)
        t.SetStart(P(*a))
        t.SetEnd(P(*b))
        t.SetWidth(mm(w))
        t.SetLayer(layer)
        t.SetNet(net(name))
        board.Add(t)


def via(name, x, y, dia=0.6, drill=0.3):
    v = k.PCB_VIA(board)
    v.SetPosition(P(x, y))
    v.SetWidth(mm(dia))
    v.SetDrill(mm(drill))
    v.SetNet(net(name))
    board.Add(v)


def text(s, x, y, size=1.0, layer=k.F_SilkS, rot=0, just=0):
    t = k.PCB_TEXT(board)
    t.SetText(s)
    t.SetPosition(P(x, y))
    t.SetTextSize(k.VECTOR2I(mm(size), mm(size)))
    t.SetTextThickness(mm(max(0.15, size * 0.15)))
    t.SetLayer(layer)
    t.SetTextAngleDegrees(rot)
    t.SetMirrored(layer == k.B_SilkS)
    if just:
        t.SetHorizJustify(k.GR_TEXT_H_ALIGN_LEFT if just > 0 else k.GR_TEXT_H_ALIGN_RIGHT)
    board.Add(t)


def line(x1, y1, x2, y2, layer=k.F_SilkS, w=0.15):
    s = k.PCB_SHAPE(board)
    s.SetShape(k.SHAPE_T_SEGMENT)
    s.SetStart(P(x1, y1))
    s.SetEnd(P(x2, y2))
    s.SetLayer(layer)
    s.SetWidth(mm(w))
    board.Add(s)


# ---------------------------------------------------------------- rules
ds = board.GetDesignSettings()
ds.m_TrackMinWidth = mm(0.15)
ds.m_MinClearance = mm(0.15)
ds.m_CopperEdgeClearance = mm(0.3)
ds.m_HoleClearance = mm(0.25)
ds.m_ViasMinSize = mm(0.5)
ds.m_MinThroughDrill = mm(0.3)

# ---------------------------------------------------------------- footprints
for p in d.parts():
    lib, name = p.fp.split(":")
    fp = k.FootprintLoad(f"{FPDIR}/{lib}.pretty", name)
    fp.SetFPID(k.LIB_ID(lib, name))
    fp.SetReference(p.ref)
    fp.SetValue(p.value)
    board.Add(fp)
    fp.SetPosition(P(p.x, p.y))
    fp.SetOrientationDegrees(p.rot)
    for pad in fp.Pads():
        num = pad.GetNumber()
        if p.nets.get(num):
            pad.SetNet(net(p.nets[num]))
        elif num in PIN_NAMES.get(p.kind, {}):
            pad.SetNet(net(f"unconnected-({p.ref}-{PIN_NAMES[p.kind][num]}-Pad{num})"))
    if p.value in d.LCSC:
        fp.SetField("LCSC", d.LCSC[p.value][0])
        fp.GetFieldByName("LCSC").SetVisible(False)
        fp.SetField("MPN", d.LCSC[p.value][1])
        fp.GetFieldByName("MPN").SetVisible(False)
    if not p.fit:
        fp.SetExcludedFromPosFiles(True)
        fp.SetExcludedFromBOM(True)
    fp.Reference().SetVisible(False)
    fp.Value().SetVisible(False)

# ---------------------------------------------------------------- outline
r = 2.0
for a in ((r, 0, d.W - r, 0), (d.W, r, d.W, d.H - r), (d.W - r, d.H, r, d.H), (0, d.H - r, 0, r)):
    line(*a, layer=k.Edge_Cuts, w=0.1)
q = r * (1 - 2 ** -0.5)
for s, m, e in (((0, r), (q, q), (r, 0)),
                ((d.W - r, 0), (d.W - q, q), (d.W, r)),
                ((d.W, d.H - r), (d.W - q, d.H - q), (d.W - r, d.H)),
                ((r, d.H), (q, d.H - q), (0, d.H - r))):
    g = k.PCB_SHAPE(board)
    g.SetShape(k.SHAPE_T_ARC)
    g.SetArcGeometry(P(*s), P(*m), P(*e))
    g.SetLayer(k.Edge_Cuts)
    g.SetWidth(mm(0.1))
    board.Add(g)

# ---------------------------------------------------------------- signals
BOT = d.BOT_Y
X = {n: d.pin_x(i) for i, n in enumerate(d.LOWER, 1) if n in d.GPIO}
track("BTN_WHITE", [(X["4"], BOT), (X["4"], 37.155), (10.6, 41.175)], 0.2)
track("BTN_WHITE_IN", [(10.6, 42.825), (10.6, 48.4)], 0.3)
# The black button passes under the amplifier's signals on the back
track("BTN_BLACK", [(X["8"], BOT), (X["8"], 32.4), (X["8"] - 0.8, 33.2), (20.4, 33.2),
                    (19.6, 34.0), (19.6, 40.0)], 0.2, B)
via("BTN_BLACK", 19.6, 40.0)
track("BTN_BLACK", [(19.6, 40.0), (19.6, 41.175)], 0.2)
track("BTN_BLACK_IN", [(19.6, 42.825), (19.6, 45.75), (22.25, 48.4)], 0.3)
track("AMP_EN", [(X["5"], BOT), (X["5"], 34.075)])
track("AMP_SD", [(X["5"], 35.725), (X["5"], 35.9), (20.51, 39.25), (21.56, 39.25)], 0.2)
track("I2S_DOUT", [(X["6"], BOT), (X["6"], 36.4), (21.05, 37.75), (21.56, 37.75)], 0.2)
track("I2S_BCLK", [(X["7"], BOT), (X["7"], 37.05)])
track("I2S_LRCLK", [(X["15"], BOT), (X["15"], 34.0), (23.25, 35.53), (23.25, 37.06)], 0.2)
track("LED_MCU", [(X["18"], BOT), (X["18"], 33.0), (X["18"] + 0.8, 33.8), (54.4, 33.8),
                  (55.0, 34.4), (55.0, 37.175)])
track("LED_OUT", [(55.0, 38.825), (55.0, 48.6)])
track("SCL", [(X["17"], BOT), (X["17"], 33.0), (X["17"] + 1.6, 34.6), (49.2, 34.6),
              (50.0, 35.4), (50.0, 48.6)])
track("SDA", [(X["16"], BOT), (X["16"], 33.0), (X["16"] + 2.4, 35.4), (46.5, 35.4),
              (47.5, 36.4), (47.5, 48.6)])
track("CC1", [(82.31, 35.25), (79.425, 35.25)])
track("CC2", [(82.31, 32.25), (79.425, 32.25)])
track("SPK+", [(24.44, 39.25), (25.2, 39.25), (25.9, 39.95)], 0.25)
track("SPK+", [(25.9, 39.95), (32.1, 39.95), (33.9, 41.75), (33.9, 48.4)], 0.6)
track("SPK-", [(24.44, 38.75), (25.4, 38.75), (25.8, 38.35)], 0.25)
track("SPK-", [(26.0, 38.3), (34.8, 38.3), (38.9, 42.4), (38.9, 48.4)], 0.6)
track("GND", [(22.75, 37.06), (22.75, 38.3)], 0.25)
track("GND", [(21.56, 38.75), (22.7, 38.75)], 0.25)
track("GND", [(24.44, 38.25), (23.3, 38.25)], 0.25)

# ---------------------------------------------------------------- power
track("+5V_ESP", [(d.pin_x(21), BOT), (d.pin_x(21), 33.6), (60.0, 33.6), (62.3, 35.9)], 0.8)
track("+5V_ESP", [(62.3, 35.9), (63.05, 36.65), (64.11, 36.65)], 0.4)
track("+5V_ESP", [(65.89, 35.35), (65.89, 34.4), (65.1, 33.6), (60.0, 33.6)], 0.25)
track("+3V3", [(69.0, 53.3), (46.0, 53.3), (45.0, 52.3), (45.0, 48.6)], 1.2)
track("LED_PWR", [(78.425, 50.5), (80.6, 50.5)])
track("+5V", [(60.0, 48.6), (60.0, 44.8), (58.8, 43.6), (26.9, 43.6), (26.2, 44.3),
              (25.2, 44.3)], 1.5, B)
for x in (24.9, 25.8, 26.7):
    via("+5V", x, 44.3)


def gnd(x, y, *vias, w=0.5):
    """Tie an SMD ground pad to the ground plane on the back."""
    for vx, vy in vias:
        track("GND", [(x, y), (vx, vy)], w)
        via("GND", vx, vy)


gnd(77.775, 35.25, (76.4, 35.25))
gnd(77.775, 32.25, (76.4, 32.25))
gnd(77.85, 25.5, (75.6, 24.6), (75.6, 26.4), w=0.8)
gnd(70.6, 27.025, (69.9, 25.2), (71.3, 25.2), w=0.8)
gnd(73.4, 27.025, (72.7, 25.2), (74.1, 25.2), w=0.8)
track("GND", [(65.89, 36.0), (66.7, 36.0), (67.3, 35.4)], 0.25)
via("GND", 67.3, 35.4)
gnd(69.375, 36.7, (70.6, 36.7))
gnd(77.75, 46.5, (77.0, 48.1), (78.5, 48.1), w=0.8)
gnd(83.475, 41.6, (85.3, 41.1), (85.3, 42.1), w=0.8)
gnd(73.475, 50.2, (73.0, 52.6), (74.0, 52.6), w=0.8)
gnd(81.9, 50.5, (81.9, 52.2))
gnd(22.825, 42.6, (21.6, 42.6))
gnd(28.975, 42.2, (30.6, 41.3), (30.6, 42.2), w=0.8)
for x in (22.67, 23.33):          # heat path under the amplifier
    for y in (38.17, 38.83):
        via("GND", x, y, 0.5)
for y in (30.75, 37.25):          # USB-C ground pins
    gnd(82.31, y, (80.9, 30.0 if y < 34 else 38.0), w=0.4)
for x, y in ((11, 34.5), (6, 36), (6, 45), (16, 40), (16, 43.2), (22, 52.5), (24.3, 49), (24.3, 52.5),
             (40, 37.5), (41, 47), (41, 41), (44, 36.8), (52, 36.5), (52, 42), (57.4, 36.5), (57, 41),
             (40, 51), (64.5, 51.6), (88, 45), (84, 47), (66, 20), (75, 20), (84, 20), (75, 10),
             (88, 12), (68, 4), (78, 4), (30, 27.5), (45, 27.5), (57, 27.5), (30, 5), (45, 5)):
    via("GND", x, y)


def zone(name, layers, pts, priority=0, solid=False):
    for layer in layers:
        z = k.ZONE(board)
        z.SetLayer(layer)
        z.SetNet(net(name))
        o = z.Outline()
        o.NewOutline()
        for x, y in pts:
            o.Append(mm(x + OX), mm(y + OY))
        z.SetAssignedPriority(priority)
        z.SetLocalClearance(mm(0.2))
        z.SetMinThickness(mm(0.25))
        z.SetThermalReliefGap(mm(0.3))
        z.SetThermalReliefSpokeWidth(mm(0.5))
        z.SetPadConnection(k.ZONE_CONNECTION_THT_THERMAL if solid else k.ZONE_CONNECTION_THERMAL)
        z.SetIslandRemovalMode(k.ISLAND_REMOVAL_MODE_ALWAYS)
        board.Add(z)


def keepout(pts):
    z = k.ZONE(board)
    z.SetIsRuleArea(True)
    z.SetDoNotAllowCopperPour(True)
    z.SetDoNotAllowTracks(True)
    z.SetDoNotAllowVias(True)
    z.SetDoNotAllowPads(False)
    z.SetDoNotAllowFootprints(False)
    z.SetLayerSet(k.LSET.AllCuMask())
    o = z.Outline()
    o.NewOutline()
    for x, y in pts:
        o.Append(mm(x + OX), mm(y + OY))
    board.Add(z)


# No copper under and beside the antenna
ax = d.MODULE[0] + 6.5
keepout([(0.1, 7.0), (5.4, 7.0), (5.4, d.TOP_Y + 1.2), (ax, d.TOP_Y + 1.2),
         (ax, BOT - 1.2), (5.4, BOT - 1.2), (5.4, BOT + 2), (0.1, BOT + 2)])
for p in d.parts():
    if p.kind == "HOLE":            # room for a washer
        keepout([(p.x + 3.4 * math.cos(a), p.y + 3.4 * math.sin(a))
                 for a in (2 * math.pi * i / 24 for i in range(24))
                 ] if p.x > 40 or p.y > 40 else
                [(p.x + 3.1 * math.cos(a), p.y + 3.1 * math.sin(a))
                 for a in (2 * math.pi * i / 24 for i in range(24))])

zone("+5V", [F], [(66.6, 22.6), (83.0, 22.6), (83.0, 43.0), (67.0, 43.0), (66.4, 44.5),
                  (66.4, 51.0), (58.2, 51.0), (58.2, 39.0), (66.0, 39.0), (66.0, 36.4), (66.6, 36.4)], 1, solid=True)
zone("+5V", [F], [(22.95, 39.5), (24.1, 39.5), (25.7, 41.1), (27.2, 41.1), (27.2, 44.9), (22.95, 44.9)], 1, solid=True)
zone("+3V3", [F], [(67.4, 41.2), (74.6, 41.2), (74.6, 43.35), (79.0, 43.35), (79.0, 45.05),
                   (76.2, 45.05), (76.2, 49.6), (77.4, 49.6), (77.4, 51.5), (75.5, 54.4),
                   (67.4, 54.4)], 2, solid=True)
m = 0.5
zone("GND", [F, B], [(m, m), (d.W - m, m), (d.W - m, d.H - m), (m, d.H - m)])

# ---------------------------------------------------------------- silkscreen
_, mx1, my0, my1 = d.MODULE
my0, my1 = my0 - 0.9, my1 + 0.9
for a in ((mx1, my0, mx1, my1), (5.0, my0, mx1, my0)):
    line(*a)
text("ESP32-S3-DEV-KIT-N16R8-M", 36, d.TOP_Y + 9, 1.4)
text("ANTENNA", 5.0, (d.TOP_Y + BOT) / 2, 1.0, rot=90)
text("USB (program)", 64, (d.TOP_Y + BOT) / 2, 1.0, rot=90)
for names, y in ((d.LOWER, BOT - 2.0), (d.UPPER, d.TOP_Y + 2.0)):
    for i, n in enumerate(names, 1):
        text(n, d.pin_x(i), y, 0.8, rot=90, just=1 if y > 20 else -1)
text("POWER IN", 84.8, 44.4, 1.0)
text("USB-C 5V 3A", 84.8, 46.0, 0.8)
text("3V3 OK", 81.4, 48.6, 0.8)
text("STRIP 1 IN", 51, 43.0, 1.0)
for i, n in enumerate(["5V", "5V", "GND", "LED", "GND", "SCL", "SDA", "3V3"]):
    text(n, 62.5 - 2.5 * i, 52.0, 0.8)
text("1", 66.2, 48.6, 1.0)
text("SPEAKER", 37.0, 43.2, 1.0)
text("+", 33.9, 54.1, 1.2)
text("-", 38.9, 54.1, 1.2)
text("WHITE BUTTON", 13.1, 54.0, 0.9)
text("BLACK BUTTON", 24.75, 54.0, 0.9)
# Designators of the small parts, to compare with JLCPCB's placement preview
for ref, x, y in (("D1", 80.0, 22.3), ("C1", 70.6, 31.2), ("C2", 73.4, 31.2), ("R1", 78.6, 36.7),
                  ("R2", 78.6, 30.8), ("C3", 69.6, 38.2), ("U1", 65.0, 38.2), ("U2", 74.6, 40.0),
                  ("C4", 82.0, 39.5), ("C5", 72.0, 48.4), ("R3", 77.4, 52.0), ("D2", 79.8, 52.4),
                  ("R4", 56.9, 38.0), ("R5", 8.4, 42.0), ("U3", 18.9, 36.3), ("C6", 21.4, 41.3),
                  ("R7", 17.8, 42.0), ("C7", 32.2, 42.0), ("R6", 15.2, 35.0)):
    text(ref, x, y, 0.8)
text("smartChess main board v0.2", 45, 14, 1.3, k.B_SilkS)
text("5V only. Unplug power before touching the wiring.", 45, 18, 1.0, k.B_SilkS)

board.BuildConnectivity()
k.SaveBoard(out, board)
# Reload before filling so that the saved project rules apply to the pour.
board = k.LoadBoard(out)
board.BuildConnectivity()
k.ZONE_FILLER(board).Fill(board.Zones())
k.SaveBoard(out, board)
print("saved", out)
