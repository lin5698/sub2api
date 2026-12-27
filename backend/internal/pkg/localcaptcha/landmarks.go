package localcaptcha

import (
	"image"
	"slices"
)

// A coarse, smoothed 4×4 colour grid captures both contrast and layout, so a
// textured roof is less likely to be mistaken for another patch of the roof.
type patch struct {
	center Point
	colors [48]int
	score  int
}

func describe(bg *image.RGBA, center Point) patch {
	p := patch{center: center}
	var sum [3]int
	for i := range 16 {
		x, y := center.X+(i%4)*12-18, center.Y+(i/4)*12-18
		cell := p.colors[3*i : 3*i+3]
		for dy := -4; dy <= 4; dy += 4 {
			for dx := -4; dx <= 4; dx += 4 {
				c := bg.RGBAAt(x+dx, y+dy)
				cell[0] += int(c.R)
				cell[1] += int(c.G)
				cell[2] += int(c.B)
			}
		}
		for j := range cell {
			cell[j] /= 9
			sum[j] += cell[j]
		}
	}
	for i, v := range p.colors {
		delta := v - sum[i%3]/16
		p.score += delta * delta
	}
	return p
}

func overlap(a, b Point) bool {
	return a.X-b.X < fragmentSize && b.X-a.X < fragmentSize && a.Y-b.Y < fragmentSize && b.Y-a.Y < fragmentSize
}

func (p *patch) difference(other *patch) int {
	diff := 0
	for i, v := range p.colors {
		d := v - other.colors[i]
		diff += d * d
	}
	return diff
}

func landmarks(bg *image.RGBA) []Point {
	// Jitter one candidate per cell. A chosen square rules out at most four
	// of the nine columns, leaving room even after two non-overlapping picks.
	const cols, rows = 9, 5
	const cellWidth, cellHeight = (Width - fragmentSize) / cols, (Height - fragmentSize) / rows
	var candidates [cols * rows]patch
	for i := range candidates {
		x := (Width-cols*cellWidth)/2 + (i%cols)*cellWidth + randomBetween(0, cellWidth-1)
		y := (Height-rows*cellHeight)/2 + (i/cols)*cellHeight + randomBetween(0, cellHeight-1)
		candidates[i] = describe(bg, Point{X: x, Y: y})
	}
	for i := range candidates {
		p := &candidates[i]
		// Discount repeated patterns as well as very flat regions such as sky.
		for j := range candidates {
			other := &candidates[j]
			if overlap(p.center, other.center) {
				continue
			}
			p.score = min(p.score, p.difference(other))
		}
	}
	pool := candidates[:]
	points := make([]Point, 0, fragmentCount)
	for range fragmentCount {
		slices.SortFunc(pool, func(a, b patch) int { return b.score - a.score })
		chosen := pool[randomBetween(0, (len(pool)-1)/8)]
		points = append(points, chosen.center)
		pool = slices.DeleteFunc(pool, func(p patch) bool { return overlap(p.center, chosen.center) })
		// Prefer hints that look different from the ones already shown.
		for i := range pool {
			pool[i].score = min(pool[i].score, pool[i].difference(&chosen)/4)
		}
	}
	return points
}
