// lc-cli 是给 agent 用的立创商城（szlcsc.com）选型数据层。
//
// 它只负责"从关键词到一批可比候选"，不做选型打分；判断留给 agent。
// 设计见 docs/io-design.md，接口事实见 docs/lcsc-api-notes.md。
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ckrvxr/lc-cli/internal/lcsc"
	"github.com/ckrvxr/lc-cli/internal/login"
	"github.com/ckrvxr/lc-cli/internal/qrterm"
	"github.com/ckrvxr/lc-cli/internal/render"
	"github.com/ckrvxr/lc-cli/internal/session"
)

// 退出码约定见设计文档 §5。
const (
	exitOK        = 0
	exitUsage     = 2
	exitNeedLogin = 3
	exitBlocked   = 4
	exitSchema    = 5
	exitNetwork   = 6
)

// version can be set at build time with -ldflags '-X main.version=...'.
var version = "v0.1.0"

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	if len(args) == 0 {
		usage(os.Stderr)
		return exitUsage
	}
	switch args[0] {
	case "help", "-h", "--help":
		usage(os.Stdout)
		return exitOK
	case "version", "--version", "-version":
		if len(args) != 1 {
			fmt.Fprintln(os.Stderr, "错误: version 不接受额外参数")
			return exitUsage
		}
		fmt.Println(version)
		return exitOK
	case "login":
		return cmdLogin(args[1:])
	case "logout":
		if len(args) != 1 {
			fmt.Fprintln(os.Stderr, "错误: logout 不接受额外参数")
			return exitUsage
		}
		return cmdLogout()
	case "doctor":
		if len(args) != 1 {
			fmt.Fprintln(os.Stderr, "错误: doctor 不接受额外参数")
			return exitUsage
		}
		return cmdDoctor()
	case "search":
		return cmdSearch(args[1:])
	default:
		fmt.Fprintf(os.Stderr, "错误: 未知命令 %q\n\n", args[0])
		usage(os.Stderr)
		return exitUsage
	}
}

func usage(w *os.File) {
	fmt.Fprint(w, `lc-cli  立创商城元器件选型数据

用法
  lc-cli <命令> [选项]

命令
  search <关键词>   搜索元器件，输出 YAML
  login             微信扫码登录
  logout            清除本地会话
  doctor            检查会话和搜索接口
  version           显示版本
  help              显示本帮助

搜索选项
  --sort <方式>     综合排序（默认）、价格升序、价格降序、
                    库存升序、库存降序、销量降序
  --page <N|A-B>    页码或区间，默认 1；每页最多 30 条，一次最多 30 页
  --price-min <元>  单价下限
  --price-max <元>  单价上限

登录选项
  --debug           显示登录过程的调试信息，不输出会话内容

示例
  lc-cli login
  lc-cli search AO3400
  lc-cli search NE555 --sort 价格升序 --page 1-2
  lc-cli search "电平转换器" --price-max 2

结果字段
  code       立创商品编号       brand       品牌
  mpn        厂商型号           pkg         封装
  cat        商品类别           description 商品描述
  params     关键参数           datasheet   数据手册链接（如有）
  smt        贴片库别           pack        包装数量
  price      人民币含税阶梯价   moq         起订量
  sales      近期销量           stock       总库存
  valid      可售库存

查询说明
  多页按 1.2 秒间隔串行查询；部分页面失败时，note 会说明。
  站方搜索并非精确参数筛选，关键规格请核对数据手册。
`)
}

// ---- login / logout ----

func cmdLogin(args []string) int {
	fs := flag.NewFlagSet("login", flag.ContinueOnError)
	debug := fs.Bool("debug", false, "打印每一步的中间状态（不打印 cookie 值）")
	fs.SetOutput(os.Stderr)
	if err := fs.Parse(args); err != nil {
		return exitUsage
	}
	if fs.NArg() != 0 {
		fmt.Fprintf(os.Stderr, "错误: login 不接受额外参数 %q\n", fs.Arg(0))
		return exitUsage
	}
	return loginByQR(*debug)
}

