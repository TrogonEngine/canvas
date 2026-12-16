package text

import (
	"encoding/binary"
	"math"
	"slices"
	"strings"
	"testing"
)

func cff2IndexForTest(objects ...[]byte) []byte {
	if len(objects) == 0 {
		return make([]byte, 4)
	}
	index := cffIndexForTest(objects, 2)
	return append([]byte{0, 0}, index...) // a 32-bit count
}

// cff2Store varies along one axis. Its first data has one region that peaks
// at the axis' maximum, its second adds one that peaks at the minimum.
func cff2Store() []byte {
	u16 := func(v ...int) (b []byte) {
		for _, x := range v {
			b = binary.BigEndian.AppendUint16(b, uint16(x))
		}
		return b
	}
	store := u16(1, 0, 16, 2, 0, 32, 0, 40) // format, regions at 16, data at 32 and 40
	store = append(store, u16(1, 2, 0, 16384, 16384, -16384, -16384, 0)...)
	store = append(store, u16(0, 0, 1, 0)...)
	store = append(store, u16(0, 0, 2, 0, 1)...)
	return append(u16(len(store)), store...)
}

type cff2Parts struct {
	glyphs, globals, locals [][]byte
	private                 []byte
	fdSelect                []byte // nil for one Font DICT
	fds                     int
	noStore                 bool
}

// build lays the table out with 5-byte offsets, so that the sizes do not
// depend on the values.
func (p cff2Parts) build() []byte {
	fds := max(p.fds, 1)
	op := func(v int, op ...byte) []byte { return append(cffLong(v), op...) }
	topLen := 6 + 7
	if !p.noStore {
		topLen += 6
	}
	if p.fdSelect != nil {
		topLen += 7
	}
	pos := 5 + topLen
	var body []byte
	put := func(b []byte) int {
		at := pos + len(body)
		body = append(body, b...)
		return at
	}
	put(cff2IndexForTest(p.globals...))
	chars := put(cff2IndexForTest(p.glyphs...))
	private := slices.Clone(p.private)
	if p.locals != nil {
		private = append(private, op(len(p.private)+6, 19)...)
	}
	privateAt := put(private)
	if p.locals != nil {
		put(cff2IndexForTest(p.locals...))
	}
	dict := append(append(cffLong(len(private)), cffLong(privateAt)...), 18)
	dicts := make([][]byte, fds)
	for i := range dicts {
		dicts[i] = dict
	}
	fdArray := put(cff2IndexForTest(dicts...))
	top := append(op(chars, 17), op(fdArray, 12, 36)...)
	if p.fdSelect != nil {
		top = append(top, op(put(p.fdSelect), 12, 37)...)
	}
	if !p.noStore {
		top = append(top, op(put(cff2Store()), 24)...)
	}
	out := append([]byte{2, 0, 5, byte(len(top) >> 8), byte(len(top))}, top...)
	return append(out, body...)
}

func points(t *testing.T, f *cffFont, gid uint16, coord int16) []OutlinePoint {
	t.Helper()
	r, err := f.decode(gid, []int16{coord})
	if err != nil {
		t.Fatalf("glyph %d at %d: %v", gid, coord, err)
	}
	out := make([]OutlinePoint, 0, len(r.segments))
	for _, s := range r.segments {
		out = append(out, s.Points[segPointCount(s.Op)-1])
	}
	return out
}

func TestCFF2Blend(t *testing.T) {
	const vsindex, blend = 15, 16
	parts := cff2Parts{
		glyphs: [][]byte{
			{}, // an empty program is an empty glyph
			// Two values, each with one delta: (100, 200) + (50, -20).
			t2prog(100, 200, 50, -20, 2, byte(blend), byte(21), 10, 0, byte(5)),
			// The second data has two deltas a value.
			t2prog(1, byte(vsindex), 100, 60, -30, 1, byte(blend), byte(22)),
			// A subroutine ends without return, one in the other.
			t2prog(0, 0, byte(21), -107, byte(29), 7, byte(6)),
		},
		globals: [][]byte{t2prog(-107, byte(10), 5, byte(6))},
		locals:  [][]byte{t2prog(40, 8, 1, byte(blend), byte(7))},
	}
	f, err := parseCFF2(parts.build())
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		gid   uint16
		coord int16
		want  []OutlinePoint
	}{
		{0, 0, nil},
		{1, 0, []OutlinePoint{{100, 200}, {110, 200}}},
		{1, 16384, []OutlinePoint{{150, 180}, {160, 180}}},
		{1, 8192, []OutlinePoint{{125, 190}, {135, 190}}},
		{1, -16384, []OutlinePoint{{100, 200}, {110, 200}}},
		{2, 16384, []OutlinePoint{{160, 0}}},
		{2, -8192, []OutlinePoint{{85, 0}}},
		{3, 16384, []OutlinePoint{{0, 0}, {0, 48}, {5, 48}, {12, 48}}},
	} {
		if got := points(t, f, c.gid, c.coord); !slices.Equal(got, c.want) {
			t.Errorf("glyph %d at %d: %v, want %v", c.gid, c.coord, got, c.want)
		}
	}
	// No coordinates at all draws the default instance.
	if r, err := f.decode(1, nil); err != nil || r.segments[0].Points[0] != (OutlinePoint{100, 200}) {
		t.Errorf("default instance: %v, %v", r.segments, err)
	}
}

