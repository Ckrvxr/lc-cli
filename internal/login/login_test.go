package login

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ckrvxr/lc-cli/internal/session"
)

// stub 起一个假服务端，形状照真机 HAR 复刻（docs/lcsc-api-notes.md §5）。
// 记录下来的东西：各接口的请求体和头，用于断言。
type captured struct {
	secretNoBody bool // secret/update 是否真的没有 body
	qrBody       string
	initBody     string
	officialBody string
	officialHdrs http.Header
	homeQueries  []string // 落到 szlcsc 时的 query（含 code=）
	callbackBody string
}

func stub(t *testing.T, statuses []string) (*httptest.Server, *captured) {
	t.Helper()
	got := &captured{}
	i := 0
	mux := http.NewServeMux()

	mux.HandleFunc(secretPath, func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got.secretNoBody = len(b) == 0 && r.Header.Get("Content-Type") == ""
		w.Write([]byte(`{"success":true,"code":200,"data":{"keyId":"64656661756c744b65794964"}}`))
	})

	mux.HandleFunc(qrPath, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("二维码接口应该是 POST，收到 %s", r.Method)
		}
		if r.Header.Get("Origin") != baseURL {
			t.Errorf("缺 Origin，收到 %q", r.Header.Get("Origin"))
		}
		b, _ := io.ReadAll(r.Body)
		got.qrBody = string(b)
		w.Write([]byte(`{"success":true,"code":200,"data":{"url":"` + baseURL + `/qr.jpg","token":"TOKEN123","expireSeconds":1}}`))
	})

	mux.HandleFunc(pollPath, func(w http.ResponseWriter, r *http.Request) {
		s := StatusPending
		if i < len(statuses) {
			s = statuses[i]
			i++
		}
		w.Write([]byte(`{"success":true,"code":200,"data":{"status":"` + s + `"}}`))
	})

	// 真机：SUCCESS 之后先 get-init-session，再 with-official-qrcode
	mux.HandleFunc(initPath, func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got.initBody = string(b)
		w.Write([]byte(`{"success":true,"code":200}`))
	})

	mux.HandleFunc(officialPath, func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got.officialBody = string(b)
		got.officialHdrs = r.Header.Clone()
		// 真机响应是 code:2017 + data.authCode
		w.Write([]byte(`{"success":true,"code":2017,"data":{"flowCode":2017,"authCode":"AC-test123"}}`))
	})
	mux.HandleFunc(callbackPath, func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got.callbackBody = string(b)
		w.Write([]byte(`{"success":true,"code":200}`))
	})

	// szlcsc 侧：回跳时落下会话票据
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if v := r.URL.Query().Get("code"); v != "" {
			got.homeQueries = append(got.homeQueries, v)
		}
		http.SetCookie(w, &http.Cookie{Name: "PRO_NEW_SID", Value: "abc", Path: "/"})
		w.Write([]byte(`{"code":200}`))
	})

	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	old := struct {
		base, login, home, info, site string
		hosts                         []string
		tick                          time.Duration
	}{baseURL, szlcscLoginURL, szlcscHomeURL, userInfoURL, szlcscSite, cookieHosts, pollInterval}
	baseURL, szlcscLoginURL, szlcscHomeURL, userInfoURL = srv.URL, srv.URL+"/member/login.html?code=", srv.URL+"/", srv.URL+"/userinfo"
	cookieHosts = []string{srv.URL + "/"}
	pollInterval = 10 * time.Millisecond
	t.Cleanup(func() {
		baseURL, szlcscLoginURL, szlcscHomeURL, userInfoURL = old.base, old.login, old.home, old.info
		szlcscSite = old.site
		cookieHosts, pollInterval = old.hosts, old.tick
	})
	return srv, got
}

// prepared 返回一个已完成 Bootstrap 的客户端。
func prepared(t *testing.T, statuses []string) (*Client, *captured) {
	t.Helper()
	_, got := stub(t, statuses)
	c, err := New()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Bootstrap(context.Background()); err != nil {
		t.Fatalf("Bootstrap 失败：%v", err)
	}
	return c, got
}

func TestBootstrapSendsEmptyBodyAndReadsKeyID(t *testing.T) {
	c, _ := prepared(t, nil)
	if !c.keyIDSet() {
		t.Fatal("应该拿到 keyId")
	}
	if c.keyID != "64656661756c744b65794964" {
		t.Errorf("keyId 不对：%q", c.keyID)
	}
	if decodeKeyID(c.keyID) != "解码=defaultKeyId" {
		t.Errorf("keyId 应能还原成 defaultKeyId，得到 %s", decodeKeyID(c.keyID))
	}
}

// secret/update 带 body 会 500（真机踩过），必须发空 body。
func TestBootstrapUsesNoBody(t *testing.T) {
	c, got := prepared(t, nil)
	_ = c
	if !got.secretNoBody {
		t.Error("secret/update 不应该带请求体/Content-Type")
	}
}

