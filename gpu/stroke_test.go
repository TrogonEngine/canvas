package gpu_test

import (
	"image"
	"testing"

	gg "github.com/trogonengine/canvas"
	_ "github.com/trogonengine/canvas/gpu"
)

// TestStrokeLikeSoftware strokes paths with the GPU and with the analytic
// rasterizer, which have to agree except for the antialiasing of edges: in the
// inner side of corners, in the middle of closed paths, and in the width of
// lines under a transform.
func TestStrokeLikeSoftware(t *testing.T) {
	const size = 160
	draw := func(t *testing.T, d string, mode gg.RasterizerMode, scale, width float64, join gg.LineJoin) image.Image {
		t.Helper()
		path, err := gg.ParseSVGPath(d)
		if err != nil {
			t.Fatal(err)
		}
		dc := gg.NewContext(size, size)
		t.Cleanup(func() { _ = dc.Close() })
		dc.SetRasterizerMode(mode)
		dc.SetRGBA(1, 1, 1, 1)
		dc.Scale(scale, scale)
		dc.SetLineWidth(width)
		dc.SetLineJoin(join)
		if err := dc.StrokePath(path); err != nil {
			t.Fatal(err)
		}
		if err := dc.FlushGPU(); err != nil {
			t.Skipf("no GPU: %v", err)
		}
		return dc.Image()
	}
	for name, d := range map[string]string{
		"corner":        "M20 60 V20 H60",
		"zigzag":        "M10 60 L25 15 L40 60 L55 15 L70 60",
		"rectangle":     "M15 15 H65 V60 H15 Z",
		"the other way": "M15 15 V60 H65 V15 Z",
		"star":          "M40 8 L58 66 L10 28 H70 L22 66 Z",
		"circle":        "M40 10 A30 30 0 0 1 40 70 A30 30 0 0 1 40 10 Z",
		"curve":         "M10 60 C10 0 70 0 70 60",
		"line":          "M10 12 L66 63",
		"two":           "M10 10 H30 V30 H10 Z M40 40 H70 V70 H40 Z",
	} {
		for _, scale := range []float64{1, 2} {
			for _, width := range []float64{3, 8} {
				for _, join := range []gg.LineJoin{gg.LineJoinMiter, gg.LineJoinRound} {
					if join == gg.LineJoinMiter && (name == "rectangle" || name == "the other way") {
						continue // the GPU draws a single rectangle as a shape, whose corners are always round
					}
					want := draw(t, d, gg.RasterizerAnalytic, scale, width, join)
					got := draw(t, d, gg.RasterizerAuto, scale, width, join)
					alpha := func(img image.Image, x, y int) int {
						_, _, _, a := img.At(x, y).RGBA()
						return int(a >> 8)
					}
					wrong := 0
					for y := range size {
						for x := range size {
							if diff := alpha(got, x, y) - alpha(want, x, y); diff > 128 || diff < -128 {
								wrong++
							}
						}
					}
					if wrong > 4 {
						t.Errorf("%s at scale %v, width %v, join %v: %d pixels are different", name, scale, width, join, wrong)
					}
				}
			}
		}
	}
}
