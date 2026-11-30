// Package login 走嘉立创集团账号中心（passport.jlc.com）的微信扫码登录。
//
// 完整链路是从真机 HAR + 前端 bundle 还原的，见 docs/lcsc-api-notes.md §5：
//
//	secret/update（空 body）→ get-official-qrcode → 轮询 get-official-scan-result
//	→ get-init-session → with-official-qrcode → data.authCode
//	→ check-callback-url → member.szlcsc.com/member/login.html?…&code=<authCode>
//	→ 302 www.szlcsc.com?code=… → 落下 PRO_NEW_SID
//
// 请求要带 secretkey（keyId）和 SM2 加密的 extendedParam；缺这些时
// with-official-qrcode 回 10220。JSec-X-Df 等头是埋点 SDK 的随机 id，不是请求签名。
package login

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/ckrvxr/lc-cli/internal/jlcsec"
	"github.com/ckrvxr/lc-cli/internal/session"
)

// 这些地址是常量语义，但抽成变量以便测试替换。
var (
	baseURL = "https://passport.jlc.com"
	// 真机链路里 szlcsc 侧的换票 URL，query 串照抄浏览器（空值也要留着）：
	//   member.szlcsc.com/member/login.html?...&code=<authCode> → 302 www.szlcsc.com?code=<authCode>
	// 少了 member 这一跳、或 code 没拼上，PRO_NEW_SID 就不会落下。
	szlcscLoginURL = "https://member.szlcsc.com/member/login.html?s=&c=&f=shop&bd_vid=&qhclickid=&jlc_vid=&msclkid=&jlcGroup_source=lc&spm=&code="
	szlcscHomeURL  = "https://www.szlcsc.com/"
	szlcscSite     = "https://member.szlcsc.com"
	userInfoURL    = "https://www.szlcsc.com/cas/user/info"

	// 轮询间隔（测试时可缩短）
	pollInterval = 2 * time.Second

	// cookieString 从这些域收集 cookie（测试时可替换）
	cookieHosts = []string{
		"https://www.szlcsc.com/",
		"https://so.szlcsc.com/",
		"https://member.szlcsc.com/",
		"https://item.szlcsc.com/",
	}
)

const (
	secretPath   = "/api/cas/secret/update"
	qrPath       = "/api/cas/login/get-official-qrcode"
	pollPath     = "/api/cas/login/get-official-scan-result"
	initPath     = "/api/cas/login/get-init-session"
	callbackPath = "/api/cas/secure/check-callback-url"
	officialPath = "/api/cas/login/with-official-qrcode"
	appID        = "LC_PUB"
	userAgent    = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/157.0.0.0 Safari/537.36"
)

// 轮询状态（前端 module 109 的枚举 + 真机实测一致）。
// SCANNED 不是终点：扫了但手机上还没点确认，前端刷 UI 并继续轮询。
const (
	StatusPending = "CREATED"
	StatusScanned = "SCANNED"
	StatusSuccess = "SUCCESS"
	StatusExpired = "EXPIRED"
)

// ErrExpired 表示二维码超时没人扫。
var ErrExpired = errors.New("二维码已过期，重新运行 lc-cli login")

// Client 持有一次登录流程的全部状态（cookie jar 要贯穿全程）。
type Client struct {
	http  *http.Client
	Debug io.Writer // 非 nil 时把每一步状态写进去（不写 cookie 值）

	keyID     string // secret/update 的 keyId，每个 /api/cas/ 请求都要带
	uuid      string // X-JLC-ClientUuid
	traceID   string // X-JLC-CAS-TaceId
	visitorID string // JSec-X-Df（前端取埋点 SDK 的 visitorId，实测是 32 位 hex）
	extended  string // SM2 加密后的归因参数
}

// New 构造客户端。
func New() (*Client, error) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, err
	}
	return &Client{http: &http.Client{Jar: jar, Timeout: 15 * time.Second}}, nil
}

