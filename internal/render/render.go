// Package render 负责输出。YAML 是手写的，因为需要严格控制成单行紧凑格式：
// 用现成的 YAML 库会把长字符串折行、给值加引号，体积翻倍（见设计文档 §4）。
package render

import (
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/ckrvxr/lc-cli/internal/lcsc"
)

// YAML 输出默认格式。
func YAML(w io.Writer, r lcsc.Result) error {
	var b strings.Builder

	field := func(k, v string) {
		if v == "" {
			return
		}
		b.WriteString(k)
		b.WriteString(": ")
		b.WriteString(scalar(v))
		b.WriteString("\n")
	}
	// page 可能是 "1" 或 "1-3"：数字形态不该被加引号
	fieldRaw := func(k, v string) {
		if v == "" {
			return
		}
		b.WriteString(k)
		b.WriteString(": ")
		b.WriteString(plainScalar(v))
		b.WriteString("\n")
	}
	number := func(k string, v int) {
		b.WriteString(fmt.Sprintf("%s: %d\n", k, v))
	}

	field("query", r.Query)
	field("sort", r.Sort)
	fieldRaw("page", r.Page)
	number("total_pages", r.TotalPages)
	number("total_items", r.TotalItems)
	field("note", r.Note)
	b.WriteString("items:\n")

	if len(r.Items) == 0 {
		b.WriteString("  []\n")
	}
	for _, it := range r.Items {
		prefix := "  - "
		item := func(k, v string) {
			if v == "" {
				return
			}
			b.WriteString(prefix)
			b.WriteString(k)
			b.WriteString(": ")
			b.WriteString(scalar(v))
			b.WriteString("\n")
			prefix = "    "
		}
		// 数字字段直接写裸值，不能被 scalar() 当成字符串加引号
		itemNum := func(k string, v int64) {
			b.WriteString(prefix)
			b.WriteString(k)
			b.WriteString(": ")
			b.WriteString(strconv.FormatInt(v, 10))
			b.WriteString("\n")
			prefix = "    "
		}

		item("code", it.Code)
		item("brand", it.Brand)
		item("mpn", it.MPN)
		item("pkg", it.Pkg)
		item("cat", it.Category)
		item("description", it.Description)
		item("params", it.Params)
		item("datasheet", it.DatasheetURL)
		item("smt", it.SMT)
		item("pack", it.Pack)
		item("price", it.Price)
		if it.MOQ > 0 {
			itemNum("moq", int64(it.MOQ))
		}
		if it.Sales > 0 {
			itemNum("sales", int64(it.Sales))
		}
		itemNum("stock", it.Stock)
		itemNum("valid", it.Valid)
		b.WriteString("\n")
	}

	_, err := io.WriteString(w, strings.TrimRight(b.String(), "\n")+"\n")
	return err
}

// plainScalar 不做数字判断，用于 page 这种可能是纯数字的字段。
func plainScalar(s string) string {
	if s == "" {
		return `""`
	}
	if strings.Contains(s, ": ") || strings.Contains(s, " #") {
		return strconv.Quote(s)
	}
	if strings.ContainsAny(s[:1], "-?:,[]{}#&*!|>'\"%@`") {
		return strconv.Quote(s)
	}
	return s
}

// scalar 决定一个值要不要加引号。规则来自设计文档 §4：
// 只有会破坏 YAML 语义（含 ": "、" #"、以特殊字符开头、看起来像数字）时才引。
func scalar(s string) string {
	if s == "" {
		return `""`
	}
	if strings.TrimSpace(s) != s || strings.ContainsAny(s, "\n\r\t") {
		return strconv.Quote(s)
	}
	switch strings.ToLower(s) {
	case "true", "false", "null", "~", "yes", "no", "on", "off", ".nan", ".inf", "+.inf", "-.inf":
		return strconv.Quote(s)
	}
	if _, err := strconv.ParseFloat(s, 64); err == nil {
		return strconv.Quote(s) // 纯数字当字符串，避免被解析成 number
	}
	return plainScalar(s)
}
