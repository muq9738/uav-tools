package videoframes

import (
	"bytes"
	"context"
	"image"
	"math"
	"testing"
)

func TestSubpixelFusionAgainstKnownScene(t *testing.T) {
	const w, h = 161, 123
	// Band-limited detail with independent texture in both directions. Render
	// each observation at a known displacement, then compare to the 2× truth.
	scene := func(x, y float64) float64 {
		return 124 + 18*math.Cos(.31*x+.09*y) + 20*math.Sin(.57*y-.19*x) + 17*math.Cos(2.3*x+.13*y) + 12*math.Sin(1.78*y+.27*x) + 10*math.Sin(.08*x+.04*y)
	}
	frame := func(dx, dy float64) *image.YCbCr {
		f := image.NewYCbCr(image.Rect(0, 0, w, h), image.YCbCrSubsampleRatio420)
		for y := range h {
			for x := range w {
				f.Y[y*w+x] = byte(math.Round(scene(float64(x)-dx, float64(y)-dy)))
			}
		}
		return f
	}
	ref := frame(0, 0)
	base, _, err := fuse2x(context.Background(), ref, nil)
	if err != nil {
		t.Fatal(err)
	}
	out, used, err := fuse2x(context.Background(), ref, []*image.YCbCr{frame(.5, 0), frame(0, .5), frame(.5, .5), frame(-.5, .5)})
	if err != nil || !used {
		t.Fatalf("missing fusion: %v", err)
	}
	var single, multi float64
	var n int
	for y := 16; y < 2*h-16; y++ {
		for x := 16; x < 2*w-16; x++ {
			truth := scene(float64(x)/2-.25, float64(y)/2-.25)
			i := y*out.YStride + x
			single += math.Pow(float64(base.Y[i])-truth, 2)
			multi += math.Pow(float64(out.Y[i])-truth, 2)
			n++
		}
	}
	t.Logf("luminance RMSE: single %.3f, multi %.3f", math.Sqrt(single/float64(n)), math.Sqrt(multi/float64(n)))
	if multi >= single*.98 {
		t.Fatal("registered observations did not improve reconstruction")
	}
	blank := image.NewYCbCr(ref.Rect, ref.SubsampleRatio)
	fallback, used, err := fuse2x(context.Background(), ref, []*image.YCbCr{blank})
	if err != nil || used || !bytes.Equal(base.Y, fallback.Y) {
		t.Fatalf("scene cut must fall back to centre frame: %v", err)
	}
}
