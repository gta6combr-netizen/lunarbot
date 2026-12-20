package commands

import (
	"bytes"
	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
	"image"
	"image/color"
	"image/draw"
	_ "image/jpeg"
	"image/png"
	"math"
	"strings"
	"unicode"
)

var (
	parsedBoldFont    *opentype.Font
	parsedRegularFont *opentype.Font

	colBG       = color.RGBA{13, 15, 26, 255}
	colCard     = color.RGBA{23, 27, 46, 255}
	colCardDark = color.RGBA{17, 20, 35, 255}
	colPurple   = color.RGBA{139, 92, 246, 255}
	colCyan     = color.RGBA{56, 189, 248, 255}
	colRose     = color.RGBA{244, 63, 94, 255}
	colEmerald  = color.RGBA{16, 185, 129, 255}
	colAmber    = color.RGBA{245, 158, 11, 255}
	colText     = color.RGBA{241, 245, 249, 255}
	colMuted    = color.RGBA{148, 163, 184, 255}
	colGrid     = color.RGBA{51, 65, 85, 255}
)

func init() {
	parsedBoldFont, _ = opentype.Parse(gobold.TTF)
	parsedRegularFont, _ = opentype.Parse(goregular.TTF)
}

func makeFace(bold bool, size float64) font.Face {
	f := parsedRegularFont
	if bold {
		f = parsedBoldFont
	}
	if f == nil {
		return nil
	}
	face, _ := opentype.NewFace(f, &opentype.FaceOptions{
		Size:    size,
		DPI:     72,
		Hinting: font.HintingFull,
	})
	return face
}

func stripEmojiForFont(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r <= 0x024F || r == '•' || r == '—' || r == '–' || unicode.IsSpace(r) || (r >= 0x2000 && r <= 0x206F) {
			b.WriteRune(r)
		}
	}
	return strings.TrimSpace(b.String())
}

func fillRect(img *image.RGBA, x, y, w, h int, c color.RGBA) {
	draw.Draw(img, image.Rect(x, y, x+w, y+h), &image.Uniform{c}, image.Point{}, draw.Src)
}

func fillRoundedRect(img *image.RGBA, x, y, w, h, r int, c color.RGBA) {
	for py := y; py < y+h; py++ {
		for px := x; px < x+w; px++ {
			dx, dy := 0, 0
			if px < x+r && py < y+r {
				dx, dy = (x+r)-px, (y+r)-py
			} else if px >= x+w-r && py < y+r {
				dx, dy = px-(x+w-r-1), (y+r)-py
			} else if px < x+r && py >= y+h-r {
				dx, dy = (x+r)-px, py-(y+h-r-1)
			} else if px >= x+w-r && py >= y+h-r {
				dx, dy = px-(x+w-r-1), py-(y+h-r-1)
			}
			if dx*dx+dy*dy <= r*r {
				img.SetRGBA(px, py, c)
			}
		}
	}
}

func drawThickLine(img *image.RGBA, x0, y0, x1, y1, thickness int, c color.RGBA) {
	dx := float64(x1 - x0)
	dy := float64(y1 - y0)
	steps := int(math.Max(math.Abs(dx), math.Abs(dy))) + 1
	rad := thickness / 2
	for i := 0; i <= steps; i++ {
		t := float64(i) / float64(steps)
		cx := int(math.Round(float64(x0) + dx*t))
		cy := int(math.Round(float64(y0) + dy*t))
		for oy := -rad; oy <= rad; oy++ {
			for ox := -rad; ox <= rad; ox++ {
				if ox*ox+oy*oy <= rad*rad+1 {
					img.SetRGBA(cx+ox, cy+oy, c)
				}
			}
		}
	}
}

func drawCircleRing(img *image.RGBA, cx, cy, r, thickness int, c color.RGBA) {
	rIn := float64(r - thickness/2)
	rOut := float64(r + thickness/2)
	for py := cy - r - thickness; py <= cy+r+thickness; py++ {
		for px := cx - r - thickness; px <= cx+r+thickness; px++ {
			d := math.Hypot(float64(px-cx), float64(py-cy))
			if d >= rIn && d <= rOut {
				img.SetRGBA(px, py, c)
			}
		}
	}
}

func drawText(img *image.RGBA, face font.Face, x, y int, c color.RGBA, text string) {
	if face == nil {
		return
	}
	d := &font.Drawer{
		Dst:  img,
		Src:  image.NewUniform(c),
		Face: face,
		Dot:  fixed.P(x, y),
	}
	d.DrawString(text)
}

func drawCenteredText(img *image.RGBA, face font.Face, cx, y int, c color.RGBA, text string) {
	if face == nil {
		return
	}
	w := font.MeasureString(face, text).Ceil()
	drawText(img, face, cx-w/2, y, c, text)
}

func wrapText(face font.Face, text string, maxWidth int) []string {
	text = stripEmojiForFont(text)
	if text == "" {
		return nil
	}
	var splitWords []string
	for _, w := range strings.Fields(text) {
		if face == nil || font.MeasureString(face, w).Ceil() <= maxWidth {
			splitWords = append(splitWords, w)
			continue
		}
		var chunk string
		for _, r := range w {
			cand := chunk + string(r)
			if chunk != "" && font.MeasureString(face, cand).Ceil() > maxWidth {
				splitWords = append(splitWords, chunk)
				chunk = string(r)
			} else {
				chunk = cand
			}
		}
		if chunk != "" {
			splitWords = append(splitWords, chunk)
		}
	}
	if len(splitWords) == 0 {
		return nil
	}
	var lines []string
	cur := splitWords[0]
	for _, w := range splitWords[1:] {
		cand := cur + " " + w
		if face != nil && font.MeasureString(face, cand).Ceil() > maxWidth {
			lines = append(lines, cur)
			cur = w
		} else {
			cur = cand
		}
	}
	lines = append(lines, cur)
	return lines
}

func encodePNG(img image.Image) ([]byte, error) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
