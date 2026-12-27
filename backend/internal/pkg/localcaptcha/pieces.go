package localcaptcha

import (
	"image"
	"image/color"
	"math"
)

// Signed distance to a rounded body with two tabs and two sockets. The same
// outline cuts the hole and the loose piece, including the antialiased edge.
func outline(x, y float64) float64 {
	dx, dy := math.Abs(x-25.5)-20, math.Abs(y-34.5)-20
	body := math.Sqrt(max(dx, 0)*max(dx, 0)+max(dy, 0)*max(dy, 0)) + min(max(dx, dy), 0) - 4
	circle := func(cx, cy float64) float64 {
		return math.Sqrt((x-cx)*(x-cx)+(y-cy)*(y-cy)) - 8.5
	}
	tabs := min(body, circle(25.5, 10), circle(50, 34.5))
	return max(tabs, -circle(1, 34.5), -circle(25.5, 59))
}

func cutPiece(bg *image.RGBA, left, top int) *image.RGBA {
	piece := image.NewRGBA(image.Rect(0, 0, slideSize, slideSize))
	for y := range slideSize {
		for x := range slideSize {
			d := outline(float64(x)+.5, float64(y)+.5)
			if d >= .5 {
				continue
			}
			c := bg.RGBAAt(left+x, top+y)
			hole := color.RGBA{R: c.R/4 + 10, G: c.G/4 + 15, B: c.B/4 + 24, A: 255}
			if d > -1.5 {
				// RGBA stores premultiplied components, including the white rim.
				alpha := uint8(min(1, .5-d) * 255)
				c = color.RGBA{R: alpha, G: alpha, B: alpha, A: alpha}
				hole = color.RGBA{R: 230, G: 235, B: 243, A: 255}
			}
			piece.SetRGBA(x, y, c)
			bg.SetRGBA(left+x, top+y, hole)
		}
	}
	return piece
}

func cutDisk(bg *image.RGBA, angle int) *image.RGBA {
	const radius = diskSize / 2
	disk := image.NewRGBA(image.Rect(0, 0, diskSize, diskSize))
	sin, cos := math.Sincos(float64(angle) * math.Pi / 180)
	for y := range diskSize {
		for x := range diskSize {
			dx, dy := float64(x)+.5-radius, float64(y)+.5-radius
			r2 := dx*dx + dy*dy
			if r2 > radius*radius {
				continue
			}
			// In screen coordinates, sample clockwise to display the inverse
			// rotation. A clockwise CSS rotation by angle restores the scene.
			sx := Width/2 - .5 + cos*dx - sin*dy
			sy := Height/2 - .5 + sin*dx + cos*dy
			disk.SetRGBA(x, y, sample(bg, sx, sy))
		}
	}
	// Cover the source only after sampling the complete, untouched photograph.
	for y := range diskSize {
		for x := range diskSize {
			if disk.RGBAAt(x, y).A != 0 {
				bg.SetRGBA(Width/2-radius+x, Height/2-radius+y, color.RGBA{R: 24, G: 33, B: 52, A: 255})
			}
		}
	}
	return disk
}
