// Package rules wraps the chess library with what a board that only senses occupancy
// needs: replaying a game, the occupancy of a position and the squares a move touches.
package rules

import (
	"fmt"
	"strings"

	"github.com/notnil/chess"

	"github.com/ifan0927/smartchess/backend/internal/protocol"
)

// Colors as used by the protocol.
const (
	White = "w"
	Black = "b"
)

// Other returns the opposite color.
func Other(color string) string {
	if color == White {
		return Black
	}
	return White
}

// Move is a legal move in a specific position.
type Move struct {
	UCI      string
	From, To protocol.Square
	// Capture is a normal capture (the captured piece stood on To).
	Capture bool
	// EnPassant means the captured pawn stood on Extra[0], not on To.
	EnPassant bool
	Castle    bool
	Promotion bool
	// Extra lists the touched squares besides From and To: the rook's from and to
	// squares for castling, the captured pawn for en passant.
	Extra []protocol.Square

	m *chess.Move
}

// Line is a game from the start position.
type Line struct {
	positions []*chess.Position
	moves     []Move
}

// Replay plays UCI moves from the start position.
func Replay(moves []string) (*Line, error) {
	l := &Line{positions: []*chess.Position{chess.StartingPosition()}}
	for i, u := range moves {
		if err := l.Play(u); err != nil {
			return nil, fmt.Errorf("move %d: %w", i+1, err)
		}
	}
	return l, nil
}

func (l *Line) pos() *chess.Position { return l.positions[len(l.positions)-1] }

// Play appends a UCI move, which must be legal.
func (l *Line) Play(uci string) error {
	p := l.pos()
	for _, m := range p.ValidMoves() {
		if m.String() == uci {
			l.positions = append(l.positions, p.Update(m))
			l.moves = append(l.moves, describe(p, m))
			return nil
		}
	}
	return fmt.Errorf("illegal move %q in %s", uci, l.FEN())
}

// At returns the game as it was after the first n moves. Playing on either
// one leaves the other unchanged.
func (l *Line) At(n int) *Line {
	return &Line{positions: l.positions[: n+1 : n+1], moves: l.moves[:n:n]}
}

// MoveAt returns move i, counted from 0.
func (l *Line) MoveAt(i int) Move { return l.moves[i] }

// Replaced returns the squares where position n has a piece that a later position m does
// not have there: the squares a player must put something on to go back from m to n.
func (l *Line) Replaced(n, m int) protocol.Occ {
	was, is := l.positions[n].Board(), l.positions[m].Board()
	var o protocol.Occ
	for sq, p := range was.SquareMap() {
		if is.Piece(sq) != p {
			o |= protocol.Square(sq).Bit()
		}
	}
	return o
}

// Len is the number of moves played.
func (l *Line) Len() int { return len(l.moves) }

// UCIMoves lists the moves played so far.
func (l *Line) UCIMoves() []string {
	out := make([]string, len(l.moves))
	for i, m := range l.moves {
		out[i] = m.UCI
	}
	return out
}

// FEN of the current position.
func (l *Line) FEN() string { return l.pos().String() }

// Turn is the side to move.
func (l *Line) Turn() string { return l.pos().Turn().String() }

// Occ is the occupancy of the current position.
func (l *Line) Occ() protocol.Occ { return occOf(l.pos()) }

// Legal lists the legal moves of the current position.
func (l *Line) Legal() []Move { return Legal(l.pos()) }

// After returns the occupancy after a legal move.
func (l *Line) After(m Move) protocol.Occ { return occOf(l.pos().Update(m.m)) }

// ColorAt returns the color of the piece on sq, or "" if the square is empty.
func (l *Line) ColorAt(sq protocol.Square) string {
	p := l.pos().Board().Piece(chess.Square(sq))
	if p == chess.NoPiece {
		return ""
	}
	return p.Color().String()
}

// King returns the king's square.
func (l *Line) King(color string) protocol.Square {
	for sq, p := range l.pos().Board().SquareMap() {
		if p.Type() == chess.King && p.Color().String() == color {
			return protocol.Square(sq)
		}
	}
	panic("rules: position without a king")
}

// InCheck reports whether the side to move is in check.
func (l *Line) InCheck() bool {
	return len(l.moves) > 0 && l.moves[len(l.moves)-1].m.HasTag(chess.Check)
}

// Path lists the squares a move or an attack passes, both ends included. A knight only has
// the two ends.
func Path(from, to protocol.Square) []protocol.Square {
	df, dr := int(to%8)-int(from%8), int(to/8)-int(from/8)
	n := max(abs(df), abs(dr))
	if n == 0 || df != 0 && dr != 0 && abs(df) != abs(dr) {
		return []protocol.Square{from, to}
	}
	out := make([]protocol.Square, 0, n+1)
	for i := range n + 1 {
		out = append(out, protocol.Square(int(from)+i*(df/n+8*(dr/n))))
	}
	return out
}

