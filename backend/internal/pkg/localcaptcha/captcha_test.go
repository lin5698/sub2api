package localcaptcha

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"math"
	"slices"
	"strings"
	"testing"
)

func TestGenerate(t *testing.T) {
	if _, _, err := Generate("unknown"); err == nil {
		t.Fatal("unsupported kind accepted")
	}
	for _, kind := range []string{KindSlide, KindClick, KindRotate} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			for range 4 {
				p, s, err := Generate(kind)
				if err != nil {
					t.Fatal(err)
				}
				if p.Kind != kind || s.Kind != kind {
					t.Fatal("challenge kind changed")
				}
				raw, err := json.Marshal(p)
				if err != nil {
					t.Fatal(err)
				}
				var public map[string]json.RawMessage
				if err := json.Unmarshal(raw, &public); err != nil {
					t.Fatal(err)
				}
				for key := range public {
					if !slices.Contains([]string{"kind", "image", "piece", "piece_y", "piece_size", "fragments"}, key) {
						t.Fatalf("unexpected public field %q", key)
					}
				}
				raw, err = json.Marshal(s)
				if err != nil {
					t.Fatal(err)
				}
				var stored Solution
				if err := json.Unmarshal(raw, &stored); err != nil {
					t.Fatal(err)
				}
				if !Check(stored, Answer{X: s.X, Angle: s.Angle, Points: s.Points}) || Check(stored, Answer{}) {
					t.Fatal("solution failed round trip or empty answer passed")
				}
				bg := decodeImage(t, p.Image, "jpeg", 360, 200)
				switch kind {
				case KindSlide:
					if p.PieceSize != 60 || p.PieceY < 0 || p.PieceY+p.PieceSize > 200 || s.X < p.PieceSize || s.X+p.PieceSize > 360 {
						t.Fatal("piece position is unreachable or overlaps the initial position")
					}
					piece := decodeImage(t, p.Piece, "png", 60, 60)
					_, _, _, alpha := piece.At(0, 0).RGBA()
					if alpha != 0 {
						t.Fatal("unexpected opaque corner on puzzle piece")
					}
					if luminance(bg, s.X+25, p.PieceY+34) > 115 {
						t.Fatal("missing cutout at the solution")
					}
				case KindRotate:
					if p.PieceSize != 144 || s.Angle < 20 || s.Angle > 340 {
						t.Fatal("unusable rotation or disc size")
					}
					disk := decodeImage(t, p.Piece, "png", 144, 144)
					_, _, _, corner := disk.At(0, 0).RGBA()
					_, _, _, center := disk.At(72, 72).RGBA()
					if corner != 0 || center != 65535 || luminance(bg, 180, 100) > 50 {
						t.Fatal("disc transparency or center mask missing")
					}
				case KindClick:
					if len(p.Fragments) != 3 || len(s.Points) != 3 {
						t.Fatal("expected three ordered crops")
					}
					for i, pt := range s.Points {
						crop := decodeImage(t, p.Fragments[i], "jpeg", 48, 48)
						bounds := image.Rect(pt.X-24, pt.Y-24, pt.X+24, pt.Y+24)
						if !bounds.In(bg.Bounds()) {
							t.Fatal("crop outside background")
						}
						for _, other := range s.Points[:i] {
							if bounds.Overlaps(image.Rect(other.X-24, other.Y-24, other.X+24, other.Y+24)) {
								t.Fatal("overlapping hints")
							}
						}
						// Compare the independently compressed crop and photograph.
						var total float64
						for y := range 48 {
							for x := range 48 {
								total += math.Abs(luminance(bg, bounds.Min.X+x, bounds.Min.Y+y) - luminance(crop, x, y))
							}
						}
						if total/(48*48) > 12 {
							t.Errorf("hint %d does not show the stored location", i)
						}
					}
				}
			}
		})
	}
}

