# Get started with Trogon Canvas

Draw shapes, paths, text, images and SVG in 2D from Go, without cgo. It renders on the CPU by default and on the GPU when you ask for it. The result goes to an image or a window.

[Documentation](https://trogonengine.github.io/docs/canvas/) · [All modules](https://trogonengine.github.io/docs/#modules) · [Canvas v0.1.0-alpha.1](changelogs/v0.1.0-alpha.1.md) · [Upstream changelog](CHANGELOG.md) · Fork of [gogpu/gg](https://github.com/gogpu/gg)

## Install

In a new directory, run `go mod init example.com/drawing` first. Inside a Go module, run the following command.

```sh
go get github.com/trogonengine/canvas@latest
```

The package name is `gg`.

## Draw a picture

Save this program as `main.go`. It uses the Go Regular font bundled with `golang.org/x/image`, so it runs without a system font file.

```go
package main

import (
	"log"

	"github.com/trogonengine/canvas"
	"github.com/trogonengine/canvas/text"
	"golang.org/x/image/font/gofont/goregular"
)

func main() {
	source, err := text.NewFontSource(goregular.TTF)
	if err != nil {
		log.Fatal(err)
	}
	defer source.Close()

	dc := gg.NewContext(512, 512)
	defer dc.Close()
	dc.ClearWithColor(gg.White)
	dc.SetHexColor("#3498db")
	dc.DrawCircle(256, 256, 128)
	dc.Fill()

	dc.SetFont(source.Face(32))
	dc.SetColor(gg.Black)
	dc.DrawString("Hello, Trogon!", 156, 268)

	if err := dc.SavePNG("output.png"); err != nil {
		log.Fatal(err)
	}
}
```

Run `go run .` and open `output.png`. To use a local font instead, replace `text.NewFontSource(goregular.TTF)` with `text.NewFontSourceFromFile("your-font.ttf")` and remove the `goregular` import. The [text](https://github.com/TrogonEngine/text/tree/main/fonts) module has free fonts.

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
