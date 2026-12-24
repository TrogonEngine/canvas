package clip

import (
	"bytes"
	"fmt"
	"math/rand/v2"
	"sync"
	"testing"

	"github.com/trogonengine/canvas/internal/image"
)

// The reference* functions are the plain per-pixel versions that the clip code
// started from. The faster code has to produce the same bytes.

func referenceMask(cs *ClipStack) CoverageMask {
	bounds := cs.bounds
	mask := CoverageMask{
		Width:   int(bounds.W + 0.5),
		Height:  int(bounds.H + 0.5),
		OriginX: int(bounds.X),
		OriginY: int(bounds.Y),
	}
	if mask.Width > 0 && mask.Height > 0 {
		mask.Pixels = make([]uint8, mask.Width*mask.Height)
		for py := 0; py < mask.Height; py++ {
			for px := 0; px < mask.Width; px++ {
				mask.Pixels[py*mask.Width+px] = cs.Coverage(
					float64(mask.OriginX+px)+0.5,
					float64(mask.OriginY+py)+0.5,
				)
			}
		}
	}
	return mask
}

func referenceRasterizePath(mc *MaskClipper, mask *image.ImageBuf, verbs []PathVerb, coords []float64, antiAlias bool) {
	subpaths := mc.flattenPath(verbs, coords)
	// Build edge list for scanline rasterization
	edges := make([]edge, 0)
	for _, points := range subpaths {
		if len(points) < 2 {
			continue
		}
		for i := 0; i < len(points)-1; i++ {
			p0 := points[i]
			p1 := points[i+1]

			// Skip horizontal edges
			if p1.Y == p0.Y {
				continue
			}

			edges = append(edges, mc.makeEdge(p0, p1))
		}
	}

	if len(edges) == 0 {
		return
	}

	coverage := make([]uint16, mask.Width())
	for y := 0; y < mask.Height(); y++ {
		if antiAlias {
			referenceScanlineAA(mc, mask, edges, y, coverage)
		} else {
			referenceScanline(mc, mask, edges, y)
		}
	}
}

func referenceScanlineAA(mc *MaskClipper, mask *image.ImageBuf, edges []edge, y int, coverage []uint16) {
	width := mask.Width()
	// Accumulate coverage from 4 sub-scanlines (each contributes 0-255/4).
	clear(coverage)

	subOffsets := [4]float64{0.125, 0.375, 0.625, 0.875}
	for _, off := range subOffsets {
		scanY := float64(y) + off

		// Find edge intersections at this sub-scanline.
		intersections := []intersection(nil)
		for _, e := range edges {
			if e.y0 <= scanY && scanY < e.y1 {
				t := (scanY - e.y0) / (e.y1 - e.y0)
				x := e.x0 + t*(e.x1-e.x0)
				intersections = append(intersections, intersection{x: x, dir: e.dir})
			}
		}
		if len(intersections) == 0 {
			continue
		}
		sortIntersections(intersections)

		// Fill spans with fractional edge coverage.
		for _, s := range appendSpans(nil, intersections, mc.rule) {
			// Only the part of the span on the mask counts.
			x1 := max(s.x1, 0)
			x2 := min(s.x2, float64(width))
			if !(x1 < x2) {
				continue
			}

			px1 := int(x1)
			px2 := int(x2)
			if px1 < 0 {
				px1 = 0
			}
			if px2 >= width {
				px2 = width - 1
			}

			if px1 == px2 {
				// Single pixel span — coverage = span width.
				frac := x2 - x1
				if frac > 1.0 {
					frac = 1.0
				}
				coverage[px1] += uint16(frac * 64) // 64 = 255/4 ≈ per-subsample max
				continue
			}

			// Left edge pixel: fractional coverage.
			if px1 >= 0 && px1 < width {
				leftFrac := 1.0 - (x1 - float64(px1))
				if leftFrac > 1.0 {
					leftFrac = 1.0
				}
				if leftFrac < 0 {
					leftFrac = 0
				}
				coverage[px1] += uint16(leftFrac * 64)
			}

			// Interior pixels: full coverage for this subsample.
			for x := px1 + 1; x < px2; x++ {
				if x >= 0 && x < width {
					coverage[x] += 64 // 255/4
				}
			}

			// Right edge pixel: fractional coverage.
			if px2 >= 0 && px2 < width && px2 > px1 {
				rightFrac := x2 - float64(px2)
				if rightFrac > 1.0 {
					rightFrac = 1.0
				}
				if rightFrac < 0 {
					rightFrac = 0
				}
				coverage[px2] += uint16(rightFrac * 64)
			}
		}
	}

	// Write accumulated coverage to mask.
	for x := 0; x < width; x++ {
		if coverage[x] > 0 {
			c := coverage[x]
			if c > 255 {
				c = 255
			}
			_ = mask.SetRGBA(x, y, byte(c), byte(c), byte(c), byte(c))
		}
	}
}