func decodeImage(t *testing.T, uri, format string, w, h int) image.Image {
	t.Helper()
	payload, ok := strings.CutPrefix(uri, "data:image/"+format+";base64,")
	if !ok {
		t.Fatalf("expected an inline %s image", format)
	}
	raw, err := base64.StdEncoding.DecodeString(payload)
	if err != nil {
		t.Fatal(err)
	}
	img, got, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if got != format || img.Bounds() != image.Rect(0, 0, w, h) {
		t.Fatalf("unexpected %s dimensions %v", got, img.Bounds())
	}
	return img
}

func luminance(img image.Image, x, y int) float64 {
	l, _, _, _ := color.GrayModel.Convert(img.At(x, y)).RGBA()
	return float64(l >> 8)
}

func TestCutoutsRestoreOriginal(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 360, 200))
	red := color.RGBA{R: 255, A: 255}
	img.SetRGBA(105, 54, red)
	piece := cutPiece(img, 80, 20)
	if piece.RGBAAt(25, 34) != red || img.RGBAAt(105, 54) == red {
		t.Fatal("slide piece does not contain the missing detail at its declared offset")
	}
	// The marker to the right of center must start above center when the
	// required clockwise correction is 90 degrees, and below it for 270.
	for angle, at := range map[int]image.Point{90: image.Pt(72, 21), 270: image.Pt(71, 122)} {
		img.SetRGBA(230, 100, red)
		disk := cutDisk(img, angle)
		if disk.RGBAAt(at.X, at.Y) != red || img.RGBAAt(230, 100) == red {
			t.Fatalf("incorrect %d-degree rotation or unmasked answer", angle)
		}
	}
}

func TestCheck(t *testing.T) {
	slide := Solution{Kind: KindSlide, X: 120}
	rotation := Solution{Kind: KindRotate, Angle: 275}
	clicks := Solution{Kind: KindClick, Points: []Point{{58, 75}, {150, 135}, {270, 58}}}
	for _, tc := range []struct {
		name     string
		solution Solution
		answer   Answer
		want     bool
	}{
		{"slide near left", slide, Answer{X: 115}, true},
		{"slide near right", slide, Answer{X: 125}, true},
		{"slide too far", slide, Answer{X: 126}, false},
		{"slide overflow", slide, Answer{X: math.MinInt}, false},
		{"extra answer type", slide, Answer{X: 120, Angle: 275}, false},
		{"rotation near target", rotation, Answer{Angle: 269}, true},
		{"rotation too far", rotation, Answer{Angle: 282}, false},
		{"rotation out of range", rotation, Answer{Angle: 635}, false},
		{"rotation overflow", rotation, Answer{Angle: math.MaxInt}, false},
		{"near clicks", clicks, Answer{Points: []Point{{79, 75}, {150, 120}, {265, 57}}}, true},
		{"far click", clicks, Answer{Points: []Point{{79, 76}, {150, 135}, {270, 58}}}, false},
		{"reordered clicks", clicks, Answer{Points: []Point{{150, 135}, {58, 75}, {270, 58}}}, false},
		{"missing click", clicks, Answer{Points: clicks.Points[:2]}, false},
		{"extra click", clicks, Answer{Points: []Point{{58, 75}, {150, 135}, {270, 58}, {270, 58}}}, false},
		{"invalid click", clicks, Answer{Points: []Point{{math.MinInt, 75}, {150, 135}, {270, 58}}}, false},
		{"empty slide", Solution{Kind: KindSlide}, Answer{}, false},
		{"empty rotation", Solution{Kind: KindRotate}, Answer{}, false},
		{"empty clicks", Solution{Kind: KindClick}, Answer{}, false},
		{"unknown", Solution{Kind: "wrong", X: 120}, Answer{X: 120}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := Check(tc.solution, tc.answer); got != tc.want {
				t.Fatalf("Check = %v, want %v", got, tc.want)
			}
		})
	}
}

func BenchmarkGenerate(b *testing.B) {
	for _, kind := range []string{KindSlide, KindClick, KindRotate} {
		b.Run(kind, func(b *testing.B) {
			b.ReportAllocs()
			b.RunParallel(func(pb *testing.PB) {
				for pb.Next() {
					if _, _, err := Generate(kind); err != nil {
						b.Error(err)
						return
					}
				}
			})
		})
	}
}
