// Package localcaptcha generates image challenges locally. Only Puzzle may be sent to a client.
package localcaptcha

import (
	"errors"
	"image"
)

const (
	KindSlide  = "slide"
	KindClick  = "click"
	KindRotate = "rotate"

	Width           = 360
	Height          = 200
	slideSize       = 60
	diskSize        = 144
	fragmentSize    = 48
	fragmentCount   = 3
	slideTolerance  = 5
	rotateTolerance = 6
	clickRadius     = 21
)

// Puzzle uses pixels in the original Width × Height image, before CSS scaling.
type Puzzle struct {
	Kind      string   `json:"kind"`
	Image     string   `json:"image"`
	Piece     string   `json:"piece,omitempty"`
	PieceY    int      `json:"piece_y,omitempty"`
	PieceSize int      `json:"piece_size,omitempty"`
	Fragments []string `json:"fragments,omitempty"`
}

type Point struct {
	X int `json:"x"`
	Y int `json:"y"`
}

// Solution is stored server-side with the one-time challenge.
type Solution struct {
	Kind   string  `json:"kind"`
	X      int     `json:"x,omitempty"`
	Angle  int     `json:"angle,omitempty"`
	Points []Point `json:"points,omitempty"`
}

type Answer struct {
	X      int     `json:"x,omitempty"`
	Angle  int     `json:"angle,omitempty"`
	Points []Point `json:"points,omitempty"`
}

// Generate returns a display payload and a separate, private solution.
func Generate(kind string) (Puzzle, Solution, error) {
	if kind != KindSlide && kind != KindClick && kind != KindRotate {
		return Puzzle{}, Solution{}, errors.New("unsupported captcha kind")
	}
	bg, err := background()
	if err != nil {
		return Puzzle{}, Solution{}, err
	}
	p, s := Puzzle{Kind: kind}, Solution{Kind: kind}
	var piece *image.RGBA
	switch kind {
	case KindSlide:
		p.PieceSize = slideSize
		p.PieceY = randomBetween(10, Height-slideSize-10)
		s.X = randomBetween(slideSize+12, Width-slideSize-12)
		piece = cutPiece(bg, s.X, p.PieceY)
	case KindRotate:
		p.PieceSize = diskSize
		s.Angle = randomBetween(24, 360-24)
		piece = cutDisk(bg, s.Angle)
	case KindClick:
		s.Points = landmarks(bg)
		for _, pt := range s.Points {
			origin := image.Pt(pt.X-fragmentSize/2, pt.Y-fragmentSize/2)
			crop := bg.SubImage(image.Rectangle{Min: origin, Max: origin.Add(image.Pt(fragmentSize, fragmentSize))})
			fragment, err := encodeJPEG(crop)
			if err != nil {
				return Puzzle{}, Solution{}, err
			}
			p.Fragments = append(p.Fragments, fragment)
		}
	}
	if piece != nil {
		p.Piece, err = encodePNG(piece)
		if err != nil {
			return Puzzle{}, Solution{}, err
		}
	}
	p.Image, err = encodeJPEG(bg)
	if err != nil {
		return Puzzle{}, Solution{}, err
	}
	return p, s, nil
}

// Check uses the stored challenge type. Bounds are checked before subtracting
// client-provided integers, so invalid values cannot overflow a distance test.
func Check(s Solution, a Answer) bool {
	switch s.Kind {
	case KindSlide:
		return a.Angle == 0 && len(a.Points) == 0 && s.X > slideTolerance && s.X <= Width-slideSize &&
			a.X > 0 && a.X <= Width-slideSize && a.X >= s.X-slideTolerance && a.X <= s.X+slideTolerance
	case KindRotate:
		return a.X == 0 && len(a.Points) == 0 && s.Angle > rotateTolerance && s.Angle < 360-rotateTolerance &&
			a.Angle >= s.Angle-rotateTolerance && a.Angle <= s.Angle+rotateTolerance
	case KindClick:
		if a.X != 0 || a.Angle != 0 || len(a.Points) != fragmentCount || len(s.Points) != fragmentCount {
			return false
		}
		for i, pt := range a.Points {
			want := s.Points[i]
			if pt.X <= 0 || pt.X >= Width || pt.Y <= 0 || pt.Y >= Height ||
				want.X < fragmentSize/2 || want.X > Width-fragmentSize/2 || want.Y < fragmentSize/2 || want.Y > Height-fragmentSize/2 ||
				distanceSquared(pt, want) > clickRadius*clickRadius {
				return false
			}
		}
		return true
	default:
		return false
	}
}

func distanceSquared(a, b Point) int {
	dx, dy := a.X-b.X, a.Y-b.Y
	return dx*dx + dy*dy
}