func TestBootstrapGeneratesIDsAndExtended(t *testing.T) {
	c, _ := prepared(t, nil)
	for name, v := range map[string]string{"uuid": c.uuid, "traceID": c.traceID, "visitorID": c.visitorID} {
		if len(v) != 32 || strings.ContainsAny(v, "ghijklmnopqrstuvwxyz") && !isHex(v) {
			t.Errorf("%s 应是 32 位 hex，得到 %q", name, v)
		}
	}
	if !strings.HasPrefix(c.extended, "04") {
		t.Errorf("extendedParam 应以 04 开头（非压缩点），得到 %q", c.extended[:8])
	}
	if len(c.extended) != 2+128+64+2*base64Len(len(`{"marketing":{"from":"shop"}}`)) {
		t.Errorf("extendedParam 长度不符合 C1C3C2 结构：%d", len(c.extended))
	}
	// 两次生成的随机 id 不应相同
	c2, _ := prepared(t, nil)
	if c2.uuid == c.uuid {
		t.Error("X-JLC-ClientUuid 每次都相同，随机源没生效")
	}
}

func TestQRSendsExtendedParam(t *testing.T) {
	c, got := prepared(t, nil)
	url, token, expire, err := c.QR(context.Background())
	if err != nil {
		t.Fatalf("QR 失败：%v", err)
	}
	if token != "TOKEN123" || !strings.HasSuffix(url, "/qr.jpg") || expire != time.Second {
		t.Errorf("解析不对：url=%q token=%q expire=%v", url, token, expire)
	}
	for _, want := range []string{`"appId":"LC_PUB"`, `"extendedParam":"04`} {
		if !strings.Contains(got.qrBody, want) {
			t.Errorf("二维码请求体缺 %s，实际 %s", want, got.qrBody)
		}
	}
}

// 没 Bootstrap 就调 QR 应该直接报错，而不是发一个注定失败的请求。
func TestQRRequiresBootstrap(t *testing.T) {
	c, _ := New()
	if _, _, _, err := c.QR(context.Background()); err == nil {
		t.Error("未 Bootstrap 时 QR 应该报错")
	}
}

// 每个 /api/cas/ 请求都要带这套头，缺 secretkey 时 with-official-qrcode 会失败。
func TestSendSetsFrontendHeaders(t *testing.T) {
	c, got := prepared(t, []string{StatusSuccess})
	if _, err := c.Finish(context.Background(), "TOKEN123"); err != nil {
		t.Fatal(err)
	}
	for _, h := range []struct{ name, want string }{
		{"Secretkey", "64656661756c744b65794964"},
		{"Support-Cookie-Samesite", "true"},
		{"X-JLC-Cas-Taceid", ""},
		{"X-JLC-Clientuuid", ""},
		{"Jsec-X-Df", ""},
		{"X-Jlc-Clientinfo", ""},
	} {
		v := got.officialHdrs.Get(h.name)
		if v == "" {
			t.Errorf("缺少请求头 %s", h.name)
			continue
		}
		if h.want != "" && v != h.want {
			t.Errorf("%s = %q，期望 %q", h.name, v, h.want)
		}
	}
}

func TestWait(t *testing.T) {
	c, _ := prepared(t, []string{StatusPending, StatusSuccess})
	var seen []string
	status, _, err := c.Wait(context.Background(), "TOKEN123", 30*time.Second, func(s string) { seen = append(seen, s) }, nil)
	if err != nil {
		t.Fatalf("Wait 失败：%v", err)
	}
	if status != StatusSuccess {
		t.Errorf("状态应为 SUCCESS，得到 %q", status)
	}
	if len(seen) != 1 || seen[0] != StatusSuccess {
		t.Errorf("只应回调一次状态变化，得到 %v", seen)
	}
}

// 已扫码 ≠ 已登录：SCANNED 只提示一次并继续轮询。
func TestWaitScannedKeepsPolling(t *testing.T) {
	c, _ := prepared(t, []string{StatusScanned, StatusScanned, StatusSuccess})
	scanned := 0
	status, _, err := c.Wait(context.Background(), "TOKEN123", 30*time.Second, nil, func() { scanned++ })
	if err != nil {
		t.Fatal(err)
	}
	if status != StatusSuccess {
		t.Errorf("最终状态应为 SUCCESS，得到 %q", status)
	}
	if scanned != 1 {
		t.Errorf("「已扫码」只应提示一次，得到 %d 次", scanned)
	}
}

func TestWaitExpired(t *testing.T) {
	c, _ := prepared(t, []string{StatusExpired})
	status, _, err := c.Wait(context.Background(), "TOKEN123", 30*time.Second, nil, nil)
	if !errors.Is(err, ErrExpired) {
		t.Fatalf("过期应返回 ErrExpired，得到 %v", err)
	}
	if status != StatusExpired {
		t.Errorf("状态应为 EXPIRED，得到 %q", status)
	}
}

func TestWaitTimeout(t *testing.T) {
	c, _ := prepared(t, nil) // 永远 CREATED
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if _, _, err := c.Wait(ctx, "TOKEN123", 10*time.Second, nil, nil); err == nil {
		t.Error("ctx 到期应该返回错误")
	}
}

