# Trogon Canvas

Draw shapes, paths, text, images and SVG in 2D from Go, without cgo. It renders on the CPU by default and on the GPU when you ask for it. The result goes to an image or a window.

[Documentation](https://trogonengine.github.io/docs/canvas/) · [All modules](https://trogonengine.github.io/docs/#modules) · [Canvas v0.1.0-alpha.1](changelogs/v0.1.0-alpha.1.md) · [Upstream changelog](CHANGELOG.md) · Fork of [gogpu/gg](https://github.com/gogpu/gg)

**Requirements:** Go 1.27 or newer

## Install

```sh
go get github.com/trogonengine/canvas@latest
```

The package name is `gg`.

## Draw a picture

```go
package main

import (
    "github.com/trogonengine/canvas"
    "github.com/trogonengine/canvas/text"
)

func main() {
    // Create drawing context
    dc := gg.NewContext(512, 512)
    defer dc.Close()

    dc.ClearWithColor(gg.White)

    // Draw shapes
    dc.SetHexColor("#3498db")
    dc.DrawCircle(256, 256, 100)
    dc.Fill()

    // Render text
    source, _ := text.NewFontSourceFromFile("arial.ttf")
    defer source.Close()

    dc.SetFont(source.Face(32))
    dc.SetColor(gg.Black)
    dc.DrawString("Hello, Trogon!", 180, 260)

    dc.SavePNG("output.png")
}
```

Point `NewFontSourceFromFile` at a font on your machine. The [text](https://github.com/TrogonEngine/text/tree/main/fonts) module has free ones.

## Draw on the GPU

```go
import _ "github.com/trogonengine/canvas/gpu"
```

With this import, drawing uses the GPU when there is one and the CPU otherwise. To draw straight to a window, see the [window example](examples/gogpu_integration/).

## What it does

| Area | Features |
| --- | --- |
| Drawing | Shapes, Bézier paths, strokes, clips, gradients, 29 blend modes, layers and masks |
| Text | Shaping, font fallback, variable fonts, color emoji, outlines, and aliased or LCD text |
| Images | PNG, JPEG and WebP, mipmaps and affine transforms |
| SVG | Parsing and drawing SVG files and paths |
| Scenes | A [retained scene](scene) that redraws only what changed |
| Recording | [Record](recording) drawing commands and play them back on another backend |

## Documentation

- [Guide](docs/GUIDE.md): each feature with code, performance and debugging
- [Architecture](docs/ARCHITECTURE.md)
- [Roadmap](ROADMAP.md)
- [Contributing](CONTRIBUTING.md)

## License

[MIT](LICENSE) · GoGPU contributors.
