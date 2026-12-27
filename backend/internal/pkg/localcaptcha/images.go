package localcaptcha

import (
	"bytes"
	"crypto/rand"
	"embed"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"sync"
)

//go:embed photos/*.jpg
var photos embed.FS

// Decode once. Each request works on its own crop, never the shared originals.
var originals = sync.OnceValues(func() ([]*image.RGBA, error) {
	files, err := photos.ReadDir("photos")
	if err != nil {
		return nil, err
	}
	result := make([]*image.RGBA, 0, len(files))
	for _, file := range files {
		raw, err := photos.ReadFile("photos/" + file.Name())
		if err != nil {
			return nil, err
		}
		src, err := jpeg.Decode(bytes.NewReader(raw))
		if err != nil {
			return nil, fmt.Errorf("captcha photo %s: %w", file.Name(), err)
		}
		if src.Bounds().Dx() < Width || src.Bounds().Dy() < Height {
			return nil, fmt.Errorf("captcha photo %s is too small", file.Name())
		}
		dst := image.NewRGBA(src.Bounds())
		draw.Draw(dst, dst.Bounds(), src, image.Point{}, draw.Src)
		result = append(result, dst)
	}
	return result, nil
})

// randomBetween samples inclusive image coordinates and angles. Reject the
// partial final interval so all possible values have equal probability.
func randomBetween(low, high int) int {
	const span = 1 << 16
	n := high - low + 1
	for {
		var b [2]byte
		_, _ = rand.Read(b[:]) // crypto/rand.Read always fills the buffer or terminates the process.
		v := int(binary.BigEndian.Uint16(b[:]))
		if v < span-span%n {
			return low + v%n
		}
	}
}

func background() (*image.RGBA, error) {
	sources, err := originals()
	if err != nil {
		return nil, err
	}
	src := sources[randomBetween(0, len(sources)-1)]
	w, h := src.Bounds().Dx(), src.Bounds().Dy()
	// Crop at the same 9:5 aspect ratio and retain at least 80% of the width.
	maxUnit := min(w/9, h/5)
	unit := randomBetween(max(maxUnit-maxUnit/5, Width/9), maxUnit)
	left, top := randomBetween(0, w-9*unit), randomBetween(0, h-5*unit)
	scale := float64(9*unit) / Width
	flip := randomBetween(0, 1) == 1
	bg := image.NewRGBA(image.Rect(0, 0, Width, Height))
	for y := range Height {
		sy := float64(top) + (float64(y)+.5)*scale - .5
		for x := range Width {
			sx := float64(left) + (float64(x)+.5)*scale - .5
			dx := x
			if flip {
				dx = Width - 1 - x
			}
			bg.SetRGBA(dx, y, sample(src, sx, sy))
		}
	}
	return bg, nil
}

// Bilinear sampling keeps the background and the rotating edge smooth.
func sample(src *image.RGBA, x, y float64) color.RGBA {
	ix, iy := int(x), int(y)
	u, v := x-float64(ix), y-float64(iy)
	a, b := src.RGBAAt(ix, iy), src.RGBAAt(ix+1, iy)
	c, d := src.RGBAAt(ix, iy+1), src.RGBAAt(ix+1, iy+1)
	channel := func(a, b, c, d uint8) uint8 {
		return uint8((float64(a)*(1-u)+float64(b)*u)*(1-v) + (float64(c)*(1-u)+float64(d)*u)*v + .5)
	}
	return color.RGBA{R: channel(a.R, b.R, c.R, d.R), G: channel(a.G, b.G, c.G, d.G), B: channel(a.B, b.B, c.B, d.B), A: 255}
}

func encodeJPEG(img image.Image) (string, error) {
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 86}); err != nil {
		return "", err
	}
	return "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(buf.Bytes()), nil
}

// Reuse the deflate workspace across requests instead of allocating it for
// every small transparent piece. Concurrent encoders borrow separate buffers.
type pngPool struct{ sync.Pool }

func (p *pngPool) Get() *png.EncoderBuffer {
	buf, _ := p.Pool.Get().(*png.EncoderBuffer)
	return buf
}

func (p *pngPool) Put(buf *png.EncoderBuffer) { p.Pool.Put(buf) }

var pieceEncoder = png.Encoder{CompressionLevel: png.BestSpeed, BufferPool: &pngPool{}}

func encodePNG(img image.Image) (string, error) {
	var buf bytes.Buffer
	if err := pieceEncoder.Encode(&buf, img); err != nil {
		return "", err
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes()), nil
}