// loginByQR 走微信扫码：终端出码 → 轮询 → 换 session cookie。
func loginByQR(debug bool) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	c, err := login.New()
	if err != nil {
		fmt.Fprintf(os.Stderr, "错误: 初始化登录客户端失败：%v\n", err)
		return exitUsage
	}
	if debug {
		c.Debug = os.Stderr
	}
	// 前端每个 /api/cas/ 请求都带 secretkey 等头，先 bootstrap 拿到 keyId
	if err := c.Bootstrap(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "错误: 初始化登录会话失败：%v\n", err)
		return exitNetwork
	}
	imageURL, token, expire, err := c.QR(ctx)
	if err != nil {
		fmt.Fprintf(os.Stderr, "错误: 获取二维码失败：%v\n", err)
		return exitNetwork
	}
	img, err := c.Image(ctx, imageURL)
	if err != nil {
		fmt.Fprintf(os.Stderr, "错误: 下载二维码失败：%v\n", err)
		return exitNetwork
	}

	fmt.Println("立创商城登录 · 请用微信扫码")
	if err := qrterm.Render(os.Stdout, img, 2); err != nil {
		fmt.Fprintf(os.Stderr, "错误: 渲染二维码失败：%v\n", err)
		return exitUsage
	}
	cd := newCountdown(os.Stdout)
	cd.start(expire, "等待扫码 · 二维码 %d 秒后失效 · Ctrl+C 取消")

	status, _, err := c.Wait(ctx, token, expire, func(_ string) {
		cd.stop()
		cd.print("正在完成登录…")
	}, func() {
		cd.stop()
		cd.print("已扫码，正在登录；如手机有提示，请按提示操作")
	})
	cd.stop()
	if err != nil {
		if errors.Is(err, context.Canceled) {
			fmt.Fprintln(os.Stderr, "已取消")
			return exitUsage
		}
		fmt.Fprintf(os.Stderr, "错误: %v\n", err)
		if errors.Is(err, login.ErrExpired) {
			return exitNetwork
		}
		return exitUsage
	}

	cookie, err := c.Finish(ctx, token)
	if err != nil {
		fmt.Fprintf(os.Stderr, "错误: %v\n         扫码状态：%s\n", err, status)
		return exitUsage
	}
	return saveCookie(cookie)
}

// countdown 在终端里原地刷新倒计时。文案说的是"上面的二维码"、"xx 秒后失效"，
// 所以这一行必须画在二维码下面，并且数字要真的在走——只印一次 300 秒的话，
// 四分钟后屏幕上还在说 300 秒。
//
// 输出不是 tty（管道、日志）时不刷新，只打印一次，避免往文件里塞 \r 和清行序列。
type countdown struct {
	mu     sync.Mutex
	w      io.Writer
	tty    bool
	live   bool
	tick   time.Duration // 刷新间隔；1 秒，测试里缩短
	stopCh chan struct{}
	doneCh chan struct{}
}

func newCountdown(w io.Writer) *countdown {
	return &countdown{w: w, tty: isTerminalWriter(w), tick: time.Second}
}

func isTerminalWriter(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	st, err := f.Stat()
	return err == nil && st.Mode()&os.ModeCharDevice != 0
}

// start 开始倒计时；format 里要有一个 %d 收剩余秒数。
// 第一帧同步画，调用方返回时屏幕上已经有字；之后每秒在 goroutine 里原地刷新。
func (c *countdown) start(d time.Duration, format string) {
	if !c.tty {
		fmt.Fprintf(c.w, format+"\n", int(d.Seconds()))
		return
	}
	c.stopCh = make(chan struct{})
	c.doneCh = make(chan struct{})
	interval := c.tick
	if interval <= 0 {
		interval = time.Second
	}
	deadline := time.Now().Add(d)
	c.draw(deadline, format)

	stopCh, doneCh := c.stopCh, c.doneCh
	go func() {
		defer close(doneCh)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-stopCh:
				return
			case <-ticker.C:
				if time.Now().After(deadline) {
					return
				}
				c.draw(deadline, format)
			}
		}
	}()
}

