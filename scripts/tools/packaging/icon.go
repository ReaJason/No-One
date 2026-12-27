package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
)

var windowsIconSizes = []int{16, 20, 24, 32, 40, 48, 64, 128, 256}

var requiredIconSizes = []int{16, 24, 32, 48, 64, 128, 256}

const (
	maxWindowsIconSize = 256
	linuxIconSize      = 512
)

type pngImage struct {
	data   []byte
	width  int
	height int
}

func decodeSquarePNG(src []byte) (*image.NRGBA, error) {
	img, err := png.Decode(bytes.NewReader(src))
	if err != nil {
		return nil, fmt.Errorf("icon must be a PNG: %w", err)
	}
	bounds := img.Bounds()
	if bounds.Dx() <= 0 || bounds.Dx() != bounds.Dy() {
		return nil, fmt.Errorf("icon must be square, got %dx%d", bounds.Dx(), bounds.Dy())
	}
	return toNRGBA(img), nil
}

func readMasterIcon(cfg appConfig) (*image.NRGBA, error) {
	src, err := os.ReadFile(cfg.iconPath())
	if err != nil {
		return nil, fmt.Errorf("read icon: %w", err)
	}
	return decodeSquarePNG(src)
}

func toNRGBA(img image.Image) *image.NRGBA {
	bounds := img.Bounds()
	if nrgba, ok := img.(*image.NRGBA); ok && bounds.Min.X == 0 && bounds.Min.Y == 0 {
		out := image.NewNRGBA(image.Rect(0, 0, bounds.Dx(), bounds.Dy()))
		copy(out.Pix, nrgba.Pix)
		return out
	}
	dst := image.NewNRGBA(image.Rect(0, 0, bounds.Dx(), bounds.Dy()))
	for y := range bounds.Dy() {
		for x := range bounds.Dx() {
			if c, ok := color.NRGBAModel.Convert(img.At(bounds.Min.X+x, bounds.Min.Y+y)).(color.NRGBA); ok {
				dst.SetNRGBA(x, y, c)
			}
		}
	}
	return dst
}

func resizeNRGBA(src *image.NRGBA, size int) *image.NRGBA {
	w, h := src.Bounds().Dx(), src.Bounds().Dy()
	dst := image.NewNRGBA(image.Rect(0, 0, size, size))
	if w == 0 || h == 0 {
		return dst
	}
	sx, sy := float64(w)/float64(size), float64(h)/float64(size)
	pix := src.Pix
	stride := src.Stride
	at := func(x, y int) (float64, float64, float64, float64) {
		x = min(max(x, 0), w-1)
		y = min(max(y, 0), h-1)
		i := y*stride + x*4
		a := float64(pix[i+3])
		return float64(pix[i]) * a, float64(pix[i+1]) * a, float64(pix[i+2]) * a, a
	}
	for y := range size {
		for x := range size {
			var r, g, b, a, n float64
			if sx >= 1 {
				x0, x1 := int(float64(x)*sx), max(int(float64(x+1)*sx), int(float64(x)*sx)+1)
				y0, y1 := int(float64(y)*sy), max(int(float64(y+1)*sy), int(float64(y)*sy)+1)
				for yy := y0; yy < y1; yy++ {
					for xx := x0; xx < x1; xx++ {
						cr, cg, cb, ca := at(xx, yy)
						r, g, b, a, n = r+cr, g+cg, b+cb, a+ca, n+1
					}
				}
			} else {
				fx, fy := (float64(x)+0.5)*sx-0.5, (float64(y)+0.5)*sy-0.5
				x0, y0 := int(fx), int(fy)
				dx, dy := fx-float64(x0), fy-float64(y0)
				for _, s := range [4]struct {
					x, y int
					wt   float64
				}{
					{x0, y0, (1 - dx) * (1 - dy)},
					{x0 + 1, y0, dx * (1 - dy)},
					{x0, y0 + 1, (1 - dx) * dy},
					{x0 + 1, y0 + 1, dx * dy},
				} {
					cr, cg, cb, ca := at(s.x, s.y)
					r += cr * s.wt
					g += cg * s.wt
					b += cb * s.wt
					a += ca * s.wt
					n += s.wt
				}
			}
			if a == 0 || n == 0 {
				continue
			}
			dst.SetNRGBA(x, y, color.NRGBA{
				R: uint8(r/a + 0.5),
				G: uint8(g/a + 0.5),
				B: uint8(b/a + 0.5),
				A: uint8(a/n + 0.5),
			})
		}
	}
	return dst
}

func encodePNG(img image.Image) ([]byte, error) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func renderIconPNGs(src *image.NRGBA) (map[int][]byte, error) {
	out := make(map[int][]byte, len(windowsIconSizes))
	for _, size := range windowsIconSizes {
		data, err := encodePNG(resizeNRGBA(src, size))
		if err != nil {
			return nil, fmt.Errorf("encode %dpx icon: %w", size, err)
		}
		out[size] = data
	}
	return out, nil
}

func writeWindowsIcons(cfg appConfig, outDir string) error {
	src, err := readMasterIcon(cfg)
	if err != nil {
		return err
	}
	rendered, err := renderIconPNGs(src)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}
	for _, size := range windowsIconSizes {
		name := filepath.Join(outDir, fmt.Sprintf("icon-%d.png", size))
		if err := os.WriteFile(name, rendered[size], 0o644); err != nil {
			return fmt.Errorf("write %s: %w", name, err)
		}
	}
	return nil
}

func loadIconPNG(path string) (pngImage, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return pngImage{}, fmt.Errorf("read icon: %w", err)
	}
	img, err := decodeSquarePNG(data)
	if err != nil {
		return pngImage{}, fmt.Errorf("%s: %w", path, err)
	}
	size := img.Bounds().Dx()
	if size > maxWindowsIconSize {
		return pngImage{}, fmt.Errorf("%s: icon size %d exceeds %d", path, size, maxWindowsIconSize)
	}
	return pngImage{data: data, width: size, height: size}, nil
}

func encodeGroupIcon(images []pngImage) []byte {
	var group bytes.Buffer
	_ = binary.Write(&group, binary.LittleEndian, [3]uint16{0, 1, uint16(len(images))})
	for i, img := range images {
		id := uint16(i + 1)
		group.Write([]byte{dimByte(img.width), dimByte(img.height), 0, 0})
		_ = binary.Write(&group, binary.LittleEndian, [2]uint16{1, 32})
		_ = binary.Write(&group, binary.LittleEndian, uint32(len(img.data)))
		_ = binary.Write(&group, binary.LittleEndian, id)
	}
	return group.Bytes()
}

func dimByte(size int) byte {
	if size >= 256 {
		return 0
	}
	return byte(size)
}
