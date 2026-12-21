//go:build !nogpu

package gpu

import (
	"slices"
	"testing"
)

// groupKinds returns the kinds of draws in each group that
// buildScissorGroupsFromDraws makes of draws queued under one clip.
func groupKinds(kinds ...drawCommandKind) []int {
	rc := &GPURenderContext{}
	for _, k := range kinds {
		cmd := drawCommand{kind: k}
		switch k {
		case drawCmdGPUTexture:
			cmd.gpuTexCmd = GPUTextureDrawCommand{}
		case drawCmdImage:
			cmd.imageCmd = ImageDrawCommand{}
		case drawCmdText:
			cmd.textBatch = TextBatch{}
		case drawCmdGlyphMaskText:
			cmd.textBatch = GlyphMaskBatch{}
		}
		rc.pendingDraws = append(rc.pendingDraws, cmd)
	}
	groups := rc.buildScissorGroupsFromDraws()
	sizes := make([]int, len(groups))
	for i := range groups {
		g := &groups[i]
		sizes[i] = len(g.GPUTextureCommands) + len(g.ImageCommands) + len(g.TextBatches) + len(g.GlyphMaskBatches)
	}
	return sizes
}

// A group draws by tier, so a GPU texture that must be drawn over text, or
// under a later image or shape, gets a group of its own; draws whose tier
// order already matches the queue order stay together.
func TestGPUTextureKeepsQueueOrder(t *testing.T) {
	tests := []struct {
		name  string
		kinds []drawCommandKind
		want  int // groups
	}{
		{"textures alone", []drawCommandKind{drawCmdGPUTexture, drawCmdGPUTexture, drawCmdGPUTexture}, 1},
		{"shapes then texture then text", []drawCommandKind{drawCmdFillShape, drawCmdImage, drawCmdGPUTexture, drawCmdGlyphMaskText}, 1},
		{"image over texture", []drawCommandKind{drawCmdGPUTexture, drawCmdImage}, 2},
		{"shape over texture", []drawCommandKind{drawCmdGPUTexture, drawCmdFillShape}, 2},
		{"path over texture", []drawCommandKind{drawCmdGPUTexture, drawCmdText, drawCmdFillPath}, 2},
		{"texture over text", []drawCommandKind{drawCmdText, drawCmdGPUTexture}, 2},
		{"texture over glyphs", []drawCommandKind{drawCmdGlyphMaskText, drawCmdGPUTexture, drawCmdGPUTexture}, 2},
		{"between shapes", []drawCommandKind{drawCmdFillShape, drawCmdGPUTexture, drawCmdStrokeShape, drawCmdGPUTexture}, 2},
		{"no textures", []drawCommandKind{drawCmdText, drawCmdFillShape, drawCmdImage, drawCmdText}, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := groupKinds(tt.kinds...); len(got) != tt.want {
				t.Errorf("groups = %d %v, want %d", len(got), got, tt.want)
			}
		})
	}
}

// Each return to a lower draw tier must start a new group, including
// after the first split. Adjacent textures can still share the group.
func TestGPUTextureRepeatedTierChanges(t *testing.T) {
	got := groupKinds(drawCmdText, drawCmdGPUTexture, drawCmdGPUTexture,
		drawCmdImage, drawCmdGPUTexture, drawCmdGlyphMaskText, drawCmdGPUTexture)
	want := []int{1, 2, 3, 1}
	if !slices.Equal(got, want) {
		t.Fatalf("draws per group = %v, want %v", got, want)
	}
}
