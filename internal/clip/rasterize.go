package clip

import "encoding/binary"

// coverageMask samples Coverage at the pixel centers of the clip bounds. It
// works one clip entry at a time and only does arithmetic where that entry has
// an edge, so its bytes match a Coverage call per pixel at a fraction of the
// cost. Pixels that a path clip leaves empty all around are not in the mask.
func (cs *ClipStack) coverageMask() CoverageMask {
	bounds := cs.bounds
	mask := CoverageMask{
		Width:   int(bounds.W + 0.5),
		Height:  int(bounds.H + 0.5),
		OriginX: int(bounds.X),
		OriginY: int(bounds.Y),
	}
	if mask.Width <= 0 || mask.Height <= 0 {
		return mask
	}
	if shared, ok := cs.sharedPathMask(&mask); ok {
		return shared
	}

	// Rounding can leave a pixel center at either end outside the bounds.
	x0, x1 := 0, mask.Width
	for x0 < x1 && mask.centerX(x0) < bounds.X {
		x0++
	}
	for x1 > x0 && mask.centerX(x1-1) > bounds.Right() {
		x1--
	}
	y0, y1 := 0, mask.Height
	for y0 < y1 && mask.centerY(y0) < bounds.Y {
		y0++
	}
	for y1 > y0 && mask.centerY(y1-1) > bounds.Bottom() {
		y1--
	}
	// Keep only the pixels that every path covers. This compares the way
	// MaskClipper.Coverage finds its pixel, so both agree on the same ones.
	for i := range cs.entries {
		path := cs.entries[i].mask
		if path == nil {
			continue
		}
		for x0 < x1 && mask.centerX(x0)-path.bounds.X < float64(path.used.x0) {
			x0++
		}
		for x1 > x0 && mask.centerX(x1-1)-path.bounds.X >= float64(path.used.x1) {
			x1--
		}
		for y0 < y1 && mask.centerY(y0)-path.bounds.Y < float64(path.used.y0) {
			y0++
		}
		for y1 > y0 && mask.centerY(y1-1)-path.bounds.Y >= float64(path.used.y1) {
			y1--
		}
	}
	if x0 == x1 || y0 == y1 {
		return mask.nothing()
	}
	mask = CoverageMask{
		Pixels:  make([]uint8, (x1-x0)*(y1-y0)),
		Width:   x1 - x0,
		Height:  y1 - y0,
		OriginX: mask.OriginX + x0,
		OriginY: mask.OriginY + y0,
	}
	fillBytes(mask.Pixels, 255)
	for i := range cs.entries {
		entry := &cs.entries[i]
		if entry.rrect != nil {
			mask.applyRRect(entry.rrect)
		}
		if entry.mask != nil {
			mask.applyPath(entry.mask)
		}
	}
	return mask
}

// nothing returns a mask that clips everything away. It has one pixel because
// the renderers take a mask without pixels to mean that there is no mask.
func (m *CoverageMask) nothing() CoverageMask {
	return CoverageMask{Pixels: []uint8{0}, Width: 1, Height: 1, OriginX: m.OriginX, OriginY: m.OriginY}
}

// sharedPathMask returns the innermost path mask when the other entries fully
// cover everything it covers, as when a clip nests well inside another, and its
// pixels line up with m one to one. The combined mask is then the same as that
// path mask, which never changes after construction, so its pixels can be handed
// out without a copy. Otherwise sharedPathMask returns false.
func (cs *ClipStack) sharedPathMask(m *CoverageMask) (CoverageMask, bool) {
	// Whole-number bounds have every pixel center inside them, as long as the
	// coordinates are small enough for a float64 to hold the center exactly.
	const maxExact = 1 << 50
	if float64(max(m.OriginX, -m.OriginX, m.OriginY, -m.OriginY, m.Width, m.Height)) > maxExact ||
		cs.bounds != (Rect{float64(m.OriginX), float64(m.OriginY), float64(m.Width), float64(m.Height)}) {
		return CoverageMask{}, false
	}
	var path *MaskClipper
	for i := range cs.entries {
		if cs.entries[i].mask != nil {
			path = cs.entries[i].mask
		}
	}
	if path == nil || path.bounds != cs.bounds {
		return CoverageMask{}, false
	}
	for i := range cs.entries {
		entry := &cs.entries[i]
		if entry.rrect != nil && !m.fullInRRect(entry.rrect, path.used) {
			return CoverageMask{}, false
		}
		if entry.mask != nil && entry.mask != path &&
			(entry.mask.bounds != cs.bounds || !entry.mask.fullIn(path.used)) {
			return CoverageMask{}, false
		}
	}
	if path.used.empty() {
		return m.nothing(), true
	}
	return CoverageMask{
		Pixels:  path.pixels,
		Width:   path.box.x1 - path.box.x0,
		Height:  path.box.y1 - path.box.y0,
		OriginX: m.OriginX + path.box.x0,
		OriginY: m.OriginY + path.box.y0,
	}, true
}

// fullInRRect reports whether rr fully covers the pixels of m in box. The
// distance to rr grows away from its center, so the corners are the farthest.
func (m *CoverageMask) fullInRRect(rr *RRectClip, box pixelBox) bool {
	if box.empty() {
		return true
	}
	for _, x := range [2]int{box.x0, box.x1 - 1} {
		for _, y := range [2]int{box.y0, box.y1 - 1} {
			if !(rrectSDF(m.centerX(x), m.centerY(y), rr) <= -rrectAAWidth) {
				return false
			}
		}
	}
	return true
}