func referenceScanline(mc *MaskClipper, mask *image.ImageBuf, edges []edge, y int) {
	scanY := float64(y) + 0.5

	// Find edges that intersect this scanline
	intersections := []intersection(nil)
	for _, e := range edges {
		if e.y0 <= scanY && scanY < e.y1 {
			// Compute x intersection
			t := (scanY - e.y0) / (e.y1 - e.y0)
			x := e.x0 + t*(e.x1-e.x0)
			intersections = append(intersections, intersection{x: x, dir: e.dir})
		}
	}

	if len(intersections) == 0 {
		return
	}

	// Sort intersections
	sortIntersections(intersections)

	for _, s := range appendSpans(nil, intersections, mc.rule) {
		x1 := s.x1
		x2 := s.x2
		if x2 < 0 {
			continue // left of the mask
		}

		// Convert to pixel coordinates
		px1 := int(x1)
		px2 := int(x2)

		// Clamp to mask bounds
		if px1 < 0 {
			px1 = 0
		}
		if px2 >= mask.Width() {
			px2 = mask.Width() - 1
		}

		// Fill pixels
		for x := px1; x <= px2; x++ {
			_ = mask.SetRGBA(x, y, 255, 255, 255, 255)
		}
	}
}

func rectPath(x, y, w, h float64) ([]PathVerb, []float64) {
	return []PathVerb{VerbMoveTo, VerbLineTo, VerbLineTo, VerbLineTo, VerbClose},
		[]float64{x, y, x + w, y, x + w, y + h, x, y + h}
}

// randomCoord is mostly on or near a w-wide canvas, often on a whole, half or
// barely-off-half pixel, and sometimes far outside.
func randomCoord(r *rand.Rand, w float64) float64 {
	v := r.Float64()*w*1.4 - w*0.2
	switch r.IntN(8) {
	case 0, 1:
		return float64(int(v))
	case 2:
		return float64(int(v)) + 0.5
	case 3:
		return float64(int(v)) + 0.5 + (r.Float64()-0.5)*1e-13
	case 4:
		return v * 50
	}
	return v
}

func randomRect(r *rand.Rand) Rect {
	x, y := randomCoord(r, 90), randomCoord(r, 70)
	switch r.IntN(6) {
	case 0: // thinner than a pixel
		return NewRect(x, y, r.Float64()*1.5, r.Float64()*40)
	case 1: // larger than the canvas
		return NewRect(-r.Float64()*30, -r.Float64()*30, 150+r.Float64()*1e4, 150+r.Float64()*1e4)
	}
	return NewRect(x, y, r.Float64()*100, r.Float64()*80)
}

func randomPath(r *rand.Rand) (verbs []PathVerb, coords []float64) {
	if r.IntN(3) == 0 {
		q := randomRect(r)
		return rectPath(q.X, q.Y, q.W, q.H)
	}
	add := func(v PathVerb, points int) {
		verbs = append(verbs, v)
		for range points {
			coords = append(coords, randomCoord(r, 90), randomCoord(r, 70))
		}
	}
	for range 1 + r.IntN(3) {
		add(VerbMoveTo, 1)
		for range r.IntN(7) {
			switch r.IntN(4) {
			case 0:
				add(VerbQuadTo, 2)
			case 1:
				add(VerbCubicTo, 3)
			default:
				add(VerbLineTo, 1)
			}
		}
		if r.IntN(2) == 0 {
			add(VerbClose, 0)
		}
	}
	return verbs, coords
}

