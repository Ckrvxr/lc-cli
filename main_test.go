package main

import (
	"bytes"
	"context"
	"fmt"
	"os"

	"github.com/ckrvxr/lc-cli/internal/lcsc"
	"strings"
	"testing"
	"time"
)

func TestRemovedJSONFlagIsRejected(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stderr
	os.Stderr = w
	code := cmdSearch([]string{"--json"})
	w.Close()
	os.Stderr = old
	var out bytes.Buffer
	_, _ = out.ReadFrom(r)
	_ = r.Close()
	if code != exitUsage || !strings.Contains(out.String(), "flag provided but not defined") {
		t.Fatalf("removed JSON option was not rejected: code=%d, output=%q", code, out.String())
	}
}

func TestRemovedCacheFlagIsRejected(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stderr
	os.Stderr = w
	code := cmdSearch([]string{"--cache-ttl=5m"})
	w.Close()
	os.Stderr = old
	var out bytes.Buffer
	_, _ = out.ReadFrom(r)
	_ = r.Close()
	if code != exitUsage || !strings.Contains(out.String(), "flag provided but not defined") {
		t.Fatalf("removed cache option was not rejected: code=%d, output=%q", code, out.String())
	}
}

func TestSearchRejectsExtraArgumentsAndNonfinitePrices(t *testing.T) {
	for _, args := range [][]string{
		{"chip", "extra"}, {"--sort", "综合排序", "chip", "extra"},
		{"--sort", "综合排序", "chip", "--page", "bad"},
		{"chip", "--price-min", "NaN"}, {"chip", "--price-max", "+Inf"},
	} {
		if got := cmdSearch(args); got != exitUsage {
			t.Errorf("cmdSearch(%q) = %d, want usage error", args, got)
		}
	}
}

func TestZeroStockIsNotMissing(t *testing.T) {
	item := lcsc.Item{Code: "C1", Brand: "b", MPN: "m", Pkg: "p", Params: "x", SMT: "s", Price: "1"}
	if got := missingFields(item); len(got) != 0 {
		t.Fatalf("zero stock reported as missing: %v", got)
	}
}

func TestDoctorWithoutCookieNeedsLogin(t *testing.T) {
	t.Setenv("LCSC_COOKIE", "")
	t.Setenv("HOME", t.TempDir())
	if got := cmdDoctor(); got != exitNeedLogin {
		t.Fatalf("doctor without cookie = %d, want %d", got, exitNeedLogin)
	}
}

func TestPaginationStopsAndRetainsPartialResults(t *testing.T) {
	for _, tc := range []struct {
		name        string
		secondItems []lcsc.Item
		secondPages int
		err         error
	}{
		{name: "empty page", secondPages: 5},
		{name: "zero pages", secondItems: []lcsc.Item{{Code: "C2"}}},
		{name: "login", err: fmt.Errorf("wrapped: %w", lcsc.ErrNeedLogin)},
		{name: "blocked", err: lcsc.ErrBlocked},
		{name: "canceled", err: context.Canceled},
		{name: "deadline", err: context.DeadlineExceeded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			result := lcsc.Result{}
			err := searchPages(context.Background(), func(_ context.Context, q lcsc.Query) ([]lcsc.Item, int, int, error) {
				calls++
				if calls == 1 {
					return []lcsc.Item{{Code: "C1"}}, 10, 5, nil
				}
				return tc.secondItems, 10, tc.secondPages, tc.err
			}, lcsc.Query{}, 1, 5, &result)
			if err != nil || calls != 2 || len(result.Items) == 0 || result.Items[0].Code != "C1" {
				t.Fatalf("calls=%d result=%+v err=%v", calls, result, err)
			}
			if tc.err != nil && (!strings.Contains(result.Note, "page 2") || !strings.Contains(result.Note, "停止")) {
				t.Fatalf("missing stop note: %q", result.Note)
			}
			if tc.secondPages == 0 && tc.err == nil && len(result.Items) != 2 {
				t.Fatalf("lost items: %+v", result.Items)
			}
		})
	}
}

func TestCommandsRejectExtraArguments(t *testing.T) {
	for _, args := range [][]string{{"login", "extra"}, {"login", "--cookie"}, {"logout", "extra"}, {"doctor", "extra"}} {
		if got := run(args); got != exitUsage {
			t.Errorf("run(%q) = %d, want usage error", args, got)
		}
	}
}

func TestDefaultVersion(t *testing.T) {
	if version != "v0.1.0" {
		t.Fatalf("version = %q, want v0.1.0", version)
	}
}

