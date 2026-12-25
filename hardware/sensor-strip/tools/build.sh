#!/usr/bin/env bash
# Regenerate everything from design.py. Needs KiCad 9 (kicad-cli + pcbnew for python3).
set -euo pipefail
cd "$(dirname "$0")"
OUT=..
FAB=$OUT/fab
rm -rf "$FAB" && mkdir -p "$FAB/gerber"
python3 gen_sch.py $OUT/sensor-strip.kicad_sch
python3 gen_pcb.py $OUT/sensor-strip.kicad_pcb
kicad-cli sch erc --severity-all --exit-code-violations -o /tmp/erc.rpt $OUT/sensor-strip.kicad_sch
kicad-cli pcb drc --severity-all --schematic-parity --exit-code-violations -o /tmp/drc.rpt $OUT/sensor-strip.kicad_pcb
python3 check_edge.py $OUT/sensor-strip.kicad_pcb
kicad-cli sch export pdf -o $FAB/schematic.pdf $OUT/sensor-strip.kicad_sch
kicad-cli pcb export gerbers --no-protel-ext \
  -l F.Cu,B.Cu,F.Paste,F.Mask,B.Mask,F.SilkS,B.SilkS,Edge.Cuts -o $FAB/gerber/ $OUT/sensor-strip.kicad_pcb
kicad-cli pcb export drill --excellon-separate-th -o $FAB/gerber/ $OUT/sensor-strip.kicad_pcb
kicad-cli pcb export pos --format csv --units mm --side front -o /tmp/pos.csv $OUT/sensor-strip.kicad_pcb
python3 gen_fab.py $FAB
(cd $FAB/gerber && python3 -m zipfile -c ../gerbers.zip *) && rm -r $FAB/gerber
rm -rf __pycache__
