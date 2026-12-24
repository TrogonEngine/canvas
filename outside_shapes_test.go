package gg

import (
	"math"
	"math/rand/v2"
	"testing"
)

// A shape past an edge of the canvas draws the part that is on it, if any, and
// nothing else.
func TestShapesOutsideCanvas(t *testing.T) {
	const width, height = 130, 90
	at := []int{-50, -10, 10, 85, 125, 200} // left or top of a 20 pixel square
	for _, mode := range []RasterizerMode{RasterizerAuto, RasterizerSparseStrips, RasterizerTileCompute} {
		for _, left := range at {
			for _, top := range at {
				dc := NewContext(width, height)
				dc.SetRasterizerMode(mode)
				dc.SetRGB(1, 0, 0)
				dc.DrawRectangle(float64(left), float64(top), 20, 20)
				if err := dc.Fill(); err != nil {
					t.Fatal(err)
				}
				img := dc.Image()
				for y := range height {
					for x := range width {
						want := uint32(0)
						if x >= left && x < left+20 && y >= top && y < top+20 {
							want = 0xffff
						}
						if _, _, _, a := img.At(x, y).RGBA(); a != want {
							t.Fatalf("mode %v, square at (%d,%d): pixel (%d,%d) has alpha %#x, want %#x", mode, left, top, x, y, a, want)
						}
					}
				}
			}
		}
	}
}

// The level edges of a rectangle count at any height, not only between tiles.
func TestTileRectangleCoverage(t *testing.T) {
	const width, height = 130, 90
	r := rand.New(rand.NewPCG(7, 8))
	overlap := func(a, b float64, i int) float64 {
		return max(0, min(b, float64(i+1))-max(a, float64(i)))
	}
	for mode, tolerance := range map[RasterizerMode]float64{
		RasterizerSparseStrips: 2,
		RasterizerTileCompute:  20, // its float32 areas are rough at upright edges, as in Vello
	} {
		for range 300 {
			x, y := r.Float64()*170-30, r.Float64()*130-30
			w, h := 1+r.Float64()*80, 1+r.Float64()*60
			dc := NewContext(width, height)
			dc.SetRasterizerMode(mode)
			dc.SetRGB(1, 0, 0)
			dc.DrawRectangle(x, y, w, h)
			if err := dc.Fill(); err != nil {
				t.Fatal(err)
			}
			img := dc.Image()
			for py := range height {
				for px := range width {
					_, _, _, a := img.At(px, py).RGBA()
					want := 255 * overlap(x, x+w, px) * overlap(y, y+h, py)
					if got := float64(a >> 8); math.Abs(got-want) > tolerance {
						t.Fatalf("mode %v, rectangle (%v,%v) %v by %v: pixel (%d,%d) has alpha %v, want %.1f", mode, x, y, w, h, px, py, got, want)
					}
				}
			}
		}
	}
}

// Shapes of any slope, many of them hanging over the edges of the canvas, come
// out as counting points inside them does.
func TestTilePathCoverage(t *testing.T) {
	const width, height, points = 130, 90, 8
	r := rand.New(rand.NewPCG(9, 10))
	for range 150 {
		cx, cy := r.Float64()*170-20, r.Float64()*130-20
		rx, ry := 4+r.Float64()*60, 4+r.Float64()*50
		turn := r.Float64() * 2 * math.Pi
		corners := make([][2]float64, 3+r.IntN(6))
		for i := range corners {
			sin, cos := math.Sincos(turn + 2*math.Pi*float64(i)/float64(len(corners)))
			corners[i] = [2]float64{cx + rx*cos, cy + ry*sin}
		}
		inside := func(x, y float64) bool {
			for i, a := range corners {
				b := corners[(i+1)%len(corners)]
				if (b[0]-a[0])*(y-a[1]) < (b[1]-a[1])*(x-a[0]) {
					return false
				}
			}
			return true
		}
		want := make([]float64, width*height)
		for i := range want {
			for k := range points * points {
				if inside(float64(i%width)+(float64(k%points)+.5)/points, float64(i/width)+(float64(k/points)+.5)/points) {
					want[i] += 255. / (points * points)
				}
			}
		}
		for _, mode := range []RasterizerMode{RasterizerSparseStrips, RasterizerTileCompute} {
			dc := NewContext(width, height)
			dc.SetRasterizerMode(mode)
			dc.SetRGB(1, 0, 0)
			dc.MoveTo(corners[0][0], corners[0][1])
			for _, c := range corners[1:] {
				dc.LineTo(c[0], c[1])
			}
			dc.ClosePath()
			if err := dc.Fill(); err != nil {
				t.Fatal(err)
			}
			img, wrong, worst := dc.Image(), 0, 0.
			for i, w := range want {
				_, _, _, a := img.At(i%width, i/width).RGBA()
				d := math.Abs(float64(a>>8) - w)
				if worst = max(worst, d); d > 30 {
					wrong++
				}
			}
			if wrong > 0 {
				t.Errorf("mode %v, corners %.2f: %d pixels differ, by up to %.0f", mode, corners, wrong, worst)
			}
		}
	}
}