// 真机链路：authCode 要以 ?code= 的形式带到 www.szlcsc.com，cookie 才落得下来。
func TestFinishExchangesAuthCodeForSession(t *testing.T) {
	c, got := prepared(t, nil)
	cookie, err := c.Finish(context.Background(), "TOKEN123")
	if err != nil {
		t.Fatalf("Finish 失败：%v", err)
	}
	if !strings.Contains(cookie, "PRO_NEW_SID=abc") {
		t.Errorf("应收集到会话票据，得到 %q", cookie)
	}
	if len(got.homeQueries) == 0 || got.homeQueries[0] != "AC-test123" {
		t.Errorf("第一跳应带 code=AC-test123，得到 %v", got.homeQueries)
	}
	if !strings.Contains(got.officialBody, `"isAutoLogin":true`) {
		t.Errorf("前端传的是 isAutoLogin:true，实际 %s", got.officialBody)
	}
	if !strings.Contains(got.initBody, `"extendedParam"`) || !strings.Contains(got.initBody, `"clientType":"PC-WEB"`) {
		t.Errorf("get-init-session 少了字段：%s", got.initBody)
	}
	if !strings.Contains(got.callbackBody, "member.szlcsc.com") {
		t.Errorf("应先向 passport 校验回调域名，实际 %q", got.callbackBody)
	}
}

func TestFinishFailsWithoutSession(t *testing.T) {
	c, _ := prepared(t, nil)
	old := cookieHosts
	cookieHosts = []string{"https://nonexistent.invalid/"}
	defer func() { cookieHosts = old }()

	if _, err := c.Finish(context.Background(), "TOKEN123"); err == nil {
		t.Fatal("拿不到会话 cookie 时 Finish 应该报错")
	}
}

// 服务端拒绝确认（未扫码/超时都回 10220）时必须报错，并带上站方 code。
func TestOfficialLoginRejected(t *testing.T) {
	_, _ = prepared(t, nil)
	mux := http.NewServeMux()
	mux.HandleFunc(officialPath, func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"success":false,"code":10220,"message":"您已长时间无操作，请刷新后重试"}`))
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"success":true,"code":200,"data":{"keyId":"64656661756c744b65794964"}}`))
	})
	bad := httptest.NewServer(mux)
	defer bad.Close()

	oldBase, oldLogin, oldHome, oldInfo := baseURL, szlcscLoginURL, szlcscHomeURL, userInfoURL
	baseURL, szlcscLoginURL, szlcscHomeURL, userInfoURL = bad.URL, bad.URL+"/member/login.html?code=", bad.URL+"/", bad.URL+"/userinfo"
	defer func() {
		baseURL, szlcscLoginURL, szlcscHomeURL, userInfoURL = oldBase, oldLogin, oldHome, oldInfo
	}()

	c, _ := New()
	if err := c.Bootstrap(context.Background()); err != nil {
		t.Fatal(err) // bad server 的 "/" 会兜住 secret/update
	}
	_, err := c.Finish(context.Background(), "TOKEN")
	if err == nil {
		t.Fatal("服务端拒绝时 Finish 应该报错")
	}
	if !strings.Contains(err.Error(), "10220") {
		t.Errorf("错误里应带上站方 code，得到 %v", err)
	}
}

func TestHasSession(t *testing.T) {
	cases := []struct {
		in   string
		want bool
	}{
		{"", false},
		{"JSESSIONID=abc; ufvc=1", false},
		{"PRO_NEW_SID=abc", true},
		{"isLoginCustomerFlag=1; PRO_NEW_SID=abc; uvCookie=x", true},
		{"NOTPRO_NEW_SID=abc", false},
		{"  PRO_NEW_SID = abc ", true},
	}
	for _, c := range cases {
		if got := session.HasSession(c.in); got != c.want {
			t.Errorf("HasSession(%q) = %v，期望 %v", c.in, got, c.want)
		}
	}
}

func TestRedact(t *testing.T) {
	if redact("") != "(空)" {
		t.Error("空值应显示 (空)")
	}
	if got := redact("AC-verysecrettoken"); !strings.HasPrefix(got, "AC-v…") || strings.Contains(got, "secret") {
		t.Errorf("应打敏感值，得到 %q", got)
	}
	if got := redactURL("https://www.szlcsc.com?code=AC-secret"); strings.Contains(got, "secret") {
		t.Errorf("URL 里的 code 应被隐去，得到 %q", got)
	}
}

func TestDecodeKeyID(t *testing.T) {
	if decodeKeyID("zz") != "原样" {
		t.Error("非法 hex 应退回原样")
	}
	if decodeKeyID("6162") != "解码=ab" {
		t.Error("可打印 hex 应解码")
	}
}

func isHex(s string) bool {
	for _, r := range s {
		if !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F')) {
			return false
		}
	}
	return true
}

func base64Len(n int) int { return (n + 2) / 3 * 4 }
