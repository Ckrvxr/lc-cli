// qrpreview 是开发用的小工具：把一张二维码图片按当前配色渲染到 stdout，
// 方便对着 ANSI→PNG 的转换器验收颜色，不用真的走一遍登录。
package main

import (
	"image"
	_ "image/jpeg"
	_ "image/png"
	"os"

	"github.com/ckrvxr/lc-cli/internal/qrterm"
)

func main() {
	f, err := os.Open(os.Args[1])
	if err != nil {
		panic(err)
	}
	defer f.Close()
	img, _, err := image.Decode(f)
	if err != nil {
		panic(err)
	}
	mode := os.Getenv("QR_MODE")
	var pal *qrterm.Palette
	switch mode {
	case "plain":
		pal = nil
	case "truecolor":
		pal = &qrterm.PaletteTrueColor
	default:
		pal = &qrterm.Palette256
	}
	if err := qrterm.RenderWith(os.Stdout, img, 2, pal); err != nil {
		panic(err)
	}
}
