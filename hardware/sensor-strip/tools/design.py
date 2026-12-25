"""Single source of truth for the 8-cell sensor strip: parts, nets, placement.

Both the schematic and the PCB generator read this module, so they cannot drift.

Board coordinates (mm): x = 0 is the outer edge of cell 1, cells are CELL wide,
y = 0 is the Hall sensor row, y grows downwards (KiCad convention).
The connector tab sits at negative x, outside the playing field.
"""

CELL = 40.0          # square size
CELLS = 8
LED_DX, LED_DY = 12.6, -13.0   # LED offset from the square centre
TAB = 36.0           # tab length beyond the playing field
EDGE_TOP, EDGE_BOTTOM = -18.5, 5.5
EDGE_RIGHT = CELL * CELLS - 0.5

FA_CELLS = (1, 2, 3, 4)   # remaining cells get the AJ (less sensitive) version

# value -> (LCSC part number, manufacturer part number)
LCSC = {
    "DRV5033FA": ("C2869057", "DRV5033FAQDBZR"),
    "DRV5033AJ": ("C85151", "DRV5033AJQDBZR"),
    "SK6812MINI-HS": ("C2922787", "SK6812MINI-HS"),
    "MCP23017": ("C47023", "MCP23017-E/SO"),
    "SN74LV1T34": ("C100024", "SN74LV1T34DBVR"),
    "10k": ("C25804", "0603WAF1002T5E"),
    "330R": ("C23138", "0603WAF3300T5E"),
    "100nF": ("C14663", "CC0603KRX7R9BB104"),
    "22uF": ("C12891", "CL31A226KAHNNNE"),
}

FP = {
    "R": "Resistor_SMD:R_0603_1608Metric",
    "C": "Capacitor_SMD:C_0603_1608Metric",
    "CB": "Capacitor_SMD:C_1206_3216Metric",
    "HALL": "Package_TO_SOT_SMD:SOT-23",
    "LED": "LED_SMD:LED_WS2812B-Mini_PLCC4_3.5x3.5mm",
    "MCP": "Package_SO:SOIC-28W_7.5x17.9mm_P1.27mm",
    "BUF": "Package_TO_SOT_SMD:SOT-23-5",
    "JST": "Connector_JST:JST_XH_B8B-XH-A_1x08_P2.50mm_Vertical",
    "JP": "Jumper:SolderJumper-2_P1.3mm_Open_Pad1.0x1.5mm",
    "HOLE": "MountingHole:MountingHole_2.7mm_M2.5",
}

SYM = {
    "R": "Device:R", "C": "Device:C", "CB": "Device:C",
    "FA": "Sensor_Magnetic:DRV5033FAxDBZ", "AJ": "Sensor_Magnetic:DRV5033AJxDBZ",
    "LED": "LED:WS2812B", "MCP": "Interface_Expansion:MCP23017_SO",
    "BUF": "74xGxx:74LVC1G34", "JST": "Connector_Generic:Conn_01x08",
    "JP": "Jumper:SolderJumper_2_Open", "HOLE": "Mechanical:MountingHole",
}

PINOUT = ["+5V", "+5V", "GND", None, "GND", "SCL", "SDA", "+3V3"]  # None = LED data


class Part:
    def __init__(self, ref, kind, value, nets, x, y, rot=0, sym=None, back=False, fit=True):
        self.ref, self.kind, self.value, self.nets = ref, kind, value, nets
        self.x, self.y, self.rot = x, y, rot
        self.sym, self.back, self.fit = SYM[sym or kind], back, fit
        self.fp = FP[kind]


def cell_x(c):
    return CELL * (c - 0.5)