// The Private DICT names the variation data charstrings start with, and its
// hint values may be blends.
func TestCFF2PrivateVSIndex(t *testing.T) {
	private := append(t2prog(1), 22)
	private = append(private, t2prog(-12, 4, -4, 1)...)
	private = append(private, 23, 6) // blend, BlueValues
	f, err := parseCFF2(cff2Parts{
		glyphs: [][]byte{t2prog(10, 20, 30, 1, byte(16), byte(22))}, private: private,
	}.build())
	if err != nil {
		t.Fatal(err)
	}
	if got := points(t, f, 0, -16384); got[0].X != 40 {
		t.Errorf("x = %v, want 40 from the second delta", got[0].X)
	}
}

func TestCFF2FDSelect(t *testing.T) {
	glyph := t2prog(1, byte(22))
	for name, sel := range map[string][]byte{
		"format 0": {0, 0, 1, 1},
		"format 3": {3, 0, 2, 0, 0, 0, 0, 1, 1, 0, 3},
		"format 4": {4, 0, 0, 0, 2, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1, 0, 1, 0, 0, 0, 3},
	} {
		f, err := parseCFF2(cff2Parts{glyphs: [][]byte{glyph, glyph, glyph}, fds: 2, fdSelect: sel}.build())
		if err != nil {
			t.Errorf("%s: %v", name, err)
		} else if !slices.Equal(f.fdSelect, []uint16{0, 1, 1}) {
			t.Errorf("%s: %v", name, f.fdSelect)
		}
	}
	for name, sel := range map[string][]byte{
		"no ranges":       {4, 0, 0, 0, 0, 0, 0, 0, 3},
		"too many ranges": {4, 255, 255, 255, 255, 0, 0, 0, 0},
		"late start":      {4, 0, 0, 0, 1, 0, 0, 0, 1, 0, 0, 0, 0, 0, 3},
		"unknown FD":      {4, 0, 0, 0, 1, 0, 0, 0, 0, 0, 2, 0, 0, 0, 3},
		"short sentinel":  {4, 0, 0, 0, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 2},
		"past the glyphs": {4, 0, 0, 0, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 4},
		"empty range":     {4, 0, 0, 0, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0},
		"unknown format":  {9, 0, 0},
	} {
		if _, err := parseCFF2FDSelectForTest(sel); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	if _, err := parseCFF2(cff2Parts{glyphs: [][]byte{glyph}, fds: 2}.build()); err == nil {
		t.Error("two Font DICTs without FDSelect were accepted")
	}
}

func parseCFF2FDSelectForTest(sel []byte) ([]uint16, error) {
	glyph := t2prog(1, byte(22))
	f, err := parseCFF2(cff2Parts{glyphs: [][]byte{glyph, glyph, glyph}, fds: 2, fdSelect: sel}.build())
	if err != nil {
		return nil, err
	}
	return f.fdSelect, nil
}

func TestCFF2RefusesBadPrograms(t *testing.T) {
	for name, c := range map[string]struct {
		glyph   []byte
		noStore bool
		want    string
	}{
		"endchar":             {t2prog(byte(14)), false, "not in CFF2"},
		"return":              {t2prog(byte(11)), false, "not in CFF2"},
		"arithmetic":          {t2prog(1, 2, byte(12), byte(10)), false, "not in CFF2"},
		"a width":             {t2prog(500, 1, byte(22)), false, "want 1 operand"},
		"blend without store": {t2prog(1, 1, 1, byte(16), byte(22)), true, "vsindex 0 out of range"},
		"blend underflow":     {t2prog(1, 2, byte(16)), false, "underflow"},
		"negative blend":      {t2prog(1, -1, byte(16)), false, "underflow"},
		"huge blend":          {t2prog(1, 32767, byte(16)), false, "underflow"},
		"fractional blend":    {t2prog([]byte{255, 0, 1, 0x80, 0}, byte(16)), false, "not an integer"},
		"empty blend":         {t2prog(byte(16)), false, "underflow"},
		"unknown vsindex":     {t2prog(2, byte(15)), false, "out of range"},
		"stack overflow":      {slices.Repeat([]byte{139}, cff2MaxStack+1), false, "overflow"},
	} {
		f, err := parseCFF2(cff2Parts{glyphs: [][]byte{c.glyph}, noStore: c.noStore}.build())
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if _, err := f.decode(0, nil); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
	}
	// CFF1 has neither operator.
	for _, op := range []byte{15, 16} {
		if _, err := decodeType2(t2prog(1, op, byte(14)), nil, nil, 0); err == nil {
			t.Errorf("CFF1 ran operator %d", op)
		}
	}
}

func cff2FontForTest() *ownParsedFont {
	return &ownParsedFont{upem: 1000, numGlyphs: 2, rawData: []byte{0}, tables: map[string][]byte{"CFF2": cff2Parts{
		glyphs: [][]byte{{}, t2prog(100, 200, 50, -20, 2, byte(16), byte(21), 100, byte(6), 100, byte(7))},
	}.build()}}
}

func TestCFF2Outline(t *testing.T) {
	f := cff2FontForTest()
	// One weight axis from 100 to 900.
	f.fvarOnce.Do(func() {
		f.fvarAxes = []fvarAxis{{Tag: [4]byte{'w', 'g', 'h', 't'}, MinValue: 100, DefaultValue: 100, MaxValue: 900}}
	})
	e := NewOutlineExtractor()
	first := func(v ...FontVariation) OutlinePoint {
		t.Helper()
		o, err := e.ExtractOutlineHintedVar(f, 1, 100, HintingNone, v)
		if err != nil || o == nil || len(o.Segments) != 3 {
			t.Fatalf("outline %+v, %v", o, err)
		}
		return o.Segments[0].Points[0]
	}
	if got := first(); got != (OutlinePoint{10, -20}) {
		t.Errorf("default: %v", got)
	}
	if got := first(NewFontVariation("wght", 900)); got != (OutlinePoint{15, -18}) {
		t.Errorf("900: %v", got)
	}
	if got := first(NewFontVariation("wght", 500)); got != (OutlinePoint{12.5, -19}) {
		t.Errorf("500: %v", got)
	}
	if b := f.GlyphBounds(1, 100); math.Abs(b.MinX-10) > 1e-6 || math.Abs(b.MaxX-20) > 1e-6 || math.Abs(b.MinY+30) > 1e-6 {
		t.Errorf("bounds %+v", b)
	}
	if o, err := e.ExtractOutlineHintedVar(f, 1, 100, HintingVertical, []FontVariation{NewFontVariation("wght", 900)}); err != nil || len(o.Segments) != 3 {
		t.Errorf("hinted: %+v, %v", o, err)
	}
	f = cff2FontForTest()
	f.numGlyphs = 3
	if _, err := e.ExtractOutline(f, 1, 10); err == nil || !strings.Contains(err.Error(), "CFF2") {
		t.Errorf("glyph count mismatch: %v", err)
	}
}

// Cantarell's l is a stem with a tail: heavier weights widen it.
func TestCFF2Font(t *testing.T) {
	source, err := NewFontSourceFromFile("testdata/cantarell_vf_trimmed.ttf")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = source.Close() }()
	gid := GlyphID(source.Parsed().GlyphIndex('l'))
	var last float64
	for _, weight := range []float32{100, 400, 800} {
		o, err := NewOutlineExtractor().ExtractOutlineHintedVar(source.Parsed(), gid, 1000, HintingNone,
			[]FontVariation{NewFontVariation("wght", weight)})
		if err != nil {
			t.Fatal(err)
		}
		width := o.Bounds.MaxX - o.Bounds.MinX
		if width <= last || o.Bounds.MinX < 0 || o.Bounds.MaxX > float64(o.Advance)+10 {
			t.Errorf("weight %v: bounds %+v in an advance of %v, width before %v", weight, o.Bounds, o.Advance, last)
		}
		last = width
	}
}

