// Package qrterm 把二维码图片渲染到终端。
//
// 不用二维码解码/编码库：微信返回的二维码图是干净的黑白网格，先量出模块边长，
// 再按网格采样即可。
//
// 颜色必须走"固定色"，不能用调色板色号：SGR 107/97 是"亮白"，实际显示成什么
// 由终端主题决定——很多主题的 color-15 是中灰，二维码就变成灰底（扫码成功率明显下降，
// 深色主题下甚至会整块反色）。所以这里只用 256 色固定调色板的 231(#ffffff)/16(#000000)，
// 或 COLORTERM=truecolor 时用 24 位真彩。
package qrterm

import (
	"fmt"
	"image"
	"io"
	"os"
	"strings"
)

// Palette 是四个固定色的 SGR 片段。之所以拆成前景/背景各自一份，
// 是因为一格可能是"上深下浅"——前景取深色、背景取浅色，两者不能来自同一组。
type Palette struct {
	darkFG, darkBG   string
	lightFG, lightBG string
}

var (
	// Palette256 用 256 色固定调色板：16=#000000，231=#ffffff。
	// 这套值不受终端主题改写，是默认选择。
	Palette256 = Palette{
		darkFG: "\x1b[38;5;16m", darkBG: "\x1b[48;5;16m",
		lightFG: "\x1b[38;5;231m", lightBG: "\x1b[48;5;231m",
	}
	// PaletteTrueColor 在 COLORTERM=truecolor 时使用。
	PaletteTrueColor = Palette{
		darkFG: "\x1b[38;2;0;0;0m", darkBG: "\x1b[48;2;0;0;0m",
		lightFG: "\x1b[38;2;255;255;255m", lightBG: "\x1b[48;2;255;255;255m",
	}
)

// PaletteFor 按环境挑一套颜色；返回 nil 表示不输出颜色（只画形状）。
//
//	NO_COLOR 或输出不是 tty → nil
//	COLORTERM=truecolor/24bit → PaletteTrueColor
//	其余 → Palette256
func PaletteFor(w io.Writer) *Palette {
	if os.Getenv("NO_COLOR") != "" || !isTTY(w) {
		return nil
	}
	switch strings.ToLower(os.Getenv("COLORTERM")) {
	case "truecolor", "24bit":
		return &PaletteTrueColor
	}
	return &Palette256
}

func isTTY(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	st, err := f.Stat()
	return err == nil && st.Mode()&os.ModeCharDevice != 0
}

// Render 按环境自动选色，把二维码渲染成终端字符。quiet 是四周留白的模块数（一般 2）。
func Render(w io.Writer, img image.Image, quiet int) error {
	return RenderWith(w, img, quiet, PaletteFor(w))
}

// RenderWith 用指定配色渲染；pal 为 nil 时只画形状（▀▄█），不输出颜色。
func RenderWith(w io.Writer, img image.Image, quiet int, pal *Palette) error {
	grid, err := sample(img)
	if err != nil {
		return err
	}
	size := len(grid) + quiet*2

	// 上下各补 quiet 行
	rows := make([][]bool, size)
	for i := range rows {
		rows[i] = make([]bool, size)
	}
	for y, line := range grid {
		copy(rows[y+quiet][quiet:], line)
	}

	var buf []byte
	for y := 0; y < size; y += 2 {
		for x := 0; x < size; x++ {
			top := rows[y][x]
			bottom := y+1 < size && rows[y+1][x]
			buf = appendCell(buf, pal, top, bottom)
		}
		if pal != nil {
			buf = append(buf, 0x1b, '[', '0', 'm')
		}
		buf = append(buf, '\n')
	}
	_, err = w.Write(buf)
	return err
}

// appendCell 用一个字符表示上下两个模块：前景色画上半、背景色画下半。
// 一格宽 1 模块、高 2 模块，在等宽字体下正好是正方形；四种组合都输出 1 个字符，
// 列对齐不会错位。
func appendCell(buf []byte, pal *Palette, top, bottom bool) []byte {
	if pal == nil {
		switch {
		case top && bottom:
			return append(buf, "█"...)
		case top:
			return append(buf, "▀"...)
		case bottom:
			return append(buf, "▄"...)
		}
		return append(buf, " "...)
	}

	var sgr string
	switch {
	case top && bottom:
		sgr = pal.darkFG + pal.darkBG
	case top:
		sgr = pal.darkFG + pal.lightBG
	case bottom:
		sgr = pal.lightFG + pal.darkBG
	default:
		sgr = pal.lightFG + pal.lightBG
	}
	buf = append(buf, sgr...)
	buf = append(buf, "▀"...)
	return append(buf, "\x1b[0m"...)
}

// sample 找出二维码的模块网格。返回 grid[y][x] = true 表示深色模块。
func sample(img image.Image) ([][]bool, error) {
	b := img.Bounds()
	dark := func(x, y int) bool {
		r, g, bl, _ := img.At(x, y).RGBA()
		return (r+g+bl)/3 < 0x8000
	}

	// 深色像素的包围盒 = 去掉静区后的二维码本体
	x0, y0, x1, y1 := b.Max.X, b.Max.Y, -1, -1
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if dark(x, y) {
				if x < x0 {
					x0 = x
				}
				if y < y0 {
					y0 = y
				}
				if x > x1 {
					x1 = x
				}
				if y > y1 {
					y1 = y
				}
			}
		}
	}
	if x1 < 0 {
		return nil, fmt.Errorf("二维码图里没有深色像素")
	}
	width := x1 - x0 + 1

	// 左上角定位图案的第一行是 7 个连续深色模块，量出来就是模块边长
	firstRun := 0
	for x := x0; x <= x1 && dark(x, y0); x++ {
		firstRun++
	}
	module := 0
	if firstRun >= 7 && firstRun%7 == 0 {
		if cand := firstRun / 7; width%cand == 0 && validGrid(width/cand) {
			module = cand
		}
	}
	if module == 0 {
		// 退路：按标准版本尺寸逐个试，取第一个能整除的（模块最大、最可能是真的）
		for _, n := range grids {
			if width%n == 0 && width/n >= 1 {
				module = width / n
				break
			}
		}
	}
	if module == 0 {
		return nil, fmt.Errorf("量不出二维码模块边长（本体 %dpx，首个深色游程 %dpx）", width, firstRun)
	}

	n := width / module
	grid := make([][]bool, n)
	for y := 0; y < n; y++ {
		grid[y] = make([]bool, n)
		for x := 0; x < n; x++ {
			// 取模块中心点，避开 JPEG 压缩在边界的模糊
			grid[y][x] = dark(x0+x*module+module/2, y0+y*module+module/2)
		}
	}
	return grid, nil
}

// grids 是二维码版本 1..40 的边长（模块数）。
var grids = func() []int {
	var out []int
	for v := 1; v <= 40; v++ {
		out = append(out, 17+4*v)
	}
	return out
}()

func validGrid(n int) bool {
	for _, g := range grids {
		if g == n {
			return true
		}
	}
	return false
}