def parts():
    p = []

    def jst(ref, x, data):
        nets = {str(i + 1): n or data for i, n in enumerate(PINOUT)}
        p.append(Part(ref, "JST", "XH-8P", nets, x, -15.25, back=True, fit=False))

    jst("J1", -24.0, "LED_IN")
    jst("J2", -31.0, "LED_OUT")

    # I/O expander: GPA0..GPA6 = cell 1..7, GPB0 = cell 8.
    # GPA7 / GPB7 are left open: current datasheets define them as output only.
    u1 = {"9": "+3V3", "10": "GND", "12": "SCL", "13": "SDA", "18": "+3V3",
          "15": "A0", "16": "A1", "17": "A2", "1": "HALL8"}
    for c in range(1, 8):
        u1[str(20 + c)] = f"HALL{c}"
    p.append(Part("U1", "MCP", "MCP23017", u1, -10.0, -6.5))
    p.append(Part("C1", "C", "100nF", {"1": "+3V3", "2": "GND"}, -17.6, -6.6, 180))
    p.append(Part("R1", "R", "10k", {"1": "+3V3", "2": "SCL"}, -19.5, -4.0, 270))
    p.append(Part("R2", "R", "10k", {"1": "+3V3", "2": "SDA"}, -19.5, 1.9, 90))

    # Address straps: open = 0 (pull-down), solder blob = 1.
    for i, (bit, x) in enumerate(((2, 7.0), (1, 10.5), (0, 14.0))):
        p.append(Part(f"R{3+i}", "R", "10k", {"1": f"A{bit}", "2": "GND"}, x, -1.3, 90))
        p.append(Part(f"JP{3-i}", "JP", f"ADDR{1 << bit}", {"1": "+3V3", "2": f"A{bit}"},
                      x, 1.9, 90, fit=False))

    # LED data input: 3.3 V -> 5 V buffer
    p.append(Part("U2", "BUF", "SN74LV1T34",
                  {"2": "LED_IN", "3": "GND", "4": "LED_BUF", "5": "+5V"}, 20.0, -12.3))
    p.append(Part("C2", "C", "100nF", {"1": "+5V", "2": "GND"}, 23.7, -14.4))
    p.append(Part("R6", "R", "10k", {"1": "LED_IN", "2": "GND"}, 14.2, -14.4, 180))
    p.append(Part("R7", "R", "330R", {"1": "LED_BUF", "2": "LED_D1"}, 25.0, -11.35))
    p.append(Part("R8", "R", "330R", {"1": "LED_OUT", "2": "LED_D9"}, 300.0, -14.4))

    # Bulk capacitors
    p.append(Part("C3", "CB", "22uF", {"1": "+5V", "2": "GND"}, 9.7, -10.6, 90))
    p.append(Part("C4", "CB", "22uF", {"1": "+5V", "2": "GND"}, 12.4, -10.6, 90))
    p.append(Part("C5", "CB", "22uF", {"1": "+3V3", "2": "GND"}, 30.0, 1.2, 90))

    for c in range(1, CELLS + 1):
        x = cell_x(c)
        ver = "FA" if c in FA_CELLS else "AJ"
        p.append(Part(f"U{10+c}", "HALL", f"DRV5033{ver}",
                      {"1": "+3V3", "2": f"HALL{c}", "3": "GND"}, x, 0, 180, sym=ver))
        p.append(Part(f"R{10+c}", "R", "10k", {"1": "+3V3", "2": f"HALL{c}"}, x + 3.2, 1.0, 90))
        p.append(Part(f"C{10+c}", "C", "100nF", {"1": "+3V3", "2": "GND"}, x - 0.3, 2.7, 180))
        p.append(Part(f"D{c}", "LED", "SK6812MINI-HS",
                      {"1": "+5V", "2": f"LED_D{c+1}", "3": "GND", "4": f"LED_D{c}"},
                      x + LED_DX, LED_DY, 180))
        p.append(Part(f"C{20+c}", "C", "100nF", {"1": "+5V", "2": "GND"},
                      x + LED_DX + 0.6, -9.5, 180))

    for i, (x, y) in enumerate(((1.5, 0.9), (40, -0.5), (160, -0.5), (280, -0.5))):
        p.append(Part(f"H{i+1}", "HOLE", "M2.5", {}, x, y, fit=False))
    return p