// Bootstrap 调 secret/update 拿 keyId，并把这套请求要用的 id 和 extendedParam 备好。
//
// 实测要点：secret/update 必须是**无 body 的 POST**——带 Content-Type 或 JSON body 会 500。
// keyId 是常量 "defaultKeyId" 的十六进制，所以公钥本身取自前端 bundle（jlcsec）。
func (c *Client) Bootstrap(ctx context.Context) error {
	c.uuid = rndHex(32)
	c.traceID = rndHex(32)
	c.visitorID = rndHex(32)

	// 前端只在 URL 带 bd_vid/msclkid/spm 之类时才发 extendedParam，
	// 但抓包里成功那次是带着的，这里给一个同形状的 JSON。
	ext, err := jlcsec.ExtendedParam(`{"marketing":{"from":"shop"}}`)
	if err != nil {
		return err
	}
	c.extended = ext

	var out struct {
		Code int `json:"code"`
		Data struct {
			KeyID string `json:"keyId"`
		} `json:"data"`
	}
	if err := c.postNoBody(ctx, secretPath, &out); err != nil {
		return err
	}
	c.keyID = out.Data.KeyID
	if c.Debug != nil {
		fmt.Fprintf(c.Debug, "  secret/update: keyId=%s（%s）\n", c.keyID, decodeKeyID(c.keyID))
	}
	return nil
}

// QR 取一张公众号登录二维码，返回图片地址、轮询 token 和有效期。
func (c *Client) QR(ctx context.Context) (imageURL, token string, expire time.Duration, err error) {
	if c.extended == "" {
		return "", "", 0, errors.New("未初始化登录会话（先调 Bootstrap）")
	}
	var out struct {
		Success bool `json:"success"`
		Code    int  `json:"code"`
		Data    struct {
			URL           string `json:"url"`
			Token         string `json:"token"`
			ExpireSeconds int    `json:"expireSeconds"`
		} `json:"data"`
	}
	body := map[string]any{"appId": appID, "extendedParam": c.extended, "salesmanCode": ""}
	if err := c.post(ctx, qrPath, body, &out); err != nil {
		return "", "", 0, err
	}
	if out.Data.URL == "" || out.Data.Token == "" {
		return "", "", 0, fmt.Errorf("二维码接口没返回 url/token（code=%d）", out.Code)
	}
	exp := out.Data.ExpireSeconds
	if exp <= 0 {
		exp = 300
	}
	return out.Data.URL, out.Data.Token, time.Duration(exp) * time.Second, nil
}

// Image 下载二维码图片（微信返回的是 JPEG）。
func (c *Client) Image(ctx context.Context, imageURL string) (image.Image, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, imageURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("下载二维码失败：HTTP %d", resp.StatusCode)
	}
	img, _, err := image.Decode(resp.Body)
	return img, err
}

// Poll 查一次扫码状态。extra 是除 status 以外的字段（真机实测目前只有 status）。
func (c *Client) Poll(ctx context.Context, token string) (string, map[string]any, error) {
	var out struct {
		Success bool           `json:"success"`
		Data    map[string]any `json:"data"`
	}
	if err := c.post(ctx, pollPath, map[string]string{"token": token}, &out); err != nil {
		return "", nil, err
	}
	status, _ := out.Data["status"].(string)
	extra := make(map[string]any, len(out.Data))
	for k, v := range out.Data {
		if k != "status" {
			extra[k] = v
		}
	}
	return status, extra, nil
}

// Wait 轮询到终态或超时。
// onStatus 在拿到成功态时回调；onScanned 在"已扫码待确认"时回调一次，可为 nil。
func (c *Client) Wait(ctx context.Context, token string, expire time.Duration, onStatus func(string), onScanned func()) (string, map[string]any, error) {
	deadline := time.Now().Add(expire + 30*time.Second)
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()

	consecutiveErrors := 0
	for {
		select {
		case <-ctx.Done():
			return "", nil, ctx.Err()
		case <-ticker.C:
			if time.Now().After(deadline) {
				return StatusExpired, nil, ErrExpired
			}
			status, extra, err := c.Poll(ctx, token)
			if err != nil {
				if ctx.Err() != nil {
					return "", nil, ctx.Err()
				}
				consecutiveErrors++
				if consecutiveErrors >= 3 {
					return "", nil, fmt.Errorf("轮询扫码状态失败：%w", err)
				}
				continue
			}
			consecutiveErrors = 0
			switch {
			case status == StatusExpired:
				return status, nil, ErrExpired
			case status == StatusScanned:
				if onScanned != nil {
					onScanned()
					onScanned = nil // 只提示一次
				}
				continue
			case status == StatusPending || status == "":
				continue
			}
			if c.Debug != nil {
				fmt.Fprintf(c.Debug, "  轮询状态 %s，附带字段：%s\n", status, fieldNames(extra))
			}
			if onStatus != nil {
				onStatus(status)
			}
			return status, extra, nil
		}
	}
}

