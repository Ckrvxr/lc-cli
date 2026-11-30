package lcsc

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	endpoint = "https://so.szlcsc.com/query/product"
	pageSize = 30 // 站方硬固定，传别的值会返回空
	// MinInterval 是两次请求之间的最小间隔。实测连发更快会撞上 411 配额闸门。
	MinInterval = 1200 * time.Millisecond
	userAgent   = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/157.0.0.0 Safari/537.36"
)

// Client 调用 szlcsc 搜索接口。
type Client struct {
	HTTP   *http.Client
	Cookie string // 整包 .szlcsc.com cookie；空串表示匿名（很快会被 411 拦下）
	last   time.Time
}

// New 构造一个默认配置的客户端。
func New(cookie string) *Client {
	return &Client{
		HTTP:   &http.Client{Timeout: 15 * time.Second},
		Cookie: cookie,
	}
}

// Search 抓取一页。
func (c *Client) Search(ctx context.Context, q Query) ([]Item, int, int, error) {
	if err := c.throttle(ctx); err != nil {
		return nil, 0, 0, err
	}

	body, err := json.Marshal(requestBody(q))
	if err != nil {
		return nil, 0, 0, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, 0, 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Origin", "https://so.szlcsc.com")
	req.Header.Set("Referer", "https://so.szlcsc.com/global.html?k="+q.Keyword)
	req.Header.Set("User-Agent", userAgent)
	if c.Cookie != "" {
		req.Header.Set("Cookie", c.Cookie)
	}

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, 0, 0, err
	}
	defer resp.Body.Close()
	c.last = time.Now()

	payload, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, 0, 0, err
	}
	if resp.StatusCode == http.StatusForbidden {
		return nil, 0, 0, fmt.Errorf("%w：HTTP 403", ErrBlocked)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, 0, 0, fmt.Errorf("HTTP %d：%s", resp.StatusCode, truncate(payload, 200))
	}

	var raw rawResponse
	if err := json.Unmarshal(payload, &raw); err != nil {
		// 站方风控会返回 HTML 而不是 JSON
		return nil, 0, 0, fmt.Errorf("%w：不是 JSON（%s）", ErrSchema, truncate(payload, 120))
	}
	if raw.Code != 200 {
		return nil, 0, 0, wrap(raw.Code, raw.Msg)
	}
	if raw.Result == nil || raw.Result.SearchResult == nil || raw.Result.SearchResult.ProductRecordList == nil {
		return nil, 0, 0, fmt.Errorf("%w：%w", ErrSchema, ErrSchemaHint)
	}

	sr := raw.Result.SearchResult
	items := make([]Item, 0, len(sr.ProductRecordList))
	for _, rec := range sr.ProductRecordList {
		items = append(items, rec.toItem())
	}
	return items, sr.TotalCount, sr.CountPage, nil
}

