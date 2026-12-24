package clip

import (
	"math"
	"slices"

	"github.com/trogonengine/canvas/internal/image"
)

// PathVerb represents a path construction command.
// Values match gg.PathVerb for zero-cost conversion.
type PathVerb byte

const (
	// VerbMoveTo moves the current point. Consumes 2 coords (x, y).
	VerbMoveTo PathVerb = iota
	// VerbLineTo draws a line. Consumes 2 coords (x, y).
	VerbLineTo
	// VerbQuadTo draws a quadratic Bezier. Consumes 4 coords (cx, cy, x, y).
	VerbQuadTo
	// VerbCubicTo draws a cubic Bezier. Consumes 6 coords (c1x, c1y, c2x, c2y, x, y).
	VerbCubicTo
	// VerbClose closes the current subpath. Consumes 0 coords.
	VerbClose
)

// MaskClipper performs alpha mask-based clipping for anti-aliased complex clips.
// It rasterizes a path into a grayscale mask where each pixel's value represents
// coverage (0 = outside, 255 = fully inside).
//
// A clip is often a small path on a large surface, so only the pixels that the
// path can reach are stored. The rest of the mask has no coverage.
type MaskClipper struct {
	width, height int // of the whole mask
	bounds        Rect
	rule          FillRule
	pixels        []uint8  // coverage of the pixels in box, row by row
	box           pixelBox // the pixels that are stored
	used          pixelBox // the pixels that have coverage, always inside box
}

// pixelBox is the pixels [x0,x1) x [y0,y1) of a mask.
type pixelBox struct {
	x0, y0, x1, y1 int
}

func (b pixelBox) empty() bool { return b.x0 >= b.x1 || b.y0 >= b.y1 }

func (b pixelBox) contains(o pixelBox) bool {
	return b.x0 <= o.x0 && o.x1 <= b.x1 && b.y0 <= o.y0 && o.y1 <= b.y1
}

// row returns the coverage of pixels [x0,x1) of row y, which must be in mc.box.
func (mc *MaskClipper) row(y, x0, x1 int) []uint8 {
	start := (y - mc.box.y0) * (mc.box.x1 - mc.box.x0)
	return mc.pixels[start+x0-mc.box.x0 : start+x1-mc.box.x0]
}

// fillRow sets the coverage of pixels [x0,x1) of row y. Rows are filled from
// top to bottom.
func (mc *MaskClipper) fillRow(y, x0, x1 int, c uint8) {
	fillBytes(mc.row(y, x0, x1), c)
	if mc.used.empty() {
		mc.used = pixelBox{x0, y, x1, y + 1}
		return
	}
	mc.used = pixelBox{min(mc.used.x0, x0), mc.used.y0, max(mc.used.x1, x1), y + 1}
}

// fullIn reports whether every pixel in box has full coverage.
func (mc *MaskClipper) fullIn(box pixelBox) bool {
	if box.empty() {
		return true
	}
	if !mc.used.contains(box) {
		return false
	}
	for y := box.y0; y < box.y1; y++ {
		if !allFull(mc.row(y, box.x0, box.x1)) {
			return false
		}
	}
	return true
}

// NewMaskClipper creates a mask clipper by rasterizing the given path
// (as SOA verb+coords slices) into an alpha mask.
//
// Parameters:
//   - verbs: Path verb stream
//   - coords: Path coordinate stream
//   - bounds: Bounding rectangle for the mask
//   - antiAlias: Enable anti-aliased rendering (currently always on)
//
// The mask uses 1 byte per pixel for memory efficiency.
func NewMaskClipper(verbs []PathVerb, coords []float64, bounds Rect, antiAlias bool) (*MaskClipper, error) {
	return NewMaskClipperWithRule(verbs, coords, bounds, antiAlias, FillRuleNonZero)
}

// NewMaskClipperWithRule creates a mask clipper using the requested fill rule.
func NewMaskClipperWithRule(verbs []PathVerb, coords []float64, bounds Rect, antiAlias bool, rule FillRule) (*MaskClipper, error) {
	// Validate bounds - empty bounds means no clipping needed
	if bounds.IsEmpty() {
		return nil, image.ErrInvalidDimensions
	}

	// Calculate mask dimensions (ceiling to ensure we cover all pixels)
	width := int(bounds.W + 0.5)
	height := int(bounds.H + 0.5)
	if width <= 0 || height <= 0 {
		return nil, image.ErrInvalidDimensions
	}

	mc := &MaskClipper{
		width:  width,
		height: height,
		bounds: bounds,
		rule:   rule,
	}

	// Rasterize path into mask
	mc.rasterizePath(verbs, coords, antiAlias)

	return mc, nil
}