func TestVersionCommand(t *testing.T) {
	oldVersion := version
	version = "test-version"
	t.Cleanup(func() { version = oldVersion })
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = w
	code := run([]string{"version"})
	w.Close()
	os.Stdout = old
	var out bytes.Buffer
	out.ReadFrom(r)
	r.Close()
	if code != exitOK || !strings.Contains(out.String(), "test-version") {
		t.Fatalf("version = %d, output %q", code, out.String())
	}
	if got := run([]string{"version", "extra"}); got != exitUsage {
		t.Fatalf("version extra = %d", got)
	}
}

func TestPaginationContinuesAfterRecoverableError(t *testing.T) {
	calls := 0
	result := lcsc.Result{}
	err := searchPages(context.Background(), func(_ context.Context, q lcsc.Query) ([]lcsc.Item, int, int, error) {
		calls++
		if q.Page == 2 {
			return nil, 0, 0, fmt.Errorf("temporary failure")
		}
		return []lcsc.Item{{Code: fmt.Sprintf("C%d", q.Page)}}, 3, 3, nil
	}, lcsc.Query{}, 1, 3, &result)
	if err != nil || calls != 3 || len(result.Items) != 2 || !strings.Contains(result.Note, "page 2") {
		t.Fatalf("calls=%d result=%+v err=%v", calls, result, err)
	}
}

func TestParsePages(t *testing.T) {
	cases := []struct {
		in       string
		from, to int
		wantErr  bool
	}{
		{"", 1, 1, false},
		{"3", 3, 3, false},
		{"1-3", 1, 3, false},
		{"2-3", 2, 3, false},
		{" 2 - 4 ", 2, 4, false},
		{"3-1", 0, 0, true},
		{"0", 0, 0, true},
		{"x", 0, 0, true},
		{"1-3-5", 0, 0, true}, // 区间只允许两段
		{"1-40", 0, 0, true},  // 一次最多 30 页
	}
	for _, c := range cases {
		from, to, err := parsePages(c.in)
		if c.wantErr {
			if err == nil {
				t.Errorf("parsePages(%q) 期望报错，得到 %d-%d", c.in, from, to)
			}
			continue
		}
		if err != nil {
			t.Errorf("parsePages(%q) 意外报错：%v", c.in, err)
			continue
		}
		if from != c.from || to != c.to {
			t.Errorf("parsePages(%q) = %d-%d，期望 %d-%d", c.in, from, to, c.from, c.to)
		}
	}
}

// 倒计时行必须能被干净地擦掉，否则状态提示会接在同一行后面变成乱码。
func TestCountdownDrawsAndErases(t *testing.T) {
	var buf bytes.Buffer
	c := &countdown{w: &buf, tty: true, tick: time.Hour} // 拉长间隔，只留 start 画的第一帧
	c.start(300*time.Second, "二维码将在 %d 秒后失效。")

	if got := buf.String(); got != "\r二维码将在 300 秒后失效。" {
		t.Fatalf("start 应同步画出第一帧，实际 %q", got)
	}

	buf.Reset()
	c.stop()
	if got := buf.String(); got != "\r\033[K" {
		t.Errorf("stop 应只擦掉那一行，实际 %q", got)
	}
	// 再 stop 一次不该重复输出
	buf.Reset()
	c.stop()
	if buf.Len() != 0 {
		t.Errorf("重复 stop 不该有输出，实际 %q", buf.String())
	}

	buf.Reset()
	c.print("已扫码")
	if buf.String() != "已扫码\n" {
		t.Errorf("stop 之后 print 不该再带清行序列，实际 %q", buf.String())
	}
}

// 输出接管道（日志、tee）时只打印一次，不能往文件里塞 \r 和清行序列。
func TestCountdownNonTTYPrintsOnce(t *testing.T) {
	var buf bytes.Buffer
	c := &countdown{w: &buf, tty: false}
	c.start(300*time.Second, "二维码将在 %d 秒后失效。")
	c.stop()

	out := buf.String()
	if strings.ContainsAny(out, "\r\x1b") {
		t.Errorf("非 tty 不该有控制序列，实际 %q", out)
	}
	if out != "二维码将在 300 秒后失效。\n" {
		t.Errorf("非 tty 应打印一行，实际 %q", out)
	}
}

// 状态变化时先擦倒计时再打印提示，两件事不能同时写 stdout。
func TestCountdownPrintWhileLive(t *testing.T) {
	var buf bytes.Buffer
	c := &countdown{w: &buf, tty: true, tick: time.Hour}
	c.start(300*time.Second, "将在 %d 秒后失效。")

	buf.Reset()
	c.print("已扫码")
	got := buf.String()
	if !strings.HasPrefix(got, "\r\033[K") {
		t.Errorf("print 前应清掉倒计时行，实际 %q", got)
	}
	if !strings.HasSuffix(got, "已扫码\n") {
		t.Errorf("提示应另起一行，实际 %q", got)
	}
	c.stop()
}