// throttle 保证两次请求至少间隔 MinInterval。
func (c *Client) throttle(ctx context.Context) error {
	if c.last.IsZero() {
		return nil
	}
	wait := MinInterval - time.Since(c.last)
	if wait <= 0 {
		return nil
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func requestBody(q Query) map[string]any {
	page := q.Page
	if page < 1 {
		page = 1
	}
	return map[string]any{
		"currentPage":          page,
		"pageSize":             pageSize,
		"catalogIdFilter":      "",
		"brandIdFilter":        "",
		"standardFilter":       "",
		"arrangeFilter":        "",
		"labelFilter":          "",
		"authenticationFilter": "",
		"keyword":              q.Keyword,
		"sortNumber":           q.Sort.Number,
		"satisfyStockType":     "",
		"startPrice":           q.PriceMin,
		"endPrice":             q.PriceMax,
		"demandNumber":         "",
		"spotFilter":           1,
		"discountFilter":       1,
		"hasDataFile":          false,
		"brandPlaceFilter":     "",
		"secondKeyword":        "",
		"queryParameterValue":  "",
		"lastParamName":        "",
	}
}

// ---- 接口原始结构（只声明用到的字段） ----

type rawResponse struct {
	Code   int        `json:"code"`
	Msg    string     `json:"msg"`
	Result *rawResult `json:"result"`
}

type rawResult struct {
	SearchResult *rawSearch `json:"searchResult"`
}

type rawSearch struct {
	ProductRecordList []rawRecord `json:"productRecordList"`
	TotalCount        int         `json:"totalCount"`
	CountPage         int         `json:"countPage"`
	PageSize          int         `json:"pageSize"`
}

type rawRecord struct {
	ProductVO         rawProduct        `json:"productVO"`
	ParamLinkedMap    map[string]string `json:"paramLinkedMap"`
	LightProductIntro string            `json:"lightProductIntro"`
}

type rawProduct struct {
	ProductCode    string     `json:"productCode"`
	ProductModel   string     `json:"productModel"`
	Brand          string     `json:"productGradePlateName"`
	Encapsulation  string     `json:"encapsulationModel"`
	ProductType    string     `json:"productType"`
	Stock          int64      `json:"stockNumber"`
	ValidStock     int64      `json:"validStockNumber"`
	Sales          int        `json:"recentlySalesCount"`
	MinBuyNumber   int        `json:"minBuyNumber"`
	MinPackNumber  int        `json:"productMinEncapsulationNumber"`
	MinPackUnit    string     `json:"productMinEncapsulationUnit"`
	SMTLabel       string     `json:"smtLabel"`
	ProductCycle   string     `json:"productCycle"`
	PriceList      []rawPrice `json:"productPriceList"`
	FileTypeVOList []rawFile  `json:"fileTypeVOList"`
}

type rawPrice struct {
	StartPurchasedNumber int     `json:"startPurchasedNumber"`
	ProductPrice         float64 `json:"productPrice"`
}

type rawFile struct {
	FileType     string `json:"fileType"`
	DetailVOList []struct {
		FileName    string `json:"fileName"`
		LinkAddress string `json:"linkAddress"`
		FileURL     string `json:"fileUrl"`
	} `json:"detailVOList"`
}

var highlightTags = regexp.MustCompile(`(?i)</?span(?:\s+[^>]*)?>`)

func (r rawRecord) toItem() Item {
	p := r.ProductVO
	return Item{
		Code:         p.ProductCode,
		Brand:        p.Brand,
		MPN:          p.ProductModel,
		Pkg:          p.Encapsulation,
		Description:  html.UnescapeString(highlightTags.ReplaceAllString(r.LightProductIntro, "")),
		Datasheet:    p.datasheetName(),
		DatasheetURL: p.datasheetURL(),
		Category:     p.ProductType,
		Params:       formatParams(r.ParamLinkedMap),
		SMT:          strings.TrimPrefix(p.SMTLabel, "SMT"),
		Pack:         formatPack(p.MinPackNumber, p.MinPackUnit),
		Sales:        p.Sales,
		Valid:        p.ValidStock,
		Price:        formatPrices(p.PriceList),
		MOQ:          p.MinBuyNumber,
		Stock:        p.Stock,
	}
}

// datasheetURL 仅返回数据手册的绝对 HTTP(S) 链接，不使用受保护的 fileUrl。
func (p rawProduct) datasheetURL() string {
	for _, f := range p.FileTypeVOList {
		if f.FileType != "pdf_property" {
			continue
		}
		for _, detail := range f.DetailVOList {
			u, err := url.Parse(detail.LinkAddress)
			if err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" {
				return detail.LinkAddress
			}
		}
	}
	return ""
}

// datasheetName 取数据手册的文件号/文件名。
func (p rawProduct) datasheetName() string {
	for _, f := range p.FileTypeVOList {
		if f.FileType != "pdf_property" || len(f.DetailVOList) == 0 {
			continue
		}
		if name := f.DetailVOList[0].FileName; name != "" {
			return name
		}
	}
	return ""
}

// formatParams 把关键参数压成单行 "k=v | k=v"。
// 分隔符用 " | "：中文参数值里会出现 、；,，只有竖线不冲突。
func formatParams(m map[string]string) string {
	if len(m) == 0 {
		return ""
	}
	// paramLinkedMap 是 map，顺序不稳定；按固定顺序输出常见选型参数，其余按名字排。
	// map 无序，但站方的顺序是有意义的（核心规格在前、描述性字段在后），
	// 这里用一张固定表近似还原它。
	priority := []string{
		"数量", "输出极性", "定时器数",
		"漏源电压(Vdss)", "连续漏极电流(Id)", "导通电阻(RDS(on))",
		"输入电压", "工作电压", "输出电压", "输出电流", "工作电流",
		"工作温度", "功能特性",
	}
	seen := make(map[string]bool, len(m))
	parts := make([]string, 0, len(m))
	add := func(k string) {
		if seen[k] {
			return
		}
		if v, ok := m[k]; ok {
			seen[k] = true
			parts = append(parts, k+"="+v)
		}
	}
	for _, k := range priority {
		add(k)
	}
	rest := make([]string, 0, len(m))
	for k := range m {
		if !seen[k] {
			rest = append(rest, k)
		}
	}
	sort.Strings(rest)
	for _, k := range rest {
		add(k)
	}
	return strings.Join(parts, " | ")
}

func formatPack(num int, unit string) string {
	if num == 0 {
		return ""
	}
	if unit == "" {
		return strconv.Itoa(num)
	}
	return strconv.Itoa(num) + "/" + unit
}

// formatPrices 把阶梯价压成 "1+=0.475, 10+=0.3742"。
func formatPrices(list []rawPrice) string {
	parts := make([]string, 0, len(list))
	for _, p := range list {
		if p.ProductPrice <= 0 {
			continue
		}
		parts = append(parts, strconv.Itoa(p.StartPurchasedNumber)+"+="+trimFloat(p.ProductPrice))
	}
	return strings.Join(parts, ", ")
}

// trimFloat 去掉多余的 0：0.4750 → 0.475，1.2297 → 1.2297。
func trimFloat(f float64) string {
	return strconv.FormatFloat(f, 'f', -1, 64)
}

func truncate(b []byte, n int) string {
	s := string(b)
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
