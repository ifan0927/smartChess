// Package protocol holds the wire types of the board <-> backend protocol v1.
// The specification is docs/protocol/README.md; keep both in sync.
package protocol

import (
	"encoding/json"
	"fmt"
	"math/bits"
	"regexp"
	"strconv"
)

// Version is the protocol major version served by this backend.
const Version = 1

// Occ is the occupancy bitmap: a1 = bit 0, b1 = bit 1, ... h8 = bit 63.
type Occ uint64

// StartOcc is the occupancy of the standard start position.
const StartOcc Occ = 0xffff00000000ffff

var occRe = regexp.MustCompile(`^0x[0-9a-f]{16}$`)

// MarshalText encodes the bitmap as "0x" plus 16 lowercase hex digits.
func (o Occ) MarshalText() ([]byte, error) {
	return []byte(fmt.Sprintf("0x%016x", uint64(o))), nil
}

// UnmarshalText decodes the protocol form of a bitmap.
func (o *Occ) UnmarshalText(b []byte) error {
	if !occRe.Match(b) {
		return fmt.Errorf("invalid occ %q", b)
	}
	v, err := strconv.ParseUint(string(b[2:]), 16, 64)
	*o = Occ(v)
	return err
}

// Has reports whether sq is occupied.
func (o Occ) Has(sq Square) bool { return o&sq.Bit() != 0 }

// Squares lists the occupied squares from a1 to h8.
func (o Occ) Squares() []Square {
	out := make([]Square, 0, bits.OnesCount64(uint64(o)))
	for v := uint64(o); v != 0; v &= v - 1 {
		out = append(out, Square(bits.TrailingZeros64(v)))
	}
	return out
}

// Rotate turns the board by 180 degrees: a1 becomes h8.
func (o Occ) Rotate() Occ { return Occ(bits.Reverse64(uint64(o))) }

// Square is a board square, a1 = 0 ... h8 = 63.
type Square uint8

// Rotate turns the board by 180 degrees: a1 becomes h8.
func (s Square) Rotate() Square { return 63 - s }

// Bit returns the occupancy bit of the square.
func (s Square) Bit() Occ { return 1 << s }

func (s Square) String() string {
	return string([]byte{'a' + byte(s%8), '1' + byte(s/8)})
}

// MarshalText encodes the square as "a1" ... "h8".
func (s Square) MarshalText() ([]byte, error) { return []byte(s.String()), nil }

// UnmarshalText decodes "a1" ... "h8".
func (s *Square) UnmarshalText(b []byte) error {
	if len(b) != 2 || b[0] < 'a' || b[0] > 'h' || b[1] < '1' || b[1] > '8' {
		return fmt.Errorf("invalid square %q", b)
	}
	*s = Square((b[1]-'1')*8 + b[0] - 'a')
	return nil
}

// Sensor operations.
const (
	Lift  = "lift"
	Place = "place"
)

// Event is one debounced sensor change.
type Event struct {
	Sq Square `json:"sq"`
	Op string `json:"op"`
	T  int64  `json:"t,omitempty"`
}

// Buttons, as named in Input.Src.
const (
	ButtonConfirm = "clock"  // the white button
	ButtonChoose  = "choose" // the black button
)

// Input is one button press or knob movement.
type Input struct {
	Src   string `json:"src"`
	Event string `json:"event"`
	Delta int    `json:"delta,omitempty"`
}

// Hello reasons.
const (
	ReasonBoot   = "boot"
	ReasonResync = "resync"
)

// HelloRequest is the body of POST /v1/hello.
type HelloRequest struct {
	Proto     int    `json:"proto"`
	FW        string `json:"fw"`
	VoicePack int    `json:"voice_pack"`
	BootID    string `json:"boot_id"`
	Occ       *Occ   `json:"occ"`
	Reason    string `json:"reason,omitempty"`
}

// ReportRequest is the body of POST /v1/report.
type ReportRequest struct {
	BootID   string  `json:"boot_id"`
	Seq      int64   `json:"seq"`
	Occ      *Occ    `json:"occ"`
	Events   []Event `json:"events"`
	Overflow bool    `json:"overflow,omitempty"`
	Input    *Input  `json:"input"`
}

var bootRe = regexp.MustCompile(`^[0-9a-f]{8,32}$`)

// MaxEvents bounds the events of one report. The firmware buffers at least 128.
const MaxEvents = 1024

// Validate checks everything except the protocol version, which has its own error code.
func (r *HelloRequest) Validate() error {
	switch {
	case !bootRe.MatchString(r.BootID):
		return fmt.Errorf("invalid boot_id")
	case r.Occ == nil:
		return fmt.Errorf("missing occ")
	case r.VoicePack < 1:
		return fmt.Errorf("invalid voice_pack")
	case r.Reason != "" && r.Reason != ReasonBoot && r.Reason != ReasonResync:
		return fmt.Errorf("invalid reason %q", r.Reason)
	}
	return nil
}

