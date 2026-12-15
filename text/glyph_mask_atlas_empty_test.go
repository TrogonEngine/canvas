package text

import "testing"

func emptyMask(calls *int) func() ([]byte, int, int, float32, float32, error) {
	return func() ([]byte, int, int, float32, float32, error) {
		*calls++
		return nil, 0, 0, 0, 0, nil
	}
}

func TestGlyphMaskAtlas_RemembersEmptyGlyphs(t *testing.T) {
	atlas := NewGlyphMaskAtlasDefault()
	calls := 0
	for range 3 {
		region, err := atlas.GetOrRasterize(GlyphMaskKey{GlyphID: 3}, emptyMask(&calls))
		if err != nil || region != (GlyphMaskRegion{}) {
			t.Fatalf("an empty glyph = %+v, %v, want the zero region", region, err)
		}
	}
	if calls != 1 {
		t.Errorf("an empty glyph was rasterized %d times, want 1", calls)
	}
	if atlas.PageCount() != 0 {
		t.Errorf("an empty glyph uses %d pages, want 0", atlas.PageCount())
	}
}

// Empty glyphs count as entries, but evicting one leaves the pages alone, and
// resetting a page leaves the empty glyphs alone.
func TestGlyphMaskAtlas_EmptyGlyphsAreOnNoPage(t *testing.T) {
	config := DefaultGlyphMaskAtlasConfig()
	config.MaxEntries = 2
	atlas, err := NewGlyphMaskAtlas(config)
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	empty := func(id uint16) {
		t.Helper()
		if _, err := atlas.GetOrRasterize(GlyphMaskKey{GlyphID: id}, emptyMask(&calls)); err != nil {
			t.Fatal(err)
		}
	}
	solid := GlyphMaskKey{GlyphID: 100}
	empty(1)
	if _, err := atlas.Put(solid, []byte{255}, 1, 1, 0, 0); err != nil {
		t.Fatal(err)
	}
	empty(2) // evicts glyph 1
	if atlas.EntryCount() != 2 {
		t.Errorf("%d entries, want the limit of 2", atlas.EntryCount())
	}
	if page := atlas.pages[0]; page.entryCount != 1 {
		t.Errorf("the page has %d entries after an empty glyph was evicted, want 1", page.entryCount)
	}
	for range compactStaleFrames + 1 {
		atlas.AdvanceFrame()
	}
	if _, ok := atlas.Get(solid); ok {
		t.Error("the glyph of a stale page is still cached")
	}
	if empty(2); calls != 2 {
		t.Errorf("%d rasterizations, want 2: resetting a page dropped an empty glyph", calls)
	}
}
