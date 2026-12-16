package tray

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"math"

	"github.com/mamonaco1973/latency-tray/internal/stats"
)

// Status colors. The status steps (good / warning / critical) are kept
// apart from chart series colors so the icon never looks like a series.
var statusColor = map[stats.Status]color.NRGBA{
	stats.Green: {0x0a, 0xac, 0x23, 0xff},
	stats.Amber: {0xfb, 0xb3, 0x15, 0xff},
	stats.Red:   {0xdc, 0x3c, 0x3d, 0xff},
	stats.Grey:  {0x8a, 0x8a, 0x8a, 0xff},
}

// iconSizes covers 100%..200% display scaling for the notification area.
var iconSizes = []int{16, 20, 24, 32, 40, 48, 64}

// Circle draws an anti-aliased filled circle with a darker 1px rim, so it
// reads on both light and dark taskbars.
func Circle(size int, c color.NRGBA) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	rim := color.NRGBA{uint8(float64(c.R) * 0.6), uint8(float64(c.G) * 0.6), uint8(float64(c.B) * 0.6), 0xff}
	cx, cy := float64(size)/2, float64(size)/2
	r := float64(size)/2 - 0.5
	rimW := math.Max(1, float64(size)/16)
	const ss = 4 // supersampling per axis
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			var in, inFill int
			for sy := 0; sy < ss; sy++ {
				for sx := 0; sx < ss; sx++ {
					px := float64(x) + (float64(sx)+0.5)/ss
					py := float64(y) + (float64(sy)+0.5)/ss
					d := math.Hypot(px-cx, py-cy)
					if d <= r {
						in++
						if d <= r-rimW {
							inFill++
						}
					}
				}
			}
			if in == 0 {
				continue
			}
			// Blend rim and fill by how much of the pixel is fill.
			t := float64(inFill) / float64(in)
			mix := func(a, b uint8) uint8 { return uint8(float64(a)*t + float64(b)*(1-t) + 0.5) }
			img.SetNRGBA(x, y, color.NRGBA{
				mix(c.R, rim.R), mix(c.G, rim.G), mix(c.B, rim.B),
				uint8(255 * float64(in) / (ss * ss)),
			})
		}
	}
	return img
}

// ICO encodes images as a .ico file with 32-bit BGRA DIB entries (the
// format LoadImage reads on every supported Windows version).
func ICO(imgs []*image.NRGBA) []byte {
	var hdr, body bytes.Buffer
	le := binary.LittleEndian
	binary.Write(&hdr, le, [3]uint16{0, 1, uint16(len(imgs))})
	offset := 6 + 16*len(imgs)
	for _, img := range imgs {
		w, h := img.Bounds().Dx(), img.Bounds().Dy()
		maskStride := ((w + 31) / 32) * 4
		dib := dibBytes(img, maskStride)
		dim := func(v int) uint8 {
			if v >= 256 {
				return 0
			}
			return uint8(v)
		}
		hdr.WriteByte(dim(w))
		hdr.WriteByte(dim(h))
		hdr.WriteByte(0)                   // palette colors
		hdr.WriteByte(0)                   // reserved
		binary.Write(&hdr, le, uint16(1))  // planes
		binary.Write(&hdr, le, uint16(32)) // bits per pixel
		binary.Write(&hdr, le, uint32(len(dib)))
		binary.Write(&hdr, le, uint32(offset))
		offset += len(dib)
		body.Write(dib)
	}
	return append(hdr.Bytes(), body.Bytes()...)
}

func dibBytes(img *image.NRGBA, maskStride int) []byte {
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	var b bytes.Buffer
	le := binary.LittleEndian
	// BITMAPINFOHEADER; height is doubled to include the AND mask.
	binary.Write(&b, le, struct {
		Size                   uint32
		Width, Height          int32
		Planes, BitCount       uint16
		Compression, SizeImage uint32
		XPels, YPels           int32
		ClrUsed, ClrImportant  uint32
	}{40, int32(w), int32(2 * h), 1, 32, 0, uint32(w*h*4 + maskStride*h), 0, 0, 0, 0})
	for y := h - 1; y >= 0; y-- { // bottom-up rows
		for x := 0; x < w; x++ {
			c := img.NRGBAAt(x, y)
			b.Write([]byte{c.B, c.G, c.R, c.A})
		}
	}
	b.Write(make([]byte, maskStride*h)) // AND mask: all zero, alpha decides
	return b.Bytes()
}

// Icons returns the .ico bytes for every status.
func Icons() map[stats.Status][]byte {
	out := map[stats.Status][]byte{}
	for st, c := range statusColor {
		var imgs []*image.NRGBA
		for _, s := range iconSizes {
			imgs = append(imgs, Circle(s, c))
		}
		out[st] = ICO(imgs)
	}
	return out
}