func TestPathMaskMatchesReference(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for i := range 6000 {
		bounds := NewRect(randomCoord(r, 20), randomCoord(r, 20), 0.5+r.Float64()*90, 0.5+r.Float64()*70)
		if r.IntN(2) == 0 {
			bounds = NewRect(0, 0, 90, 70)
		}
		verbs, coords := randomPath(r)
		antiAlias := r.IntN(4) != 0
		rule := FillRule(r.IntN(2))
		got, err := NewMaskClipperWithRule(verbs, coords, bounds, antiAlias, rule)
		if err != nil {
			t.Fatal(err)
		}
		want, err := image.NewImageBuf(int(bounds.W+0.5), int(bounds.H+0.5), image.FormatGray8)
		if err != nil {
			t.Fatal(err)
		}
		referenceRasterizePath(got, want, verbs, coords, antiAlias)
		if !bytes.Equal(got.Mask().Data(), want.Data()) {
			t.Fatalf("path %d (aa %v, rule %v, bounds %v): mask differs from the reference\n%v\n%v",
				i, antiAlias, rule, bounds, verbs, coords)
		}
		for range 50 {
			x, y := r.IntN(want.Width()+4)-2, r.IntN(want.Height()+4)-2
			c := uint8(0)
			if x >= 0 && y >= 0 && x < want.Width() && y < want.Height() {
				c = want.RowBytes(y)[x]
			}
			// The middle of a pixel, as bounds.X+x can round into the previous one.
			if g := got.Coverage(bounds.X+float64(x)+0.5, bounds.Y+float64(y)+0.5); g != c {
				t.Fatalf("path %d: coverage at %d,%d is %d, want %d", i, x, y, g, c)
			}
		}
	}
}

// pushRandom pushes one random clip.
func pushRandom(r *rand.Rand, cs *ClipStack) {
	switch r.IntN(6) {
	case 0:
		cs.PushRect(randomRect(r))
	case 1:
		cs.PushRect(NewRect(-10, -10, 1e5, 1e5)) // cuts nothing off
	case 2, 3:
		radius := []float64{1e-9, 0.3, 0.7, 1, 8.5, 1e9}[r.IntN(6)]
		if r.IntN(2) == 0 {
			radius = r.Float64() * 40
		}
		cs.PushRRect(randomRect(r), radius)
	default:
		verbs, coords := randomPath(r)
		// An empty clip refuses further paths, and then the stack is unchanged.
		_ = cs.PushPathWithRule(verbs, coords, r.IntN(4) != 0, FillRule(r.IntN(2)))
	}
}

// pushNested pushes clips that mostly lie inside one another.
func pushNested(r *rand.Rand, cs *ClipStack) error {
	box := NewRect(r.Float64()*6-2, r.Float64()*6-2, 86+r.Float64()*6, 66+r.Float64()*6)
	for range 2 + r.IntN(2) {
		if r.IntN(3) == 0 && box.X <= 0 && box.Y <= 0 {
			cs.PushRRect(NewRect(0, 0, 90, 70), r.Float64()*12)
		} else if err := pushRectPath(cs, box); err != nil {
			return err
		}
		d := r.Float64() * 8
		if r.IntN(2) == 0 {
			d /= 8 // close enough to overlap the soft edge
		}
		box = NewRect(box.X+d, box.Y+d, box.W-2*d, box.H-2*d)
	}
	return nil
}

func checkMask(cs *ClipStack) error {
	if cs.IsRectOnly() {
		if got := cs.RasterizedMask(); got.Pixels != nil {
			return fmt.Errorf("rectangle-only stack has a mask")
		}
		return nil
	}
	got, want := cs.RasterizedMask(), referenceMask(cs)
	if len(got.Pixels) != got.Width*got.Height {
		return fmt.Errorf("%dx%d mask has %d pixels", got.Width, got.Height, len(got.Pixels))
	}
	// Renderers take a mask without pixels to mean that nothing is clipped.
	if (len(got.Pixels) == 0) != (len(want.Pixels) == 0) {
		return fmt.Errorf("mask has %d pixels, want %d", len(got.Pixels), len(want.Pixels))
	}
	dx, dy := got.OriginX-want.OriginX, got.OriginY-want.OriginY
	if dx < 0 || dy < 0 || dx+got.Width > want.Width || dy+got.Height > want.Height {
		return fmt.Errorf("mask %dx%d at %d,%d leaves %dx%d at %d,%d", got.Width, got.Height,
			got.OriginX, got.OriginY, want.Width, want.Height, want.OriginX, want.OriginY)
	}
	for i := range want.Pixels {
		x, y := i%want.Width, i/want.Width
		c := uint8(0) // outside the mask
		if mx, my := x-dx, y-dy; mx >= 0 && my >= 0 && mx < got.Width && my < got.Height {
			c = got.Pixels[my*got.Width+mx]
		}
		if c != want.Pixels[i] {
			return fmt.Errorf("coverage at %d,%d is %d, want %d; bounds %v", x, y, c, want.Pixels[i], cs.bounds)
		}
	}
	return nil
}