func FuzzCFF2(f *testing.F) {
	f.Add(cff2FontForTest().tables["CFF2"])
	f.Add(cff2Parts{
		glyphs: [][]byte{t2prog(1, byte(22)), t2prog(-107, byte(10))}, locals: [][]byte{t2prog(1, byte(15))}, fds: 2,
		fdSelect: []byte{4, 0, 0, 0, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 2},
	}.build())
	f.Fuzz(func(t *testing.T, data []byte) {
		font, err := parseCFF2(data)
		if err != nil {
			return
		}
		for gid := range min(len(font.charStrings), 8) {
			r, err := font.decode(uint16(gid), []int16{9000})
			if err != nil {
				continue
			}
			for _, s := range r.segments {
				for _, p := range s.Points {
					if math.IsNaN(float64(p.X)) || math.IsInf(float64(p.Y), 0) {
						t.Fatalf("glyph %d: %v", gid, s)
					}
				}
			}
		}
	})
}

// Every cut of a table is refused or read without a panic.
func TestCFF2Truncated(t *testing.T) {
	whole := cff2FontForTest().tables["CFF2"]
	for n := range whole {
		if f, err := parseCFF2(whole[:n]); err == nil {
			t.Errorf("%d of %d bytes were accepted: %d glyphs", n, len(whole), len(f.charStrings))
		}
	}
}
