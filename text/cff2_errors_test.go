package text

import (
	"bytes"
	"testing"
)

func TestCFF2RefusesBadTables(t *testing.T) {
	glyph := t2prog(1, byte(22))
	valid := cff2Parts{glyphs: [][]byte{glyph}}
	// topAt finds the operand of the only Top DICT operator op.
	topAt := func(data []byte, op ...byte) []byte {
		for i := 5; i < len(data); i += 5 + 1 {
			n := 1
			if data[i+5] == 12 {
				n = 2
			}
			if bytes.Equal(data[i+5:i+5+n], op) {
				return data[i+1 : i+5]
			}
			i += n - 1
		}
		t.Fatalf("no operator %v", op)
		return nil
	}
	far := []byte{0x7f, 0xff, 0xff, 0xff}
	negative := []byte{0xff, 0xff, 0xff, 0xff}
	for name, edit := range map[string]func([]byte) []byte{
		"nothing":            func([]byte) []byte { return nil },
		"CFF version":        func(d []byte) []byte { d[0] = 1; return d },
		"short header":       func(d []byte) []byte { d[2] = 4; return d },
		"huge Top DICT":      func(d []byte) []byte { d[3] = 255; return d },
		"reserved Top DICT":  func(d []byte) []byte { d[5] = 31; return d },
		"CharStrings far":    func(d []byte) []byte { copy(topAt(d, 17), far); return d },
		"CharStrings before": func(d []byte) []byte { copy(topAt(d, 17), negative); return d },
		"FDArray far":        func(d []byte) []byte { copy(topAt(d, 12, 36), far); return d },
		"FDArray before":     func(d []byte) []byte { copy(topAt(d, 12, 36), negative); return d },
		"vstore far":         func(d []byte) []byte { copy(topAt(d, 24), far); return d },
		"vstore before":      func(d []byte) []byte { copy(topAt(d, 24), negative); return d },
		"vstore in header":   func(d []byte) []byte { copy(topAt(d, 24), []byte{0, 0, 0, 0}); return d },
	} {
		if _, err := parseCFF2(edit(valid.build())); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	for name, p := range map[string]cff2Parts{
		"no glyphs":           {},
		"negative vsindex":    {glyphs: valid.glyphs, private: append(t2prog(-1), 22)},
		"subrs outside":       {glyphs: valid.glyphs, private: append(t2prog(30000), 19)},
		"reserved in Private": {glyphs: valid.glyphs, private: []byte{31}},
	} {
		if _, err := parseCFF2(p.build()); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	if f, err := parseCFF2(valid.build()); err != nil {
		t.Errorf("the unedited table: %v", err)
	} else if _, err := f.decode(1, nil); err == nil {
		t.Error("a glyph past the last was decoded")
	}
	for _, at := range [][]float64{nil, {1}, {-1, 0}, {1, 1 << 40}, {.5, 0}} {
		if _, err := parseCFF2Private(make([]byte, 8), at); err == nil {
			t.Errorf("Private DICT at %v was accepted", at)
		}
	}
}
