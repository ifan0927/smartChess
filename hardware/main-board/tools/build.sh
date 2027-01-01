#!/usr/bin/env bash
# Regenerate everything from design.py. Needs KiCad 9 (kicad-cli + pcbnew for python3).
set -euo pipefail
cd "$(dirname "$0")"
OUT=..
FAB=$OUT/fab
rm -rf "$FAB" && mkdir -p "$FAB/gerber"
python3 gen_sch.py $OUT/main-board.kicad_sch
python3 gen_pcb.py $OUT/main-board.kicad_pcb
# Known warnings, not errors: the amplifier's exposed pad has no pin type in KiCad's
# library (ERC), and the USB-C outline is drawn past the board edge (DRC).
kicad-cli sch erc --severity-all -o /tmp/erc.rpt $OUT/main-board.kicad_sch
kicad-cli sch erc --severity-error --exit-code-violations -o /tmp/erc-errors.rpt $OUT/main-board.kicad_sch
kicad-cli pcb drc --severity-all --schematic-parity -o /tmp/drc.rpt $OUT/main-board.kicad_pcb
kicad-cli pcb drc --severity-error --schematic-parity --exit-code-violations -o /tmp/drc-errors.rpt $OUT/main-board.kicad_pcb
python3 check_edge.py $OUT/main-board.kicad_pcb
kicad-cli sch export pdf -o $FAB/schematic.pdf $OUT/main-board.kicad_sch
kicad-cli pcb export gerbers --no-protel-ext \
  -l F.Cu,B.Cu,F.Paste,F.Mask,B.Mask,F.SilkS,B.SilkS,Edge.Cuts -o $FAB/gerber/ $OUT/main-board.kicad_pcb
kicad-cli pcb export drill --excellon-separate-th -o $FAB/gerber/ $OUT/main-board.kicad_pcb
python3 gen_fab.py $FAB
(cd $FAB/gerber && python3 -m zipfile -c ../gerbers.zip *) && rm -r $FAB/gerber
rm -rf __pycache__
# 1:1 print to check the real dev board against the holes before ordering
kicad-cli pcb export pdf --mode-single --black-and-white -l F.Mask,F.SilkS,Edge.Cuts -o $OUT/fit-check-print-at-100-percent.pdf $OUT/main-board.kicad_pcb
