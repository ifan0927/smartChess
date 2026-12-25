"""Generate sensor-strip.kicad_pcb (placement, routing, zones, silkscreen).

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


PIN_NAMES = {
    "MCP": {**{str(i + 1): f"GPB{i}" for i in range(8)}, "28": "GPA7", "19": "INTB", "20": "INTA"},
    "BUF": {},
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
    if p.back:
        # Same holes, header soldered from below. Flipping left-right keeps the
        # pin order along y, which is what a real header turned over does.
        fp.SetOrientationDegrees(-90)
        fp.Flip(P(p.x, p.y), k.FLIP_DIRECTION_LEFT_RIGHT)
    else:
        fp.SetOrientationDegrees(p.rot)
    for pad in fp.Pads():
        n = p.nets.get(pad.GetNumber())
        if n:
            pad.SetNet(net(n))
        elif p.kind in PIN_NAMES and pad.GetNumber():
            # KiCad's own naming for no-connect pins, so schematic parity passes
            pin = PIN_NAMES[p.kind].get(pad.GetNumber(), "NC")
            pad.SetNet(net(f"unconnected-({p.ref}-{pin}-Pad{pad.GetNumber()})"))
    if p.value in d.LCSC:
        fp.SetField("LCSC", d.LCSC[p.value][0])
        fp.GetFieldByName("LCSC").SetVisible(False)
    if not p.fit:
        fp.SetExcludedFromPosFiles(True)
        fp.SetExcludedFromBOM(p.kind != "JST")
    # Reference text only where it helps; the rest goes to the Fab layer.
    r = fp.Reference()
    r.SetVisible(False)
    fp.Value().SetVisible(False)

# ---------------------------------------------------------------- outline
x0, x1, y0, y1 = -d.TAB, d.EDGE_RIGHT, d.EDGE_TOP, d.EDGE_BOTTOM
r = 1.5
for a in ((x0 + r, y0, x1 - r, y0), (x1, y0 + r, x1, y1 - r),
          (x1 - r, y1, x0 + r, y1), (x0, y1 - r, x0, y0 + r)):
    line(*a, layer=k.Edge_Cuts, w=0.1)
q = r * (1 - 2 ** -0.5)
for s, m, e in (((x0, y0 + r), (x0 + q, y0 + q), (x0 + r, y0)),
                ((x1 - r, y0), (x1 - q, y0 + q), (x1, y0 + r)),
                ((x1, y1 - r), (x1 - q, y1 - q), (x1 - r, y1)),
                ((x0 + r, y1), (x0 + q, y1 - q), (x0, y1 - r))):
    g = k.PCB_SHAPE(board)
    g.SetShape(k.SHAPE_T_ARC)
    g.SetArcGeometry(P(*s), P(*m), P(*e))
    g.SetLayer(k.Edge_Cuts)
    g.SetWidth(mm(0.1))
    board.Add(g)

# ---------------------------------------------------------------- connectors
J1, J2 = -24.0, -31.0
for y in (-15.25, -12.75):
    track("+5V", [(J2, y), (J1, y)], 1.5)
track("+5V", [(J1, -12.75), (J1, -15.25), (J1, -16.0), (J1 + 1.3, -17.3), (-1.0, -17.3),
              (8.1, -8.2)], 1.1)
track("+3V3", [(J2, 2.25), (J1, 2.25), (J1 + 2.05, 4.3), (-7.2, 4.3)], 0.8)
track("+3V3", [(-7.2, 4.3), (303.2, 4.3)], 0.6)
track("SCL", [(J2, -2.75), (J1, -2.75), (-18.0, -2.75), (-16.035, -0.785), (-14.65, -0.785)])
track("SDA", [(J2, -0.25), (J1, -0.25), (-22.0, -0.25), (-21.265, 0.485), (-14.65, 0.485)])
track("LED_IN", [(J1, -7.75), (11.45, -7.75), (16.0, -12.3), (18.0, -12.3)], 0.2, B)
via("LED_IN", 16.0, -12.3)
via("LED_IN", 18.0, -12.3)
track("LED_IN", [(18.0, -12.3), (18.86, -12.3)])
track("LED_IN", [(16.0, -12.3), (16.0, -13.4), (15.025, -14.4)])

# ---------------------------------------------------------------- U1 and straps
track("SCL", [(-19.5, -3.175), (-19.5, -2.75)])
track("SDA", [(-19.5, 1.075), (-19.5, 0.485)])
track("+3V3", [(-19.5, 2.725), (-19.5, 4.3)], 0.4)
track("+3V3", [(-19.5, -4.825), (-17.4, -4.8), (-15.8, -4.595), (-14.65, -4.595)], 0.4)
track("+3V3", [(-16.825, -6.6), (-16.825, -4.75)], 0.4)
via("+3V3", -17.4, -4.8)
via("+3V3", -17.4, 4.0)
track("+3V3", [(-17.4, 4.0), (-17.4, -4.8)], 0.4, B)
via("GND", -19.6, -6.6)
track("GND", [(-18.375, -6.6), (-19.6, -6.6)], 0.4)
via("GND", -16.6, -3.325)
track("GND", [(-14.65, -3.325), (-16.6, -3.325)], 0.4)
via("+3V3", -7.2, -2.055)
via("+3V3", -7.2, 4.2)
track("+3V3", [(-5.35, -2.055), (-7.2, -2.055)], 0.25)
track("+3V3", [(-7.2, -2.055), (-7.2, 4.2)], 0.25, B)

track("A2", [(-5.35, -0.785), (-3.6, -0.785), (-2.885, -1.5), (5.1, -1.5), (7.0, 0.4)])
via("A1", -3.0, 0.485)
track("A1", [(-5.35, 0.485), (-3.0, 0.485)])
track("A1", [(-3.0, 0.485), (-0.285, 3.2), (6.1, 3.2), (8.9, 0.4)], 0.2, B)
via("A1", 8.9, 0.4)
track("A1", [(8.9, 0.4), (10.5, 0.4)])
via("A0", -3.0, 1.755)
track("A0", [(-5.35, 1.755), (-3.0, 1.755)])
track("A0", [(-3.0, 1.755), (-0.855, 3.9), (8.9, 3.9), (12.4, 0.4)], 0.2, B)
via("A0", 12.4, 0.4)
track("A0", [(12.4, 0.4), (14.0, 0.4)])
for bit, x in ((2, 7.0), (1, 10.5), (0, 14.0)):
    track(f"A{bit}", [(x, -0.475), (x, 1.25)])
    track("+3V3", [(x, 2.55), (x, 4.3)], 0.4)
    via("GND", x, -3.0)
    track("GND", [(x, -2.125), (x, -3.0)], 0.3)

# ---------------------------------------------------------------- Hall signals
for c in range(1, 9):
    x = d.cell_x(c)
    lane = -3.8 - 0.5 * (c - 1)
    if c < 8:
        py = -5.865 - 1.27 * (c - 1)
        start = [(-5.35, py), (-3.6, py), (-3.6 + lane - py, lane)]
    else:
        start = [(-14.65, -14.755), (-14.65, -15.4), (-14.15, -15.9), (-4.0, -15.9),
                 (-4.0 + lane + 15.9, lane)]
    ox = x + 0.9375
    track(f"HALL{c}", start + [(ox, lane), (ox, -0.95)])
    track(f"HALL{c}", [(ox, -0.95), (x + 2.8, -0.95), (x + 3.2, -0.55), (x + 3.2, 0.175)])
    track("+3V3", [(ox, 0.95), (ox, 4.3)], 0.4)
    track("+3V3", [(x + 0.475, 2.7), (ox, 2.7)], 0.4)
    track("+3V3", [(x + 3.2, 1.825), (x + 3.2, 4.3)], 0.4)
    via("GND", x - 2.2, -0.9)
    track("GND", [(x - 0.9375, 0), (x - 1.3, 0), (x - 2.2, -0.9)], 0.3)
    via("GND", x - 2.4, 2.7)
    track("GND", [(x - 1.075, 2.7), (x - 2.4, 2.7)], 0.3)

# ---------------------------------------------------------------- LED chain
RAIL = -8.2
PX, PY = 1.64, 0.89                    # LED pad offsets from the LED centre
TOP, BOT = d.LED_DY - PY, d.LED_DY + PY
track("+5V", [(8.1, RAIL), (d.cell_x(8) + d.LED_DX + PX, RAIL)], 1.1)
track("+5V", [(16.9, RAIL), (16.9, -14.4), (22.925, -14.4)], 0.5)
track("+5V", [(21.1375, -14.4), (21.1375, -13.25)], 0.5)
via("GND", 18.0, -10.3)
track("GND", [(18.8625, -11.35), (18.8625, -10.6), (18.5, -10.3), (18.0, -10.3)], 0.3)
via("GND", 25.7, -14.4)
track("GND", [(24.475, -14.4), (25.7, -14.4)], 0.4)
via("GND", 11.8, -14.9)
track("GND", [(13.375, -14.4), (12.3, -14.4), (11.8, -14.9)], 0.3)
for x in (9.7, 12.4):
    track("+5V", [(x, -9.125), (x, RAIL)], 1.0)
    via("GND", x - 0.4, -13.5)
    track("GND", [(x, -12.075), (x - 0.4, -13.5)], 0.5)
track("+3V3", [(30.0, 2.675), (30.0, 4.3)], 0.6)
via("GND", 30.0, -2.0)
track("GND", [(30.0, -0.275), (30.0, -2.0)], 0.5)
track("LED_BUF", [(21.1375, -11.35), (24.175, -11.35)])
for c in range(1, 9):
    lx = d.cell_x(c) + d.LED_DX
    if c == 1:
        track("LED_D1", [(25.825, -11.35), (lx - 2.4, -11.35), (lx - PX, BOT)])
    else:
        px = lx - d.CELL + PX
        track(f"LED_D{c}", [(px, TOP), (px + 1.2, TOP), (px + 1.2 - 11.35 - TOP, -11.35),
                            (lx - 2.4, -11.35), (lx - PX, BOT)])
    track("+5V", [(lx + PX, BOT), (lx + PX, RAIL)], 0.5)
    track("+5V", [(lx + 1.375, -9.5), (lx + PX, -9.5)], 0.4)
    via("GND", lx - 1.6, -9.5)
    track("GND", [(lx - 0.175, -9.5), (lx - 1.6, -9.5)], 0.4)
    via("GND", lx - 3.4, TOP)
    track("GND", [(lx - PX, TOP), (lx - 3.4, TOP)], 0.4)
ex = d.cell_x(8) + d.LED_DX + PX
track("LED_D9", [(ex, TOP), (ex, -16.8), (ex - 0.5, -17.3), (303.0, -17.3),
                 (300.825, -15.125), (300.825, -14.4)])
track("LED_OUT", [(299.175, -14.4), (299.175, -15.1), (296.975, -17.3), (2.5, -17.3)])
via("LED_OUT", 2.5, -17.3)
track("LED_OUT", [(2.5, -17.3), (J2 - 1.4, -17.3), (J2 - 2.4, -16.3), (J2 - 2.4, -8.75),
                  (J2 - 1.4, -7.75), (J2, -7.75)], 0.2, B)

# ---------------------------------------------------------------- ground
for y in (-10.25, -5.25):
    track("GND", [(J2, y), (J1, y)], 1.5)
for x in range(40, 320, 20):           # stitching on the free top edge
    if x % 40 == 20:
        via("GND", x - 4, -15.9)
for x in (50, 90, 130, 170, 210, 250, 290, 316):
    via("GND", x, 2.0)
for p in d.parts():
    if p.kind == "HOLE":               # keep copper away from the bare holes
        z = k.ZONE(board)
        z.SetIsRuleArea(True)
        z.SetDoNotAllowCopperPour(True)
        z.SetDoNotAllowTracks(False)
        z.SetDoNotAllowVias(False)
        z.SetDoNotAllowPads(False)
        z.SetDoNotAllowFootprints(False)
        z.SetLayerSet(k.LSET.AllCuMask())
        o = z.Outline()
        o.NewOutline()
        for i in range(24):
            a = 2 * math.pi * i / 24
            o.Append(mm(p.x + OX + 1.75 * math.cos(a)), mm(p.y + OY + 1.75 * math.sin(a)))
        board.Add(z)
for layer in (F, B):
    z = k.ZONE(board)
    z.SetLayer(layer)
    z.SetNet(net("GND"))
    o = z.Outline()
    o.NewOutline()
    # Inset from the board edge: KiCad's DRC does not flag a pour whose edge
    # exactly coincides with the outline, so do not rely on it here.
    m = 0.5
    for x, y in ((x0 + m, y0 + m), (x1 - m, y0 + m), (x1 - m, y1 - m), (x0 + m, y1 - m)):
        o.Append(mm(x + OX), mm(y + OY))
    z.SetLocalClearance(mm(0.25))
    z.SetMinThickness(mm(0.25))
    z.SetThermalReliefGap(mm(0.3))
    z.SetThermalReliefSpokeWidth(mm(0.5))
    z.SetPadConnection(k.ZONE_CONNECTION_THERMAL)
    z.SetIslandRemovalMode(k.ISLAND_REMOVAL_MODE_ALWAYS)
    board.Add(z)

# ---------------------------------------------------------------- silkscreen
for c in range(1, 9):
    x = d.cell_x(c)
    text(f"{c} {'FA' if c in d.FA_CELLS else 'AJ'}", x + (6.4 if c == 1 else 8.2), -1.6 if c == 1 else 1.0, 1.2)
    # LED notch = GND corner, needed to check the assembly preview
    text("G", x + d.LED_DX - 4.7, -13.2, 0.8)
for x, s in ((7.0, "4"), (10.5, "2"), (14.0, "1")):
    text(s, x + 1.6, 2.0, 0.8)
text("smartChess strip v0.2", 80, 1.0, 1.0)
text("ADDR = 0x20 + bridged 4/2/1", 200, 1.0, 0.8)
text("IN", J1, 4.6, 0.9)
text("OUT", J2, 4.6, 0.9)
text("IN", -19.0, 4.7, 1.0, k.B_SilkS)
text("OUT", -34.7, -6.5, 1.0, k.B_SilkS, 90)
for i, n in enumerate(["5V", "5V", "GND", "LED", "GND", "SCL", "SDA", "3V3"]):
    text(n, -19.0, -15.25 + 2.5 * i, 0.8, k.B_SilkS)
text("smartChess sensor strip v0.2 - fit connectors on THIS side", 80, 2.0, 1.2, k.B_SilkS)
text("Check 5V / 3V3 / GND for shorts before power-up", 220, 2.0, 1.2, k.B_SilkS)

board.BuildConnectivity()
k.SaveBoard(out, board)
# Reload before filling so that the saved project rules apply to the pour.
board = k.LoadBoard(out)
board.BuildConnectivity()
k.ZONE_FILLER(board).Fill(board.Zones())
k.SaveBoard(out, board)
print("saved", out)
