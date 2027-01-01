"""Fail if any filled copper pour is closer than MIN mm to the board edge.

KiCad's own DRC missed this in v0.1, so it is checked separately.
"""
import sys

import pcbnew as k

MIN = 0.29   # rule is 0.3; rounded corners are approximated by segments
board = k.LoadBoard(sys.argv[1])
outline = k.SHAPE_POLY_SET()
if not board.GetBoardPolygonOutlines(outline):
    sys.exit("board outline is not closed")
edge = outline.Outline(0)
bad = 0
for z in board.Zones():
    if z.GetIsRuleArea():
        continue
    for layer in (k.F_Cu, k.B_Cu):
        if not z.IsOnLayer(layer):
            continue
        polys = z.GetFilledPolysList(layer)
        d = min(k.ToMM(edge.Distance(polys.Outline(i).CPoint(j), True))
                for i in range(polys.OutlineCount())
                for j in range(polys.Outline(i).PointCount()))
        print(f"{board.GetLayerName(layer)} pour to board edge: {d:.3f} mm")
        bad += d < MIN
sys.exit(1 if bad else 0)