// Coverage returns the coverage value (0-255) at the given point.
// Points outside the mask bounds return 0 (no coverage).
func (mc *MaskClipper) Coverage(x, y float64) byte {
	// Convert to mask coordinates
	mx := x - mc.bounds.X
	my := y - mc.bounds.Y

	// Check bounds
	if mx < 0 || my < 0 || mx >= float64(mc.width) || my >= float64(mc.height) {
		return 0
	}

	// Nearest pixel (can be enhanced with bilinear later).
	ix := int(mx)
	iy := int(my)
	if !mc.used.contains(pixelBox{ix, iy, ix + 1, iy + 1}) {
		return 0
	}
	return mc.row(iy, ix, ix+1)[0]
}

// ApplyCoverage modulates the source alpha by the mask coverage at the given point.
// Returns the modulated alpha value (0-255).
func (mc *MaskClipper) ApplyCoverage(x, y float64, srcAlpha byte) byte {
	coverage := mc.Coverage(x, y)
	if coverage == 0 {
		return 0
	}
	if coverage == 255 {
		return srcAlpha
	}

	// Modulate: result = srcAlpha * coverage / 255
	// Use 16-bit math to avoid overflow
	result := (uint16(srcAlpha) * uint16(coverage)) / 255
	return byte(result)
}

// Bounds returns the bounding rectangle of the mask.
func (mc *MaskClipper) Bounds() Rect {
	return mc.bounds
}

// Mask returns the whole mask as a new grayscale image.
// This is useful for debugging or advanced use cases.
func (mc *MaskClipper) Mask() *image.ImageBuf {
	// The constructor has already rejected an empty size.
	mask, _ := image.NewImageBuf(mc.width, mc.height, image.FormatGray8)
	for y := mc.box.y0; y < mc.box.y1; y++ {
		copy(mask.RowBytes(y)[mc.box.x0:], mc.row(y, mc.box.x0, mc.box.x1))
	}
	return mask
}

// rasterizePath converts path (verb+coords) into a coverage mask.
func (mc *MaskClipper) rasterizePath(verbs []PathVerb, coords []float64, antiAlias bool) {
	if len(verbs) == 0 {
		return
	}

	// Flatten path to line segments. Keep each subpath separate so that an
	// implicit move between subpaths cannot become a spurious connecting edge.
	subpaths := mc.flattenPath(verbs, coords)
	if len(subpaths) == 0 {
		return
	}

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

	box := mc.reach(edges)
	if box.empty() {
		return
	}
	mc.box = box
	mc.pixels = make([]uint8, (box.x1-box.x0)*(box.y1-box.y0))

	// Scratch belongs to one mask construction. Nothing is shared by callers
	// or held by the completed mask.
	row := rowScratch{
		active:    make([]edge, 0, len(edges)),
		crossings: make([]intersection, 0, len(edges)),
		spans:     make([]span, 0, len(edges)/2),
	}
	if antiAlias {
		// One past the last pixel, for the end of a run that reaches it.
		row.delta = make([]uint16, box.x1+1)
	}
	nextChange := 0.0
	for y := box.y0; y < box.y1; y++ {
		if float64(y) >= nextChange {
			row.active, nextChange = appendActiveEdges(row.active[:0], edges, float64(y))
		}
		if len(row.active) == 0 {
			continue // The new mask is already empty.
		}
		if antiAlias {
			mc.rasterizeScanlineAA(row.active, y, &row)
		} else {
			mc.rasterizeScanline(row.active, y, &row)
		}
	}
}

// reach returns pixels that include every one the edges can give coverage.
func (mc *MaskClipper) reach(edges []edge) pixelBox {
	if len(edges) == 0 {
		return pixelBox{}
	}
	minX, minY := math.Inf(1), math.Inf(1)
	maxX, maxY := math.Inf(-1), math.Inf(-1)
	for _, e := range edges {
		// The builtin min and max keep a NaN.
		minX, maxX = min(minX, e.x0, e.x1), max(maxX, e.x0, e.x1)
		minY, maxY = min(minY, e.y0), max(maxY, e.y1)
	}
	// Far outside, a crossing can round by more than a pixel or overflow an int.
	const limit = 1 << 30
	if !(minX > -limit && minY > -limit && maxX < limit && maxY < limit) {
		return pixelBox{0, 0, mc.width, mc.height}
	}
	// A crossing can round to just past the end of its edge, so allow one more
	// pixel on each side.
	return pixelBox{
		x0: max(int(minX)-1, 0),
		y0: max(int(minY), 0),
		x1: min(int(maxX)+2, mc.width),
		y1: min(int(math.Ceil(maxY)), mc.height),
	}
}