// Finish 扫码成功后换出 szlcsc 的会话 cookie。
func (c *Client) Finish(ctx context.Context, token string) (string, error) {
	// 抓包顺序：SUCCESS → get-init-session → with-official-qrcode
	if err := c.post(ctx, initPath, map[string]any{
		"appId": appID, "clientType": "PC-WEB", "extendedParam": c.extended,
	}, nil); err != nil && c.Debug != nil {
		fmt.Fprintf(c.Debug, "  get-init-session 失败（继续）：%v\n", err)
	}

	authCode, err := c.officialLogin(ctx, token)
	if err != nil {
		return "", err
	}
	if c.Debug != nil {
		fmt.Fprintf(c.Debug, "  with-official-qrcode: authCode=%s\n", redact(authCode))
	}

	// 浏览器在换票前先确认回调域名在白名单里，再把 code 交给 member 登录页
	if err := c.post(ctx, callbackPath, map[string]string{"callbackUrl": szlcscSite}, nil); err != nil && c.Debug != nil {
		fmt.Fprintf(c.Debug, "  check-callback-url 失败（继续）：%v\n", err)
	}
	hops := []string{
		szlcscLoginURL + url.QueryEscape(authCode), // 302 → www.szlcsc.com?code=…
		szlcscHomeURL,
	}
	for _, u := range hops {
		err := c.get(ctx, u)
		if c.Debug != nil {
			if err != nil {
				fmt.Fprintf(c.Debug, "  跳转 %s → 失败：%v\n", redactURL(u), err)
			} else {
				fmt.Fprintf(c.Debug, "  跳转 %s → cookie %d 项，会话票据 %v\n",
					redactURL(u), c.cookieCount(), session.HasSession(c.cookieString()))
			}
		}
	}

	cookie := c.cookieString()
	if !session.HasSession(cookie) {
		return "", fmt.Errorf("没拿到 %s 会话票据：手机上可能还没点「关注公众号」", session.SessionKey)
	}
	if err := c.verify(ctx); err != nil {
		return "", err
	}
	return cookie, nil
}

// officialLogin 提交二维码 token，换回 szlcsc 用的 authCode（形如 AC-xxxx）。
// 实测响应是 {"code":2017,"data":{"authCode":"AC-…"}}，不是 200。
func (c *Client) officialLogin(ctx context.Context, token string) (string, error) {
	var out struct {
		Success bool   `json:"success"`
		Code    int    `json:"code"`
		Message string `json:"message"`
		Msg     string `json:"msg"`
		Data    struct {
			AuthCode string `json:"authCode"`
			FlowCode int    `json:"flowCode"`
		} `json:"data"`
	}
	// 前端传的是 isAutoLogin:true（"下次自动登录"默认勾选），且不传 appId
	body := map[string]any{"token": token, "isAutoLogin": true}
	if err := c.post(ctx, officialPath, body, &out); err != nil {
		return "", err
	}
	if out.Data.AuthCode == "" {
		msg := firstNonEmpty(out.Message, out.Msg, "未知错误")
		return "", fmt.Errorf("登录确认失败：%s（code=%d, flowCode=%d）", msg, out.Code, out.Data.FlowCode)
	}
	return out.Data.AuthCode, nil
}

// verify 用 /cas/user/info 确认会话真的可用。
func (c *Client) verify(ctx context.Context) error {
	var out struct {
		Code *int `json:"code"`
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, userInfoURL, nil)
	if err != nil {
		return err
	}
	if err := c.send(req, &out); err != nil {
		return err
	}
	if out.Code == nil {
		return errors.New("会话校验失败：接口未返回状态码")
	}
	if *out.Code != 0 && *out.Code != 200 {
		return fmt.Errorf("会话校验失败：接口返回 %d", *out.Code)
	}
	return nil
}

// keyIDSet 报告 Bootstrap 是否拿到了 keyId。
func (c *Client) keyIDSet() bool { return c.keyID != "" }

// cookieCount 数一下当前收集到的 cookie 条数（给 debug 输出用）。
func (c *Client) cookieCount() int {
	s := c.cookieString()
	if s == "" {
		return 0
	}
	return strings.Count(s, ";") + 1
}