func TestRasterizedMaskMatchesCoverage(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	for i := range 4000 {
		bounds := NewRect(0, 0, 90, 70)
		if r.IntN(3) == 0 {
			bounds = NewRect(randomCoord(r, 20)-10, randomCoord(r, 20)-10, r.Float64()*90, r.Float64()*70)
		}
		cs := NewClipStack(bounds)
		for step := range 1 + r.IntN(6) {
			if r.IntN(5) == 0 {
				cs.Pop()
			} else {
				pushRandom(r, cs)
			}
			// Leave some states unrasterized, so that caches start at any depth.
			if r.IntN(3) != 0 {
				if err := checkMask(cs); err != nil {
					t.Fatalf("stack %d step %d: %v", i, step, err)
				}
			}
		}
	}
}

func TestNestedMaskMatchesCoverage(t *testing.T) {
	r := rand.New(rand.NewPCG(7, 8))
	shared := 0
	for i := range 3000 {
		cs := NewClipStack(NewRect(0, 0, 90, 70))
		if err := pushNested(r, cs); err != nil {
			t.Fatal(err)
		}
		if err := checkMask(cs); err != nil {
			t.Fatalf("stack %d: %v", i, err)
		}
		pixels := cs.RasterizedMask().Pixels
		for _, e := range cs.entries {
			if e.mask != nil && len(e.mask.pixels) > 0 && &pixels[0] == &e.mask.pixels[0] {
				shared++
			}
		}
	}
	if shared < 300 || shared > 2700 {
		t.Errorf("%d of 3000 stacks shared a path mask; the test should cover both cases", shared)
	}
}

// Clones share masks, and a mask already handed out must keep its bytes while
// other clones push, pop and rasterize.
func TestRasterizedMaskClonesInParallel(t *testing.T) {
	r := rand.New(rand.NewPCG(5, 6))
	for range 40 {
		cs := NewClipStack(NewRect(0, 0, 90, 70))
		for range 3 {
			pushRandom(r, cs)
		}
		held := cs.Clone().RasterizedMask()
		before := bytes.Clone(held.Pixels)
		var wg sync.WaitGroup
		for range 4 {
			clone, seed := cs.Clone(), r.Uint64()
			wg.Go(func() {
				r := rand.New(rand.NewPCG(seed, 0))
				for range 6 {
					if r.IntN(3) == 0 {
						clone.Pop()
					} else {
						pushRandom(r, clone)
					}
					if err := checkMask(clone); err != nil {
						t.Error(err)
					}
				}
			})
		}
		wg.Wait()
		if !bytes.Equal(held.Pixels, before) {
			t.Fatal("a mask changed after it was handed out")
		}
	}
}

// A path clip nested in the full part of the others is the combined mask, so
// no second mask is made. One that reaches a soft edge or a corner is not.
func TestRasterizedMaskSharesPathMask(t *testing.T) {
	panel := NewRect(10.5, 10.5, 60, 60)
	for _, tc := range []struct {
		name  string
		outer func(cs *ClipStack) error
		inner Rect
		want  bool
	}{
		{"alone", func(*ClipStack) error { return nil }, NewRect(5.5, 5, 50, 50), true},
		{"inside path", func(cs *ClipStack) error { return pushRectPath(cs, panel) }, NewRect(11, 11, 59, 59), true},
		{"on path edge", func(cs *ClipStack) error { return pushRectPath(cs, panel) }, NewRect(10, 20, 20, 20), false},
		{"inside rrect", func(cs *ClipStack) error { cs.PushRRect(NewRect(0, 0, 100, 100), 20); return nil }, NewRect(8.5, 8.5, 80, 80), true},
		{"on rrect corner", func(cs *ClipStack) error { cs.PushRRect(NewRect(0, 0, 100, 100), 20); return nil }, NewRect(2, 2, 80, 80), false},
	} {
		cs := NewClipStack(NewRect(0, 0, 100, 100))
		if err := tc.outer(cs); err != nil {
			t.Fatal(err)
		}
		if err := pushRectPath(cs, tc.inner); err != nil {
			t.Fatal(err)
		}
		if err := checkMask(cs); err != nil {
			t.Errorf("%s: %v", tc.name, err)
		}
		first := cs.RasterizedMask()
		path := cs.entries[len(cs.entries)-1].mask.pixels
		if got := &first.Pixels[0] == &path[0]; got != tc.want {
			t.Errorf("%s: path mask shared = %v, want %v", tc.name, got, tc.want)
		}
		cs.PushRect(NewRect(0, 0, 200, 200))
		if second := cs.RasterizedMask(); &first.Pixels[0] != &second.Pixels[0] {
			t.Errorf("%s: a rectangle that cuts nothing off made a new mask", tc.name)
		}
	}
}