// appendActiveEdges appends the edges that touch the pixel row at y, in their
// original order, and returns the first later row where that set can differ.
func appendActiveEdges(active, edges []edge, y float64) ([]edge, float64) {
	next, bottom := math.Inf(1), y+1
	for _, e := range edges {
		switch {
		case e.y0 >= bottom:
			next = min(next, math.Floor(e.y0))
		case e.y1 > y:
			active = append(active, e)
			next = min(next, math.Ceil(e.y1))
		}
	}
	return active, next
}

// edge represents a scanline edge for rasterization.
type edge struct {
	x0, y0 float64 // Start point
	x1, y1 float64 // End point
	dir    int     // Direction: +1 for down, -1 for up
}

type intersection struct {
	x   float64
	dir int
}

type span struct {
	x1, x2 float64
}

// makeEdge creates an edge from two points, ensuring y0 < y1.
func (mc *MaskClipper) makeEdge(p0, p1 Point) edge {
	// Convert to mask coordinates
	x0 := p0.X - mc.bounds.X
	y0 := p0.Y - mc.bounds.Y
	x1 := p1.X - mc.bounds.X
	y1 := p1.Y - mc.bounds.Y

	if y0 > y1 {
		// Swap to ensure y0 < y1
		x0, x1 = x1, x0
		y0, y1 = y1, y0
		return edge{x0: x0, y0: y0, x1: x1, y1: y1, dir: -1}
	}
	return edge{x0: x0, y0: y0, x1: x1, y1: y1, dir: 1}
}

// rowScratch holds buffers reused by every row of one mask.
type rowScratch struct {
	active    []edge
	delta     []uint16 // coverage change from the previous pixel; zero between rows
	changes   []int    // pixels where delta was written, possibly repeated
	crossings []intersection
	spans     []span
}

// rasterizeScanlineAA fills a single scanline with anti-aliasing using 4x
// Y-supersampling and fractional X-edge coverage. Each pixel is sampled at 4
// sub-scanlines (y+0.125, y+0.375, y+0.625, y+0.875) and the coverage is
// averaged. Edge pixels get fractional coverage based on the exact intersection.
func (mc *MaskClipper) rasterizeScanlineAA(edges []edge, y int, row *rowScratch) {
	width := mc.width
	// Accumulate coverage from 4 sub-scanlines (each contributes 0-255/4).
	// Only changes along the row are recorded, so long spans cost nothing here.
	row.changes = row.changes[:0]

	subOffsets := [4]float64{0.125, 0.375, 0.625, 0.875}
	for _, off := range subOffsets {
		scanY := float64(y) + off

		// Find edge intersections at this sub-scanline.
		intersections := row.crossings[:0]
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
		for _, s := range appendSpans(row.spans[:0], intersections, mc.rule) {
			// Only the part of the span on the mask counts.
			x1 := max(s.x1, 0)
			x2 := min(s.x2, float64(width))
			if !(x1 < x2) {
				continue
			}

			px1 := int(x1)
			px2 := min(int(x2), width-1)

			if px1 == px2 {
				// Single pixel span — coverage = span width.
				frac := x2 - x1
				if frac > 1.0 {
					frac = 1.0
				}
				row.add(px1, px1+1, uint16(frac*64)) // 64 = 255/4 ≈ per-subsample max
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
				row.add(px1, px1+1, uint16(leftFrac*64))
			}

			// Interior pixels: full coverage for this subsample.
			if px1+1 < px2 {
				row.add(px1+1, px2, 64) // 255/4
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
				row.add(px2, px2+1, uint16(rightFrac*64))
			}
		}
	}

	// Write accumulated coverage to mask, one run of equal pixels at a time.
	slices.Sort(row.changes)
	c := uint16(0)
	for i, x := range row.changes {
		c += row.delta[x]
		row.delta[x] = 0
		end := width
		if i+1 < len(row.changes) {
			end = row.changes[i+1]
		}
		if c > 0 && x < end {
			mc.fillRow(y, x, end, byte(min(c, 255)))
		}
	}
}

// add adds coverage v to pixels [x0,x1).
func (r *rowScratch) add(x0, x1 int, v uint16) {
	if v == 0 {
		return
	}
	r.delta[x0] += v
	r.delta[x1] -= v
	r.changes = append(r.changes, x0, x1)
}

// rasterizeScanline fills a single scanline using the configured fill rule.
func (mc *MaskClipper) rasterizeScanline(edges []edge, y int, row *rowScratch) {
	scanY := float64(y) + 0.5

	// Find edges that intersect this scanline
	intersections := row.crossings[:0]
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

	for _, s := range appendSpans(row.spans[:0], intersections, mc.rule) {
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
		if px2 >= mc.width {
			px2 = mc.width - 1
		}

		// Fill pixels
		if px1 <= px2 {
			mc.fillRow(y, px1, px2+1, 255)
		}
	}
}