func (m *CoverageMask) row(y int) []uint8 {
	return m.Pixels[y*m.Width : (y+1)*m.Width]
}

func (m *CoverageMask) centerX(x int) float64 { return float64(m.OriginX+x) + 0.5 }
func (m *CoverageMask) centerY(y int) float64 { return float64(m.OriginY+y) + 0.5 }

// applyRRect multiplies m by the coverage of rr.
//
// Within a row the distance to rr never decreases when moving away from its
// center, so on each side the pixels are an empty run, a short edge and a full
// run, and the ends of the runs can be searched for.
func (m *CoverageMask) applyRRect(rr *RRectClip) {
	width := m.Width
	cx := rr.Rect.X + rr.Rect.W/2
	mid := 0
	for mid < width && m.centerX(mid) < cx {
		mid++
	}
	// Neighboring rows end their runs at nearly the same column.
	left, fullLeft, fullRight, right := 0, 0, width, width
	for y := range m.Height {
		py := m.centerY(y)
		empty := func(x int) bool { return rrectSDF(m.centerX(x), py, rr) >= rrectAAWidth }
		full := func(x int) bool { return rrectSDF(m.centerX(x), py, rr) <= -rrectAAWidth }

		left = searchFrom(left, 0, mid, func(x int) bool { return !empty(x) })
		fullLeft = searchFrom(fullLeft, left, mid, full)
		right = searchFrom(right, mid, width, empty)
		fullRight = searchFrom(fullRight, mid, right, func(x int) bool { return !full(x) })

		row := m.row(y)
		clear(row[:left])
		for x := left; x < fullLeft; x++ {
			row[x] = mulCoverage(row[x], rrectCoverage(m.centerX(x), py, rr))
		}
		for x := fullRight; x < right; x++ {
			row[x] = mulCoverage(row[x], rrectCoverage(m.centerX(x), py, rr))
		}
		clear(row[right:])
	}
}

// searchFrom returns the first index in [lo,hi) for which ok holds, or hi. Once
// ok holds it must hold for every later index. It is fast when the answer is
// near guess.
func searchFrom(guess, lo, hi int, ok func(int) bool) int {
	guess = min(max(guess, lo), hi)
	// Step away from the guess, doubling, until the answer is between lo and hi.
	if guess == hi || ok(guess) {
		hi = guess
		for step := 1; hi > lo; step *= 2 {
			x := max(hi-step, lo)
			if !ok(x) {
				lo = x + 1
				break
			}
			hi = x
		}
	} else {
		lo = guess + 1
		for step := 1; lo < hi; step *= 2 {
			x := min(lo+step-1, hi-1)
			if ok(x) {
				hi = x
				break
			}
			lo = x + 1
		}
	}
	for lo < hi {
		x := int(uint(lo+hi) / 2)
		if ok(x) {
			hi = x
		} else {
			lo = x + 1
		}
	}
	return lo
}

// applyPath multiplies m by the coverage of a path mask. Every pixel of m must
// be one that the path mask stores.
func (m *CoverageMask) applyPath(path *MaskClipper) {
	// Find how far the columns of the path mask are shifted from ours. With
	// fractional bounds, float rounding can make the shift vary.
	column := func(x int) int { return int(m.centerX(x) - path.bounds.X) }
	shift, uniform := column(0), true
	for x := 1; x < m.Width && uniform; x++ {
		uniform = column(x)-x == shift
	}

	for y := range m.Height {
		row := m.row(y)
		if uniform {
			my := int(m.centerY(y) - path.bounds.Y)
			mulCoverageRow(row, path.row(my, shift, shift+m.Width))
			continue
		}
		for x := range row {
			row[x] = mulCoverage(row[x], path.Coverage(m.centerX(x), m.centerY(y)))
		}
	}
}

func mulCoverage(a, b uint8) uint8 {
	return uint8(uint16(a) * uint16(b) / 255)
}

// mulCoverageRow multiplies dst by src, which has the same length. Most of a
// clip mask is empty or full, so it tests eight pixels at a time for that.
func mulCoverageRow(dst, src []uint8) {
	const full = ^uint64(0)
	for len(dst) >= 8 && len(src) >= 8 {
		s := binary.LittleEndian.Uint64(src)
		d := binary.LittleEndian.Uint64(dst)
		switch {
		case s == full || d == 0:
		case s == 0 || d == full:
			binary.LittleEndian.PutUint64(dst, s)
		default:
			for i := range 8 {
				dst[i] = mulCoverage(dst[i], src[i])
			}
		}
		dst, src = dst[8:], src[8:]
	}
	for i := range dst {
		dst[i] = mulCoverage(dst[i], src[i])
	}
}

// allFull reports whether every byte of b is 255.
func allFull(b []uint8) bool {
	for ; len(b) >= 8; b = b[8:] {
		if binary.LittleEndian.Uint64(b) != ^uint64(0) {
			return false
		}
	}
	for _, v := range b {
		if v != 255 {
			return false
		}
	}
	return true
}

// fillBytes sets every byte of b to v.
func fillBytes(b []uint8, v uint8) {
	if len(b) == 0 {
		return
	}
	b[0] = v
	for n := 1; n < len(b); n *= 2 {
		copy(b[n:], b[:n])
	}
}
