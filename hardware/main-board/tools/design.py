"""Single source of truth for the main board: parts, nets, placement.

Both the schematic and the PCB generator read this module, so they cannot drift.

Board coordinates (mm): origin at the top left corner seen from the component side,
x to the right, y downwards (KiCad convention). The dev board lies along the top,
antenna to the left, USB socket to the right.
"""

W, H = 90.0, 55.0        # largest size the enclosure allows

# Waveshare ESP32-S3-DEV-KIT-N16R8-M. From Waveshare's drawing: 63.30 x 25.40 mm, first
# pin 4.91 mm from the antenna end. The drawing has no row spacing; it measures 22.8 to
# 23.2 mm on the picture, so 22.86 (0.9 in). Measure the real board before ordering.
ROW = 22.86
PIN1_X, BOT_Y = 7.0, 31.4    # pin nearest the antenna, lower row (all routing hangs on it)
TOP_Y = BOT_Y - ROW
MODULE = (PIN1_X - 4.91, PIN1_X - 4.91 + 63.3, TOP_Y - 1.27, BOT_Y + 1.27)   # x0, x1, y0, y1

# Header pins, antenna end first. Lower row = the side with 3V3 and 5V.
LOWER = ["3V3", "3V3", "RST", "4", "5", "6", "7", "15", "16", "17", "18", "8", "3", "46",
         "9", "10", "11", "12", "13", "14", "5V", "G"]
UPPER = ["G", "TX", "RX", "1", "2", "42", "41", "40", "39", "38", "37", "36", "35", "0",
         "45", "48", "47", "21", "20", "19", "G", "G"]

GPIO = {"4": "BTN_WHITE", "5": "AMP_EN", "6": "I2S_DOUT", "7": "I2S_BCLK", "15": "I2S_LRCLK",
        "16": "SDA", "17": "SCL", "18": "LED_MCU", "8": "BTN_BLACK"}

# value -> (LCSC part number, manufacturer part number)
LCSC = {
    "USB-C": ("C165948", "TYPE-C-31-M-12"),
    "SMBJ5.0A": ("C19077558", "SMBJ5.0A"),
    "LM66100": ("C2869734", "LM66100DCKR"),
    "TLV1117LV33": ("C15578", "TLV1117LV33DCYR"),
    "MAX98357A": ("C910544", "MAX98357AETE+T"),
    "XH-8P": ("C157972", "B8B-XH-A(LF)(SN)"),
    "Terminal 2P": ("C474881", "KF301-5.0-2P"),
    "Socket 1x22": ("C7499337", "ZX-PM2.54-1-22PY"),
    "Red": ("C2286", "KT-0603R"),
    "5.1k": ("C23186", "0603WAF5101T5E"),
    "1k": ("C21190", "0603WAF1001T5E"),
    "330R": ("C23138", "0603WAF3300T5E"),
    "100nF": ("C14663", "CC0603KRX7R9BB104"),
    "22uF": ("C12891", "CL31A226KAHNNNE"),
}

FP = {
    "R": "Resistor_SMD:R_0603_1608Metric",
    "C": "Capacitor_SMD:C_0603_1608Metric",
    "CB": "Capacitor_SMD:C_1206_3216Metric",
    "LED": "LED_SMD:LED_0603_1608Metric",
    "TVS": "Diode_SMD:D_SMB",
    "USB": "Connector_USB:USB_C_Receptacle_HRO_TYPE-C-31-M-12",
    "IDEAL": "Package_TO_SOT_SMD:SOT-363_SC-70-6",
    "LDO": "Package_TO_SOT_SMD:SOT-223-3_TabPin2",
    "AMP": "Package_DFN_QFN:TQFN-16-1EP_3x3mm_P0.5mm_EP1.23x1.23mm",
    "XH": "Connector_JST:JST_XH_B8B-XH-A_1x08_P2.50mm_Vertical",
    "TERM": "TerminalBlock:TerminalBlock_MaiXu_MX126-5.0-02P_1x02_P5.00mm",
    "SOCK": "Connector_PinSocket_2.54mm:PinSocket_1x22_P2.54mm_Vertical",
    "HOLE": "MountingHole:MountingHole_3.2mm_M3",
}

SYM = {
    "R": "Device:R", "C": "Device:C", "CB": "Device:C", "LED": "Device:LED",
    "TVS": "Device:D_TVS", "USB": "Connector:USB_C_Receptacle_USB2.0_16P",
    "IDEAL": "Power_Management:LM66100DCK", "LDO": "Regulator_Linear:AMS1117-3.3",
    "AMP": "Audio:MAX98357A", "XH": "Connector_Generic:Conn_01x08",
    "TERM": "Connector_Generic:Conn_01x02", "SOCK": "Connector_Generic:Conn_01x22",
    "HOLE": "Mechanical:MountingHole",
}

# Same pinout as IN/OUT of the sensor strip (hardware/sensor-strip/README.md)
STRIP = ["+5V", "+5V", "GND", "LED_OUT", "GND", "SCL", "SDA", "+3V3"]
AUDIO = ("U3", "R6", "C6", "C7", "J5")     # leave these out for a board without sound


class Part:
    def __init__(self, ref, kind, value, nets, x, y, rot=0, fit=True):
        self.ref, self.kind, self.value, self.nets = ref, kind, value, nets
        self.x, self.y, self.rot, self.fit = x, y, rot, fit
        self.sym, self.fp = SYM[kind], FP[kind]


