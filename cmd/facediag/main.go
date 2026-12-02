// Command facediag runs the face pipeline on one image, optionally cropping a
// region first, so the person-box path can be checked outside the daemon.
package main

import (
	"flag"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"os"

	"kanjia/internal/face"
)

func main() {
	img := flag.String("img", "", "image path")
	lib := flag.String("lib", "/vol5/1000/kanjia/lib/libonnxruntime.so", "onnxruntime library")
	det := flag.String("det", "/vol5/1000/kanjia/models/yunet.onnx", "detector model")
	rec := flag.String("rec", "/vol5/1000/kanjia/models/sface.onnx", "recognizer model")
	x := flag.Float64("x", -1, "crop x (pixels, -1 = whole image)")
	y := flag.Float64("y", 0, "crop y")
	w := flag.Float64("w", 0, "crop width")
	h := flag.Float64("h", 0, "crop height")
	minSide := flag.Float64("min-side", 320, "upscale the crop until its short side reaches this")
	flag.Parse()

	fh, err := os.Open(*img)
	if err != nil {
		fmt.Println("open:", err)
		os.Exit(1)
	}
	src, _, err := image.Decode(fh)
	fh.Close()
	if err != nil {
		fmt.Println("decode:", err)
		os.Exit(1)
	}
	b := src.Bounds()
	W, H := b.Dx(), b.Dy()
	rgb := make([]byte, W*H*3)
	for yy := 0; yy < H; yy++ {
		for xx := 0; xx < W; xx++ {
			r, g, bl, _ := src.At(b.Min.X+xx, b.Min.Y+yy).RGBA()
			o := (yy*W + xx) * 3
			rgb[o], rgb[o+1], rgb[o+2] = byte(r>>8), byte(g>>8), byte(bl>>8)
		}
	}
	fmt.Printf("image %dx%d\n", W, H)

	if *x >= 0 {
		box := face.Box{X: *x, Y: *y, W: *w, H: *h}
		crop, cw, ch := face.CropRGB(rgb, W, H, box)
		if crop == nil {
			fmt.Println("crop failed")
			os.Exit(1)
		}
		scale := 1.0
		if short := float64(min(cw, ch)); short < *minSide {
			scale = *minSide / short
			if scale > 4 {
				scale = 4
			}
		}
		if scale > 1.01 {
			nw, nh := int(float64(cw)*scale), int(float64(ch)*scale)
			if up := face.ResizeRGB(crop, cw, ch, nw, nh); up != nil {
				crop, cw, ch = up, nw, nh
			}
		}
		fmt.Printf("crop %dx%d scale %.2f\n", cw, ch, scale)
		rgb, W, H = crop, cw, ch
	}

	eng, err := face.New(face.Options{LibPath: *lib, DetModel: *det, RecModel: *rec, MinScore: 0.5})
	if err != nil {
		fmt.Println("engine:", err)
		os.Exit(1)
	}
	defer eng.Close()
	got, err := eng.DetectAndEmbed(rgb, W, H)
	if err != nil {
		fmt.Println("detect:", err)
		os.Exit(1)
	}
	fmt.Printf("faces %d\n", len(got))
	for _, c := range got {
		fmt.Printf("  score %.3f box %.0f,%.0f %.0fx%.0f vec %d\n",
			c.Face.Score, c.Face.Box.X, c.Face.Box.Y, c.Face.Box.W, c.Face.Box.H, len(c.Vec))
	}
}