func abs(x int) int { return max(x, -x) }

// CheckPath is the path from a piece that gives check to the king, nil without check.
func (l *Line) CheckPath() []protocol.Square {
	if !l.InCheck() {
		return nil
	}
	king, b := l.King(l.Turn()), l.pos().Board()
	for sq := range protocol.Square(64) {
		p := b.Piece(chess.Square(sq))
		if p == chess.NoPiece || p.Color().String() == l.Turn() {
			continue
		}
		path := Path(sq, king)
		df, dr := int(king%8)-int(sq%8), int(king/8)-int(sq/8)
		straight, diagonal := df == 0 || dr == 0, abs(df) == abs(dr)
		hits := false
		switch p.Type() {
		case chess.Pawn:
			forward := 1
			if p.Color() == chess.Black {
				forward = -1
			}
			hits = abs(df) == 1 && dr == forward
		case chess.Knight:
			hits = abs(df*dr) == 2
		case chess.Bishop:
			hits = diagonal
		case chess.Rook:
			hits = straight
		case chess.Queen:
			hits = straight || diagonal
		}
		for _, between := range path[1 : len(path)-1] {
			hits = hits && b.Piece(chess.Square(between)) == chess.NoPiece
		}
		if hits {
			return path
		}
	}
	return nil
}

// SAN returns the moves in standard algebraic notation.
func (l *Line) SAN() []string {
	out := make([]string, len(l.moves))
	for i, m := range l.moves {
		out[i] = chess.AlgebraicNotation{}.Encode(l.positions[i], m.m)
	}
	return out
}

// Ends of a game decided by the position.
const (
	Checkmate    = "checkmate"
	Stalemate    = "stalemate"
	Insufficient = "insufficient_material"
	Repetition   = "threefold_repetition"
	FiftyMoves   = "fifty_moves"
)

// End returns why the game is over, or "" while it goes on. Threefold repetition and
// the fifty-move rule end the game automatically: nobody can claim a draw on the board.
func (l *Line) End() string {
	p := l.pos()
	if len(p.ValidMoves()) == 0 {
		if l.InCheck() {
			return Checkmate
		}
		return Stalemate
	}
	if insufficient(p) {
		return Insufficient
	}
	if p.HalfMoveClock() >= 100 {
		return FiftyMoves
	}
	key, n := repetitionKey(p), 0
	for _, q := range l.positions {
		if repetitionKey(q) == key {
			n++
		}
	}
	if n >= 3 {
		return Repetition
	}
	return ""
}

// repetitionKey is the FEN without clocks; the en passant square only counts when a
// capture is really possible.
func repetitionKey(p *chess.Position) string {
	f := strings.Fields(p.String())
	if f[3] != "-" {
		possible := false
		for _, m := range p.ValidMoves() {
			possible = possible || m.HasTag(chess.EnPassant)
		}
		if !possible {
			f[3] = "-"
		}
	}
	return strings.Join(f[:4], " ")
}

func insufficient(p *chess.Position) bool {
	minors, knights := 0, 0
	shades := [2]bool{}
	for sq, pc := range p.Board().SquareMap() {
		switch pc.Type() {
		case chess.King:
		case chess.Knight:
			minors++
			knights++
		case chess.Bishop:
			minors++
			shades[(int(sq)/8+int(sq)%8)%2] = true
		default:
			return false
		}
	}
	return minors <= 1 || knights == 0 && !(shades[0] && shades[1])
}

// Legal lists the legal moves of a position.
func Legal(p *chess.Position) []Move {
	valid := p.ValidMoves()
	out := make([]Move, 0, len(valid))
	for _, m := range valid {
		out = append(out, describe(p, m))
	}
	return out
}

func describe(p *chess.Position, m *chess.Move) Move {
	mv := Move{
		UCI: m.String(), From: protocol.Square(m.S1()), To: protocol.Square(m.S2()),
		EnPassant: m.HasTag(chess.EnPassant),
		Castle:    m.HasTag(chess.KingSideCastle) || m.HasTag(chess.QueenSideCastle),
		Promotion: m.Promo() != chess.NoPieceType,
		m:         m,
	}
	mv.Capture = !mv.EnPassant && p.Board().Piece(m.S2()) != chess.NoPiece
	rank := mv.From / 8 * 8
	switch {
	case mv.EnPassant:
		mv.Extra = []protocol.Square{rank + mv.To%8}
	case mv.Castle && mv.To > mv.From:
		mv.Extra = []protocol.Square{rank + 7, rank + 5}
	case mv.Castle:
		mv.Extra = []protocol.Square{rank, rank + 3}
	}
	return mv
}

func occOf(p *chess.Position) protocol.Occ {
	var o protocol.Occ
	for sq := range p.Board().SquareMap() {
		o |= protocol.Square(sq).Bit()
	}
	return o
}