// Validate checks the request against the protocol.
func (r *ReportRequest) Validate() error {
	switch {
	case !bootRe.MatchString(r.BootID):
		return fmt.Errorf("invalid boot_id")
	case r.Seq < 1:
		return fmt.Errorf("invalid seq")
	case r.Occ == nil:
		return fmt.Errorf("missing occ")
	case r.Events == nil:
		return fmt.Errorf("missing events")
	case len(r.Events) > MaxEvents:
		return fmt.Errorf("too many events")
	}
	for _, e := range r.Events {
		if e.Op != Lift && e.Op != Place {
			return fmt.Errorf("invalid event op %q", e.Op)
		}
	}
	if in := r.Input; in != nil {
		press := in.Event == "press" || in.Event == "long"
		ok := (in.Src == ButtonConfirm || in.Src == ButtonChoose) && press ||
			(in.Src == "knob" && (press || in.Event == "rotate" && in.Delta != 0))
		if !ok {
			return fmt.Errorf("invalid input %s/%s", in.Src, in.Event)
		}
	}
	return nil
}

// Response is the 200 body of /hello and /report.
type Response struct {
	State  string `json:"state"`
	Commit bool   `json:"commit"`
	LEDs   []LED  `json:"leds"`
	Voice  []Clip `json:"voice,omitempty"`
	Anim   string `json:"anim,omitempty"`
	// AnimAt is the square that AnimCheck and AnimPromote are about.
	AnimAt   *Square   `json:"anim_at,omitempty"`
	Trail    *Trail    `json:"trail,omitempty"`
	PollMS   int       `json:"poll_ms,omitempty"`
	Game     *Game     `json:"game"`
	Settings *Settings `json:"settings,omitempty"`
}

// Response states.
const (
	StateMenu              = "menu"
	StateSetup             = "setup"
	StateChooseSide        = "choose_side"
	StateAwaitPlayer       = "await_player"
	StateOpponentThinking  = "opponent_thinking"
	StateAwaitOpponentSync = "await_opponent_sync"
	StateOutOfSync         = "out_of_sync"
	StatePromote           = "promote"
	StateGameOver          = "game_over"
	StateFreePlay          = "free_play"
)

// Built-in firmware animations.
const (
	AnimCelebrate = "celebrate"
	AnimThinking  = "thinking"
	AnimReady     = "ready"
	AnimStart     = "start"
	AnimCheck     = "check"
	AnimPromote   = "promote"
)

// LED effects. No effect means a steady light.
const (
	FXBlink   = "blink"
	FXBreathe = "breathe" // slowly brighter and darker
	FXGlow    = "glow"    // one soft second, then dark; again every 20 s
)

// Trail is a light that runs along some squares, on top of the LEDs.
type Trail struct {
	Path []Square `json:"path"`
	C    string   `json:"c"`
	// Times is how often it runs. 0 = for as long as this screen is shown.
	Times int `json:"times,omitempty"`
}

// LED is one lit square of the frame.
type LED struct {
	Sq Square `json:"sq"`
	C  string `json:"c"`
	FX string `json:"fx,omitempty"`
}

// Clip is one sound of the list, a key from docs/protocol/sounds.md.
type Clip struct {
	Sys string `json:"sys"`
}

// Game describes the current game for the board's offline takeover.
type Game struct {
	ID    string `json:"id"`
	FEN   string `json:"fen"`
	Side  string `json:"side"`
	Mode  string `json:"mode"`
	Level int    `json:"level"`
	// Flip means that white stands on the far side: a1 of the FEN is the board's h8.
	Flip bool `json:"flip,omitempty"`
}

// Settings are board settings stored by the firmware.
type Settings struct {
	Volume     int `json:"volume"`
	Brightness int `json:"brightness"`
}

// Error codes.
const (
	CodeBadRequest       = "bad_request"
	CodeUnauthorized     = "unauthorized"
	CodeStaleSeq         = "stale_seq"
	CodeNeedHello        = "need_hello"
	CodeProtoUnsupported = "proto_unsupported"
	CodeInternal         = "internal"
)

// Error is a protocol error with its HTTP status.
type Error struct {
	Status  int
	Code    string
	Message string
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }

// MarshalJSON encodes the error body of the protocol.
func (e *Error) MarshalJSON() ([]byte, error) {
	type body struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	return json.Marshal(map[string]body{"error": {e.Code, e.Message}})
}