// A small clip on a large surface costs what the clip covers, not the surface.
func TestMaskIsLimitedToPath(t *testing.T) {
	screen := NewRect(0, 0, 1920, 1080)
	for _, tc := range []struct {
		name  string
		path  Rect
		limit int
	}{
		{"small", NewRect(690, 397.5, 126, 126), 130 * 130},
		{"on the corner", NewRect(-50, -50, 60, 60), 13 * 13},
		{"off the surface", NewRect(3000, 2000, 60, 60), 1},
		{"above", NewRect(100, -500, 60, 60), 1},
	} {
		cs := NewClipStack(screen)
		cs.PushRRect(screen, 24)
		if err := pushRectPath(cs, tc.path); err != nil {
			t.Fatal(err)
		}
		if err := checkMask(cs); err != nil {
			t.Errorf("%s: %v", tc.name, err)
		}
		if n := len(cs.entries[1].mask.pixels); n > tc.limit {
			t.Errorf("%s: path mask stores %d pixels, want at most %d", tc.name, n, tc.limit)
		}
		if n := len(cs.RasterizedMask().Pixels); n < 1 || n > tc.limit {
			t.Errorf("%s: combined mask has %d pixels, want 1 to %d", tc.name, n, tc.limit)
		}
	}
}

func pushRectPath(cs *ClipStack, r Rect) error {
	verbs, coords := rectPath(r.X, r.Y, r.W, r.H)
	return cs.PushPath(verbs, coords, true)
}

func BenchmarkRasterizedMask(b *testing.B) {
	push := func(cs *ClipStack, kinds string) {
		for _, k := range kinds {
			if k == 'r' {
				cs.PushRRect(NewRect(100, 50, 1700, 980), 24)
				continue
			}
			r := NewRect(200.5, 100, 1500, 900)
			if k == 'i' {
				r = NewRect(690, 397.5, 126, 126)
			}
			if err := pushRectPath(cs, r); err != nil {
				b.Fatal(err)
			}
		}
	}
	for _, bc := range []struct{ name, kinds string }{
		{"rrect", "r"}, {"path", "p"}, {"rrect and path", "rp"}, {"two paths", "pp"}, {"nested paths", "pi"},
	} {
		b.Run(bc.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				cs := NewClipStack(NewRect(0, 0, 1920, 1080))
				push(cs, bc.kinds)
				cs.RasterizedMask()
			}
		})
	}
}

// A path past the left or right edge covers only the pixels it reaches.
func TestPathMaskAtEdges(t *testing.T) {
	for _, tt := range []struct {
		x, w        float64
		first, last uint8 // coverage of the outermost columns
	}{
		{-10, 5, 0, 0},
		{-0.75, 0.5, 0, 0},
		{-5, 5.5, 128, 0},
		{19.5, 10, 0, 128},
		{25, 5, 0, 0},
		{-5, 30, 255, 255},
	} {
		verbs, coords := rectPath(tt.x, 5, tt.w, 5)
		for _, antiAlias := range []bool{true, false} {
			mc, err := NewMaskClipper(verbs, coords, NewRect(0, 0, 20, 20), antiAlias)
			if err != nil {
				t.Fatal(err)
			}
			first, last := tt.first, tt.last
			if !antiAlias && first > 0 {
				first = 255
			}
			if !antiAlias && last > 0 {
				last = 255
			}
			if a, b := mc.Coverage(0.5, 7.5), mc.Coverage(19.5, 7.5); a != first || b != last {
				t.Errorf("x %v, width %v, aa %v: edges %d and %d, want %d and %d", tt.x, tt.w, antiAlias, a, b, first, last)
			}
		}
	}
}
