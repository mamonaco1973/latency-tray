package tray

import (
	"encoding/binary"
	"testing"

	"github.com/mamonaco1973/latency-tray/internal/stats"
)

func TestICOStructure(t *testing.T) {
	icons := Icons()
	if len(icons) != 4 {
		t.Fatalf("want 4 icons, got %d", len(icons))
	}
	for st, b := range icons {
		le := binary.LittleEndian
		if le.Uint16(b[0:]) != 0 || le.Uint16(b[2:]) != 1 || int(le.Uint16(b[4:])) != len(iconSizes) {
			t.Fatalf("%v: bad ICONDIR", st)
		}
		for i, size := range iconSizes {
			e := b[6+16*i:]
			if int(e[0]) != size || int(e[1]) != size || le.Uint16(e[6:]) != 32 {
				t.Fatalf("%v entry %d: bad dims", st, i)
			}
			n, off := le.Uint32(e[8:]), le.Uint32(e[12:])
			if int(off+n) > len(b) {
				t.Fatalf("%v entry %d: out of bounds", st, i)
			}
			dib := b[off : off+n]
			if le.Uint32(dib[0:]) != 40 || int32(le.Uint32(dib[8:])) != int32(2*size) {
				t.Fatalf("%v entry %d: bad BITMAPINFOHEADER", st, i)
			}
		}
	}
}

func TestCircleColors(t *testing.T) {
	img := Circle(32, statusColor[stats.Red])
	center := img.NRGBAAt(16, 16)
	if center != statusColor[stats.Red] {
		t.Fatalf("center = %v", center)
	}
	if img.NRGBAAt(0, 0).A != 0 {
		t.Fatal("corner should be transparent")
	}
}