def pin_x(i):
    """x of header pin i (1 = antenna end)."""
    return PIN1_X + 2.54 * (i - 1)


def parts():
    p = []
    gnd = {n: "GND" for n in ("A1", "A12", "B1", "B12", "S1")}
    vbus = {n: "+5V" for n in ("A4", "A9", "B4", "B9")}
    p.append(Part("J1", "USB", "USB-C", {**gnd, **vbus, "A5": "CC1", "B5": "CC2"}, 86.35, 34.0, 90))
    p.append(Part("R1", "R", "5.1k", {"1": "CC1", "2": "GND"}, 78.6, 35.25, 180))
    p.append(Part("R2", "R", "5.1k", {"1": "CC2", "2": "GND"}, 78.6, 32.25, 180))
    p.append(Part("D1", "TVS", "SMBJ5.0A", {"1": "+5V", "2": "GND"}, 80.0, 25.5, 180))
    p.append(Part("C1", "CB", "22uF", {"1": "+5V", "2": "GND"}, 70.6, 28.5, 90))
    p.append(Part("C2", "CB", "22uF", {"1": "+5V", "2": "GND"}, 73.4, 28.5, 90))

    # Ideal diode: the dev board's own USB can never feed the rest of the board
    p.append(Part("U1", "IDEAL", "LM66100",
                  {"1": "+5V", "2": "GND", "3": "+5V_ESP", "6": "+5V_ESP"},
                  65.0, 36.0, 180))
    p.append(Part("C3", "C", "100nF", {"1": "+5V", "2": "GND"}, 68.6, 36.7))

    # 3.3 V for the 8 sensor strips (not for the dev board, it has its own)
    p.append(Part("U2", "LDO", "TLV1117LV33", {"1": "GND", "2": "+3V3", "3": "+5V"},
                  74.6, 44.2, 180))
    p.append(Part("C4", "CB", "22uF", {"1": "+5V", "2": "GND"}, 82.0, 41.6, 0))
    p.append(Part("C5", "CB", "22uF", {"1": "+3V3", "2": "GND"}, 72.0, 50.2, 0))
    p.append(Part("D2", "LED", "Red", {"1": "GND", "2": "LED_PWR"}, 81.1, 50.5, 180))
    p.append(Part("R3", "R", "1k", {"1": "+3V3", "2": "LED_PWR"}, 77.6, 50.5))

    p.append(Part("J2", "XH", "XH-8P", {str(i + 1): n for i, n in enumerate(STRIP)},
                  62.5, 48.6, 180))
    p.append(Part("R4", "R", "330R", {"1": "LED_MCU", "2": "LED_OUT"}, 55.0, 38.0, 270))

    def socket(ref, names, y, power):
        nets = {}
        for i, n in enumerate(names, 1):
            net = {"G": "GND", "5V": "+5V_ESP"}.get(n) if power else ("GND" if n == "G" else None)
            net = net or (GPIO.get(n) if power else None)
            if net:
                nets[str(i)] = net
        p.append(Part(ref, "SOCK", "Socket 1x22", nets, PIN1_X, y, 90))

    socket("J3", LOWER, BOT_Y, True)
    socket("J4", UPPER, TOP_Y, False)

    # Sound (optional): MAX98357A, gain pin open = 9 dB
    p.append(Part("U3", "AMP", "MAX98357A",
                  {"1": "I2S_DOUT", "3": "GND", "4": "AMP_SD", "7": "+5V", "8": "+5V",
                   "9": "SPK+", "10": "SPK-", "11": "GND", "14": "I2S_LRCLK", "15": "GND",
                   "16": "I2S_BCLK", "17": "GND"}, 23.0, 38.5))
    # The amplifier can be unpowered while the dev board runs from its own USB; the
    # datasheet asks for a series resistor on SD_MODE in that case.
    p.append(Part("R6", "R", "5.1k", {"1": "AMP_EN", "2": "AMP_SD"}, 17.16, 34.9, 270))
    p.append(Part("C6", "C", "100nF", {"1": "+5V", "2": "GND"}, 23.6, 42.6, 180))
    p.append(Part("C7", "CB", "22uF", {"1": "+5V", "2": "GND"}, 27.5, 42.2))
    p.append(Part("J5", "TERM", "Terminal 2P", {"1": "SPK+", "2": "SPK-"}, 33.9, 48.4))

    # Two push buttons, each with its own terminal: no shared ground wire to split.
    # Pressed = low, pull-ups are inside the ESP32. 1k limits static coming in on the wires.
    p.append(Part("R5", "R", "1k", {"1": "BTN_WHITE", "2": "BTN_WHITE_IN"}, 10.6, 42.0, 270))
    p.append(Part("J6", "TERM", "Terminal 2P", {"1": "BTN_WHITE_IN", "2": "GND"}, 10.6, 48.4))
    p.append(Part("R7", "R", "1k", {"1": "BTN_BLACK", "2": "BTN_BLACK_IN"}, 19.6, 42.0, 270))
    p.append(Part("J7", "TERM", "Terminal 2P", {"1": "BTN_BLACK_IN", "2": "GND"}, 22.25, 48.4))

    for i, (x, y) in enumerate(((3.5, 3.5), (86.5, 3.5), (3.5, 51.5), (86.5, 51.5))):
        p.append(Part(f"H{i+1}", "HOLE", "M3", {}, x, y, fit=False))
    return p
