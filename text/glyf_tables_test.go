package text

import (
	"encoding/binary"
	"reflect"
	"testing"

	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/goregular"
)

// fontCollection joins two fonts into a TrueType collection.
func fontCollection(first, second []byte) []byte {
	const header = 20
	data := make([]byte, header, header+len(first)+len(second))
	copy(data, "ttcf")
	binary.BigEndian.PutUint32(data[4:], 0x00010000)
	binary.BigEndian.PutUint32(data[8:], 2)
	for i, font := range [][]byte{first, second} {
		start := len(data)
		binary.BigEndian.PutUint32(data[12+4*i:], uint32(start))
		data = append(data, font...)
		// The table offsets count from the start of the collection.
		for t := range int(binary.BigEndian.Uint16(font[4:])) {
			offset := data[start+12+16*t+8:]
			binary.BigEndian.PutUint32(offset, binary.BigEndian.Uint32(offset)+uint32(start))
		}
	}
	return data
}

// A parsed font gives the contours that ParseGlyfContours reads from its data.
func TestParsedGlyfContoursMatchesParseGlyfContours(t *testing.T) {
	font := loadGoRegularFont(t)
	for gid := range font.NumGlyphs() {
		want, wantErr := ParseGlyfContours(goregular.TTF, GlyphID(gid))
		got, err := parsedGlyfContours(font, goregular.TTF, GlyphID(gid))
		if (err == nil) != (wantErr == nil) || !reflect.DeepEqual(got, want) {
			t.Fatalf("glyph %d: contours differ (errors %v and %v)", gid, err, wantErr)
		}
	}
}

// Extracting an outline does not read the table directory again.
func TestParsedGlyfContoursOfEmptyGlyphDoesNotAllocate(t *testing.T) {
	font := loadGoRegularFont(t)
	space := GlyphID(font.GlyphIndex(' '))
	if n := testing.AllocsPerRun(10, func() { _, _ = parsedGlyfContours(font, goregular.TTF, space) }); n != 0 {
		t.Errorf("contours of a space: %v allocations, want 0", n)
	}
}

// The second font of a collection has its own outlines, not those of the first.
func TestOutlineOfSecondFontInCollection(t *testing.T) {
	outline := func(data []byte, index int) *GlyphOutline {
		t.Helper()
		source, err := NewFontSource(data, WithCollectionIndex(index))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = source.Close() })
		gid := GlyphID(source.Parsed().GlyphIndex('A'))
		if gid == 0 {
			t.Fatal("the font has no A")
		}
		o, err := NewOutlineExtractor().ExtractOutline(source.Parsed(), gid, 32)
		if err != nil {
			t.Fatal(err)
		}
		return o
	}
	want := outline(gobold.TTF, 0)
	if got := outline(fontCollection(goregular.TTF, gobold.TTF), 1); !reflect.DeepEqual(got.Segments, want.Segments) {
		t.Error("A of the second font does not have the outline it has outside the collection")
	}
}
