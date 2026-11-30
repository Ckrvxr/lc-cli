package qrterm

import (
	"bytes"
	"image"
	_ "image/jpeg"
	"os"
	"strings"
	"testing"
)

// fixture 是微信 showqrcode 返回的真实图片（430x430，37x37 模块，模块 10px）。
func loadFixture(t *testing.T) image.Image {
	t.Helper()
	f, err := os.Open("testdata/wechat.jpg")
	if err != nil {
		t.Skip("缺少 testdata/wechat.jpg")
	}
	defer f.Close()
	img, _, err := image.Decode(f)
	if err != nil {
		t.Fatalf("解码失败：%v", err)
	}
	return img
}

func TestSampleGrid(t *testing.T) {
	grid, err := sample(loadFixture(t))
	if err != nil {
		t.Fatalf("sample 失败：%v", err)
	}
	if n := len(grid); n != 37 {
		t.Fatalf("模块边长应为 37，得到 %d", n)
	}
	// 三个定位图案的左上角 7x7 应该是深色，中心 3x3 深、中间一圈浅
	for _, corner := range [][2]int{{0, 0}, {30, 0}, {0, 30}} {
		x, y := corner[0], corner[1]
		if !grid[y][x] || !grid[y+3][x+3] {
			t.Errorf("定位图案 @%d,%d 不对", x, y)
		}
		if grid[y+1][x+1] {
			t.Errorf("定位图案内圈应为浅色 @%d,%d", x, y)
		}
	}
}

func TestRender(t *testing.T) {
	var buf bytes.Buffer
	if err := RenderWith(&buf, loadFixture(t), 2, &Palette256); err != nil {
		t.Fatalf("RenderWith 失败：%v", err)
	}
	lines := strings.Split(strings.TrimRight(buf.String(), "\n"), "\n")
	// 37 模块 + 2*2 静区 = 41，每行两模块 → 21 行（向上取整）
	if len(lines) != 21 {
		t.Errorf("行数应为 21，得到 %d", len(lines))
	}
	// 静区必须是固定色的白，不能是会被主题改写的 107/97
	if !strings.Contains(lines[0], "\x1b[38;5;231m\x1b[48;5;231m") {
		t.Errorf("第一行应是整行固定色浅底，得到 %q", lines[0][:40])
	}
	if strings.Contains(buf.String(), "107m") || strings.Contains(buf.String(), "97m") {
		t.Error("不该再用调色板色号 107/97，它们会被终端主题改成灰色")
	}
	if glyph := strings.Count(buf.String(), "▀"); glyph != 21*41 {
		t.Errorf("每格应恰好一个字符，得到 %d 个，期望 %d", glyph, 21*41)
	}
}

// TestTimingPattern 校验采样是否对齐：二维码第 7 行（索引 6）是交替的时序图案。
func TestTimingPattern(t *testing.T) {
	grid, err := sample(loadFixture(t))
	if err != nil {
		t.Fatal(err)
	}
	for x := 8; x < len(grid)-8; x++ {
		want := x%2 == 0
		if grid[6][x] != want {
			t.Fatalf("时序图案 @6,%d 不对：得到 %v", x, grid[6][x])
		}
	}
}

// 上深下浅的格子：前景必须深、背景必须浅，两者不能来自同一组。
func TestCellMixesForegroundAndBackground(t *testing.T) {
	var buf bytes.Buffer
	if err := RenderWith(&buf, loadFixture(t), 2, &Palette256); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	if !strings.Contains(out, "\x1b[38;5;16m\x1b[48;5;231m") {
		t.Error("缺少「上深下浅」格子（深前景 + 浅背景）")
	}
	if !strings.Contains(out, "\x1b[38;5;231m\x1b[48;5;16m") {
		t.Error("缺少「上浅下深」格子（浅前景 + 深背景）")
	}
}

func TestRenderTrueColor(t *testing.T) {
	var buf bytes.Buffer
	if err := RenderWith(&buf, loadFixture(t), 2, &PaletteTrueColor); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "\x1b[48;2;255;255;255m") {
		t.Error("真彩模式应输出 24 位白底")
	}
}

// NO_COLOR / 非 tty 时只画形状，不输出任何转义序列。
func TestRenderPlain(t *testing.T) {
	var buf bytes.Buffer
	if err := RenderWith(&buf, loadFixture(t), 2, nil); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(buf.String(), "\x1b[") {
		t.Error("无配色时不应有转义序列")
	}
	for _, g := range []string{"▀", "▄", "█", " "} {
		if !strings.Contains(buf.String(), g) {
			t.Errorf("形状里应出现 %q", g)
		}
	}
}

func TestPaletteFor(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	t.Setenv("COLORTERM", "truecolor")
	if p := PaletteFor(&bytes.Buffer{}); p != nil {
		t.Error("非 tty 输出应返回 nil（不往管道里塞颜色码）")
	}

	var buf bytes.Buffer
	t.Setenv("COLORTERM", "24bit")
	if p := PaletteFor(&buf); p != nil {
		t.Error("bytes.Buffer 不是 *os.File，应视为非 tty")
	}

	t.Setenv("NO_COLOR", "1")
	if p := PaletteFor(os.Stdout); p != nil {
		t.Error("NO_COLOR 应禁用颜色")
	}
}
