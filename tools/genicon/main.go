// Command genicon writes the exe icon (a green status circle) as a PNG for
// go-winres, using the same drawing code as the tray icon:
//
//	go run ./tools/genicon cmd/latency-tray/winres/icon.png
package main

import (
	"image/color"
	"image/png"
	"log"
	"os"

	"github.com/mamonaco1973/latency-tray/internal/tray"
)

func main() {
	if len(os.Args) != 2 {
		log.Fatal("usage: genicon out.png")
	}
	f, err := os.Create(os.Args[1])
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, tray.Circle(256, color.NRGBA{0x0a, 0xac, 0x23, 0xff})); err != nil {
		log.Fatal(err)
	}
}
