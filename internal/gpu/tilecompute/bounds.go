package tilecompute

import "math"

// TileBounds returns the tiles that lines touch on a canvas of the given pixel
// size, as [x0, y0, x1, y1]. It is empty, with x0 <= x1 and y0 <= y1, when the
// lines lie wholly outside the canvas.
func TileBounds(lines []LineSoup, width, height int) [4]uint32 {
	minX, minY := float32(math.MaxFloat32), float32(math.MaxFloat32)
	maxX, maxY := float32(-math.MaxFloat32), float32(-math.MaxFloat32)
	for i := range lines {
		for _, p := range [2][2]float32{lines[i].P0, lines[i].P1} {
			// A NaN fails every comparison and is left out.
			if p[0] < minX {
				minX = p[0]
			}
			if p[0] > maxX {
				maxX = p[0]
			}
			if p[1] < minY {
				minY = p[1]
			}
			if p[1] > maxY {
				maxY = p[1]
			}
		}
	}
	x0, x1 := tileRange(minX, maxX, width, TileWidth)
	y0, y1 := tileRange(minY, maxY, height, TileHeight)
	return [4]uint32{x0, y0, x1, y1}
}

// tileRange returns the tiles from low to high on an axis of size pixels.
func tileRange(low, high float32, size, tile int) (first, end uint32) {
	// Both ends are clamped at both sides: a shape past either edge would
	// otherwise get a negative or reversed range, which wraps around in uint32.
	limit := float32(size)
	low = min(max(low, 0), limit)
	high = min(max(high, 0), limit)
	first = uint32(math.Floor(float64(low / float32(tile))))
	end = uint32(math.Ceil(float64(high / float32(tile))))
	return min(first, end), end
}