// flattenPath converts path (verb+coords) into independent subpaths of points.
// Keeping subpaths separate prevents the edge builder from joining a MoveTo
// in one subpath to the preceding point in another subpath.
func (mc *MaskClipper) flattenPath(verbs []PathVerb, coords []float64) [][]Point {
	var subpaths [][]Point
	var points []Point
	var current Point
	var subpathStart Point
	ci := 0
	closeSubpath := func() {
		if len(points) > 0 && (current.X != subpathStart.X || current.Y != subpathStart.Y) {
			points = append(points, subpathStart)
			current = subpathStart
		}
	}
	flush := func() {
		if len(points) > 0 {
			// Filling implicitly closes an open contour, just like the main
			// rasterizer does at the next MoveTo and at end of path.
			closeSubpath()
			subpaths = append(subpaths, points)
			points = nil
		}
	}

	for _, v := range verbs {
		switch v {
		case VerbMoveTo:
			flush()
			current = Point{X: coords[ci], Y: coords[ci+1]}
			subpathStart = current
			points = append(points, current)
			ci += 2

		case VerbLineTo:
			current = Point{X: coords[ci], Y: coords[ci+1]}
			points = append(points, current)
			ci += 2

		case VerbQuadTo:
			ctrl := Point{X: coords[ci], Y: coords[ci+1]}
			end := Point{X: coords[ci+2], Y: coords[ci+3]}
			prev := current
			steps := 10
			for i := 1; i <= steps; i++ {
				t := float64(i) / float64(steps)
				pt := evalQuadraticBezier(prev, ctrl, end, t)
				points = append(points, pt)
			}
			current = end
			ci += 4

		case VerbCubicTo:
			c1 := Point{X: coords[ci], Y: coords[ci+1]}
			c2 := Point{X: coords[ci+2], Y: coords[ci+3]}
			end := Point{X: coords[ci+4], Y: coords[ci+5]}
			prev := current
			steps := 16
			for i := 1; i <= steps; i++ {
				t := float64(i) / float64(steps)
				pt := evalCubicBezier(prev, c1, c2, end, t)
				points = append(points, pt)
			}
			current = end
			ci += 6

		case VerbClose:
			closeSubpath()
		}
	}

	flush()
	return subpaths
}

// evalQuadraticBezier evaluates a quadratic Bezier curve at parameter t.
func evalQuadraticBezier(p0, p1, p2 Point, t float64) Point {
	s := 1 - t
	return Point{
		X: s*s*p0.X + 2*s*t*p1.X + t*t*p2.X,
		Y: s*s*p0.Y + 2*s*t*p1.Y + t*t*p2.Y,
	}
}

// evalCubicBezier evaluates a cubic Bezier curve at parameter t.
func evalCubicBezier(p0, p1, p2, p3 Point, t float64) Point {
	s := 1 - t
	s2 := s * s
	s3 := s2 * s
	t2 := t * t
	t3 := t2 * t
	return Point{
		X: s3*p0.X + 3*s2*t*p1.X + 3*s*t2*p2.X + t3*p3.X,
		Y: s3*p0.Y + 3*s2*t*p1.Y + 3*s*t2*p2.Y + t3*p3.Y,
	}
}

func sortIntersections(values []intersection) {
	n := len(values)
	for i := 0; i < n-1; i++ {
		for j := 0; j < n-i-1; j++ {
			if values[j].x > values[j+1].x {
				values[j], values[j+1] = values[j+1], values[j]
			}
		}
	}
}

// sortFloats is retained for the package's raster helper tests.
func sortFloats(values []float64) {
	n := len(values)
	for i := 0; i < n-1; i++ {
		for j := 0; j < n-i-1; j++ {
			if values[j] > values[j+1] {
				values[j], values[j+1] = values[j+1], values[j]
			}
		}
	}
}

func appendSpans(result []span, intersections []intersection, rule FillRule) []span {
	if rule == FillRuleEvenOdd {
		for i := 0; i+1 < len(intersections); i += 2 {
			result = append(result, span{x1: intersections[i].x, x2: intersections[i+1].x})
		}
		return result
	}

	winding := 0
	var start float64
	for _, crossing := range intersections {
		wasInside := winding != 0
		winding += crossing.dir
		isInside := winding != 0
		switch {
		case !wasInside && isInside:
			start = crossing.x
		case wasInside && !isInside:
			result = append(result, span{x1: start, x2: crossing.x})
		}
	}
	return result
}
