package text

import (
	"encoding/binary"
	"reflect"
	"sync"
	"testing"

	"golang.org/x/image/font/gofont/goregular"
)

// coverage1 is a Coverage table in format 1.
func coverage1(glyphs ...uint16) []byte {
	data := binary.BigEndian.AppendUint16([]byte{0, 1}, uint16(len(glyphs)))
	for _, g := range glyphs {
		data = binary.BigEndian.AppendUint16(data, g)
	}
	return data
}

func TestOTDecodedDecodesATableOnce(t *testing.T) {
	var d otDecoded
	data := append(coverage1(3, 7), coverage1(9)...)
	first, second := d.coverage(data), d.coverage(data[8:])
	if d.coverage(data) != first || d.coverage(data[8:]) != second {
		t.Error("a Coverage table was decoded again")
	}
	if _, ok := first.contains(7); !ok {
		t.Error("the first table does not cover glyph 7")
	}
	if _, ok := second.contains(7); ok {
		t.Error("the second table covers a glyph of the first")
	}
	classes := []byte{0, 1, 0, 3, 0, 1, 0, 2} // format 1: glyph 3 is in class 2
	if c := d.classDef(classes); c.classOf(3) != 2 || d.classDef(classes) != c {
		t.Error("a ClassDef table was wrong or decoded again")
	}
	unknown := []byte{0, 9, 0, 0}
	for range 2 {
		if d.coverage(nil) != nil || d.classDef(nil) != nil || d.coverage(unknown) != nil || d.classDef(unknown) != nil {
			t.Error("a malformed table was not nil")
		}
	}
}

// A table that says it is longer than the font data must not crash shaping.
func TestTruncatedLayoutTablesAreIgnored(t *testing.T) {
	for format := byte(1); format <= 2; format++ {
		if cov := parseCoverage([]byte{0, format, 0, 9}); cov != nil {
			t.Errorf("truncated Coverage format %d is a typed nil", format)
		}
		if cd := parseClassDef([]byte{0, format, 0, 9, 0, 9}); cd != nil {
			t.Errorf("truncated ClassDef format %d is a typed nil", format)
		}
	}
	glyphs := []shapingGlyph{{gid: 5}}
	// A single substitution whose Coverage table promises 9 glyphs.
	subst := []byte{0, 1, 0, 6, 0, 1, 0, 1, 0, 9}
	if st, ok := new(otDecoded).prepareGSUBSubtable(1, subst); ok {
		got := applySingleSubst(st.data, st.cov, glyphs)
		t.Errorf("a truncated substitution gave glyph %d, want 5 unchanged", got[0].gid)
	}
}

// One shaper may serve several goroutines, which share the decoded tables.
func TestOwnShaperSharesDecodedTables(t *testing.T) {
	source, err := NewFontSource(goregular.TTF)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = source.Close() }()
	want := NewOwnShaper().Shape("AVATAR office", source.Face(16))
	shaper := NewOwnShaper()
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 20 {
				if got := shaper.Shape("AVATAR office", source.Face(16)); !reflect.DeepEqual(got, want) {
					t.Error("shaping with shared tables gave other glyphs")
					return
				}
			}
		})
	}
	wg.Wait()
}