// cookieString 把 jar 里 szlcsc 各域的 cookie 拼成一整串，供后续请求直接回放。
func (c *Client) cookieString() string {
	seen := make(map[string]bool)
	var parts []string
	for _, h := range cookieHosts {
		u, err := url.Parse(h)
		if err != nil {
			continue
		}
		for _, ck := range c.http.Jar.Cookies(u) {
			if seen[ck.Name] {
				continue
			}
			seen[ck.Name] = true
			parts = append(parts, ck.Name+"="+ck.Value)
		}
	}
	return strings.Join(parts, "; ")
}

// ---- HTTP ----

func (c *Client) post(ctx context.Context, path string, body any, out any) error {
	payload, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+path, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	return c.send(req, out)
}

// postNoBody 发一个没有请求体的 POST（secret/update 要这样）。
func (c *Client) postNoBody(ctx context.Context, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+path, nil)
	if err != nil {
		return err
	}
	return c.send(req, out)
}

func (c *Client) get(ctx context.Context, u string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	return c.send(req, nil)
}

// send 补齐前端每个 /api/cas/ 请求都带的头。
// 注意 X-JLC-ClientUuid / JSec-X-Df / X-JLC-CAS-TaceId 实测都是 32 位 hex 随机值，
// 不是按请求体算的签名（JSec-X-Df 在前端是埋点 SDK 的 visitorId）。
func (c *Client) send(req *http.Request, out any) error {
	req.Header.Set("Accept", "application/json, text/plain, */*")
	req.Header.Set("Origin", baseURL)
	if req.Header.Get("Referer") == "" {
		req.Header.Set("Referer", baseURL+"/login")
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Support-Cookie-SameSite", "true")
	if c.keyID != "" {
		req.Header.Set("secretkey", c.keyID)
	}
	if c.uuid != "" {
		req.Header.Set("X-JLC-ClientUuid", c.uuid)
		req.Header.Set("X-JLC-CAS-TaceId", c.traceID)
		req.Header.Set("JSec-X-Df", c.visitorID)
		req.Header.Set("X-JLC-ClientInfo", clientInfoB64())
	}
	req.Header.Set("Cache-Control", "no-cache, no-store, must-revalidate")
	req.Header.Set("Pragma", "no-cache")
	req.Header.Set("Expires", "0")

	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return fmt.Errorf("请求失败：HTTP %d", resp.StatusCode)
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("%s 返回的不是 JSON（HTTP %d）", req.URL.Path, resp.StatusCode)
	}
	return nil
}

// ---- 小工具 ----

// clientInfoB64 是 btoa(JSON.stringify(clientInfo))，前端那份是浏览器指纹。
func clientInfoB64() string {
	return base64.StdEncoding.EncodeToString([]byte(
		`{"clientType":"PC-WEB","osName":"Mac OS","osVersion":"10.15.7","browserName":"Chrome",` +
			`"browserVersion":"157.0.0.0","browserEngine":"Blink","browserEngineVersion":"157.0.0.0",` +
			`"screenWidth":1440,"screenHeight":900,"dpr":2,"colorDepth":24}`))
}

func rndHex(n int) string {
	b := make([]byte, n/2)
	if _, err := rand.Read(b); err != nil {
		return strings.Repeat("0", n)
	}
	return hex.EncodeToString(b)
}

// decodeKeyID 把 hex keyId 还原成人能读的形式（真机那个是 "defaultKeyId"）。
func decodeKeyID(hexKey string) string {
	if b, err := hex.DecodeString(hexKey); err == nil && printable(string(b)) {
		return "解码=" + string(b)
	}
	return "原样"
}

func printable(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < 0x20 || r > 0x7e {
			return false
		}
	}
	return true
}

// redact 只保留长度信息，不外泄凭证。
func redact(s string) string {
	if s == "" {
		return "(空)"
	}
	return fmt.Sprintf("%s…(%d 字节)", s[:min(4, len(s))], len(s))
}

func redactURL(u string) string {
	if i := strings.Index(u, "code="); i >= 0 {
		return u[:i] + "code=…"
	}
	return u
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}

func fieldNames(m map[string]any) string {
	if len(m) == 0 {
		return "无"
	}
	names := make([]string, 0, len(m))
	for k := range m {
		names = append(names, k)
	}
	sort.Strings(names)
	return strings.Join(names, ", ")
}
