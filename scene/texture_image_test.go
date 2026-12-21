package scene

import (
	"testing"
	"unsafe"

	"github.com/gogpu/gpucontext"
	gg "github.com/trogonengine/canvas"
)

// A texture image travels with the scene it is drawn in, and a renderer
// without the GPU leaves it out instead of failing on its missing pixels.
func TestTextureImage(t *testing.T) {
	var marker byte
	view := gpucontext.NewTextureView(unsafe.Pointer(&marker))
	img := NewTextureImage(view, 4, 3)
	if img.Texture != view || img.Width != 4 || img.Height != 3 || img.Data != nil {
		t.Fatalf("NewTextureImage = %+v", img)
	}

	child := NewScene()
	child.DrawImage(img, NewAffine(0.5, 0, 1, 0, 0.5, 2))
	if b := child.Bounds(); b != (Rect{MinX: 1, MinY: 2, MaxX: 3, MaxY: 3.5}) {
		t.Errorf("bounds = %+v, want the image's 4 × 3 pixels at half size from (1, 2)", b)
	}
	parent := NewScene()
	parent.Fill(FillNonZero, IdentityAffine(), SolidBrush(gg.Red), NewRectShape(0, 0, 2, 2))
	parent.AppendWithTranslation(child, 10, 0)
	if images := parent.Images(); len(images) != 1 || images[0] != img {
		t.Fatalf("parent images = %v, want the texture image", images)
	}

	r := NewRenderer(16, 16)
	defer r.Close()
	pm := gg.NewPixmap(16, 16)
	if err := r.Render(pm, parent); err != nil {
		t.Fatalf("Render: %v", err)
	}
	if got := pm.GetPixel(1, 1); got.R < 0.99 {
		t.Errorf("pixel (1,1) = %+v, want the red rectangle", got)
	}
	if got := pm.GetPixel(12, 3); got.A != 0 {
		t.Errorf("pixel (12,3) = %+v, want nothing where the texture is", got)
	}
}