func (c *countdown) draw(deadline time.Time, format string) {
	remaining := time.Until(deadline)
	left := int((remaining + time.Second - 1) / time.Second)
	if left < 0 {
		left = 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	fmt.Fprintf(c.w, "\r"+format, left)
	c.live = true
}

// stop 结束刷新，并把倒计时那一行擦掉，免得状态提示接在同一行后面。可重复调用。
func (c *countdown) stop() {
	ch, done := c.stopCh, c.doneCh
	c.stopCh, c.doneCh = nil, nil
	if ch == nil {
		return // 已经停过，或压根没开始
	}
	close(ch)
	<-done

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.live {
		fmt.Fprint(c.w, "\r\033[K")
		c.live = false
	}
}

// print 输出一行普通文本，必要时先清掉倒计时行。
func (c *countdown) print(s string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.live && c.tty {
		fmt.Fprint(c.w, "\r\033[K")
	}
	c.live = false
	fmt.Fprintln(c.w, s)
}

// saveCookie 落盘并回显（不打印 cookie 内容）。
func saveCookie(cookie string) int {
	cookie = strings.TrimSpace(cookie)
	if !strings.Contains(cookie, "=") {
		fmt.Fprintln(os.Stderr, "错误: 不像 cookie，至少要有一个 name=value")
		return exitUsage
	}
	if err := session.Save(cookie); err != nil {
		fmt.Fprintf(os.Stderr, "错误: 保存失败：%v\n", err)
		return exitUsage
	}
	fmt.Println("登录成功，可以开始搜索元器件。")
	return exitOK
}

func cmdLogout() int {
	if err := session.Clear(); err != nil {
		fmt.Fprintf(os.Stderr, "错误: 清除失败：%v\n", err)
		return exitUsage
	}
	fmt.Println("已清除本地会话")
	return exitOK
}

// ---- doctor ----

func cmdDoctor() int {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	cookie, src, err := session.Load()
	if err != nil {
		fmt.Fprintf(os.Stderr, "cookie   失败   读取失败：%v\n", err)
		return exitUsage
	}
	fail := 0
	if cookie == "" {
		fmt.Println("cookie   失败   没有会话，运行 lc-cli login")
		return exitNeedLogin
	}
	fmt.Printf("cookie   ok     %s（来源 %s）\n", session.Summary(cookie), src)

	client := lcsc.New(cookie)
	start := time.Now()
	items, total, pages, err := client.Search(ctx, lcsc.Query{Keyword: "AO3400", Sort: lcsc.SortDefault, Page: 1})
	elapsed := time.Since(start)
	if err != nil {
		code, msg := explain(err)
		fmt.Printf("search   失败   %s\n", msg)
		return code
	}
	fmt.Printf("search   ok     AO3400 → %d 条，本页 %d 条，耗时 %.2fs\n", total, len(items), elapsed.Seconds())

	if len(items) == 0 {
		fmt.Println("fields   失败   返回 0 条，无法校验字段")
		fail++
	} else {
		missing := missingFields(items[0])
		if len(missing) > 0 {
			fmt.Printf("fields   失败   缺少字段：%s（站方可能改版）\n", strings.Join(missing, ", "))
			fail++
		} else {
			fmt.Println("fields   ok     code/brand/mpn/pkg/price/params/smt 全部存在（stock 无法确认字段是否存在）")
		}
	}
	fmt.Printf("source   szlcsc.com（中文站，CNY 含税），共 %d 页，3 项检查\n", pages)
	if fail > 0 {
		return exitSchema
	}
	return exitOK
}

func missingFields(it lcsc.Item) []string {
	var out []string
	check := func(name, v string) {
		if v == "" {
			out = append(out, name)
		}
	}
	check("code", it.Code)
	check("brand", it.Brand)
	check("mpn", it.MPN)
	check("pkg", it.Pkg)
	check("params", it.Params)
	check("smt", it.SMT)
	check("price", it.Price)
	return out
}

// ---- search ----

func cmdSearch(args []string) int {
	fs := flag.NewFlagSet("search", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	sortName := fs.String("sort", "", "排序方式")
	pageArg := fs.String("page", "1", "页码 N 或区间 A-B")
	priceMin := fs.String("price-min", "", "单价下限")
	priceMax := fs.String("price-max", "", "单价上限")

	// flag.FlagSet stops at positional arguments; parse each segment so flags
	// on either side of the single keyword are honored.
	keyword := ""
	for len(args) > 0 {
		if err := fs.Parse(args); err != nil {
			return exitUsage
		}
		args = fs.Args()
		if len(args) == 0 {
			break
		}
		if keyword != "" {
			fmt.Fprintf(os.Stderr, "错误: 多余参数 %q\n", args[0])
			return exitUsage
		}
		keyword, args = args[0], args[1:]
	}
	if keyword == "" {
		fmt.Fprintln(os.Stderr, "错误: 缺少 keyword，例如 lc-cli search AO3400")
		return exitUsage
	}
	return doSearch(keyword, *sortName, *pageArg, *priceMin, *priceMax)
}

func doSearch(keyword, sortName, pageArg, priceMin, priceMax string) int {
	sortBy, err := lcsc.ParseSort(sortName)
	if err != nil {
		fmt.Fprintf(os.Stderr, "错误: %v\n", err)
		return exitUsage
	}
	from, to, err := parsePages(pageArg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "错误: %v\n", err)
		return exitUsage
	}
	for name, v := range map[string]string{"--price-min": priceMin, "--price-max": priceMax} {
		if v == "" {
			continue
		}
		if f, err := strconv.ParseFloat(v, 64); err != nil || math.IsNaN(f) || math.IsInf(f, 0) || f < 0 {
			fmt.Fprintf(os.Stderr, "错误: %s 需要是非负数字，收到 %q\n", name, v)
			return exitUsage
		}
	}
	if priceMin != "" && priceMax != "" {
		lo, _ := strconv.ParseFloat(priceMin, 64)
		hi, _ := strconv.ParseFloat(priceMax, 64)
		if lo > hi {
			fmt.Fprintf(os.Stderr, "错误: --price-min %s 大于 --price-max %s\n", priceMin, priceMax)
			return exitUsage
		}
	}

	cookie, _, err := session.Load()
	if err != nil {
		fmt.Fprintf(os.Stderr, "错误: 读取会话失败：%v\n", err)
		return exitUsage
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(15+3*time.Duration(to-from+1))*time.Second)
	defer cancel()

	client := lcsc.New(cookie)
	result := lcsc.Result{Meta: lcsc.Meta{
		Query: keyword, Sort: sortBy.Name, Page: strings.TrimSpace(pageArg), PageSize: 30,
	}}

	query := lcsc.Query{Keyword: keyword, Sort: sortBy, PriceMin: priceMin, PriceMax: priceMax}
	if err := searchPages(ctx, client.Search, query, from, to, &result); err != nil {
		code, msg := explain(err)
		fmt.Fprintf(os.Stderr, "错误: %s\n", msg)
		return code
	}

	if werr := render.YAML(os.Stdout, result); werr != nil {
		fmt.Fprintf(os.Stderr, "错误: 输出失败：%v\n", werr)
		return exitUsage
	}
	return exitOK
}

func searchPages(ctx context.Context, search func(context.Context, lcsc.Query) ([]lcsc.Item, int, int, error), query lcsc.Query, from, to int, result *lcsc.Result) error {
	seen := make(map[string]bool)
	var notes []string
	for page := from; page <= to; page++ {
		query.Page = page
		items, total, pages, err := search(ctx, query)
		if err != nil {
			if page == from {
				return err
			}
			terminal := errors.Is(err, lcsc.ErrNeedLogin) || errors.Is(err, lcsc.ErrBlocked) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil
			action := "已跳过"
			if terminal {
				action = "已停止"
			}
			notes = append(notes, fmt.Sprintf("page %d 请求失败（%s），%s", page, shortErr(err), action))
			if terminal {
				break
			}
			continue
		}
		result.TotalItems, result.TotalPages = total, pages
		if page == from && pages > 0 && page > pages {
			result.Note = fmt.Sprintf("page %d-%d 超出范围（共 %d 页）", from, to, pages)
		}
		for _, it := range items {
			if !seen[it.Code] {
				seen[it.Code] = true
				result.Items = append(result.Items, it)
			}
		}
		if len(items) == 0 || pages <= page {
			break
		}
	}
	if len(notes) > 0 {
		result.Note = strings.Join(notes, "；")
	}
	return nil
}

// parsePages 解析 "3" 或 "1-3"。
func parsePages(s string) (int, int, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 1, 1, nil
	}
	parts := strings.SplitN(s, "-", 2)
	from, err := strconv.Atoi(strings.TrimSpace(parts[0]))
	if err != nil || from < 1 {
		return 0, 0, fmt.Errorf("页码格式错误 %q，应为 N 或 A-B", s)
	}
	to := from
	if len(parts) == 2 {
		to, err = strconv.Atoi(strings.TrimSpace(parts[1]))
		if err != nil || to < from {
			return 0, 0, fmt.Errorf("页码区间错误 %q，起点不能大于终点", s)
		}
	}
	if to-from+1 > 30 {
		return 0, 0, fmt.Errorf("一次最多抓 30 页，当前请求 %d 页", to-from+1)
	}
	return from, to, nil
}

// ---- 错误分类 ----

// explain 把内部错误翻译成"退出码 + 一句能照做的话"。
func explain(err error) (int, string) {
	switch {
	case errors.Is(err, lcsc.ErrNeedLogin):
		return exitNeedLogin, "需要登录（接口返回 411），运行 lc-cli login"
	case errors.Is(err, lcsc.ErrBlocked):
		return exitBlocked, "请求被拦截（HTTP 403），先跑 lc-cli doctor 看是哪一步断的"
	case errors.Is(err, lcsc.ErrSchema):
		return exitSchema, "响应结构变化：" + shortErr(err) + "，站方可能改版"
	}
	var apiErr *lcsc.APIError
	if errors.As(err, &apiErr) {
		return exitSchema, fmt.Sprintf("接口业务错误：%s（code=%d）", apiErr.Msg, apiErr.Code)
	}
	if os.IsTimeout(err) || strings.Contains(err.Error(), "context deadline exceeded") {
		return exitNetwork, "请求超时，检查网络"
	}
	return exitNetwork, "网络错误：" + shortErr(err)
}

// shortErr 取错误的第一行，用于嵌进 note 里。
func shortErr(err error) string {
	s := err.Error()
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return s
}
