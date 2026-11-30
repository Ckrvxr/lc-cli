// Package lcsc 封装 szlcsc.com 搜索接口。
//
// 接口事实见 docs/lcsc-api-notes.md：POST https://so.szlcsc.com/query/product，
// 每页固定 30 条，无 cookie 会被配额闸门拦成 411（强制用户登录）。
package lcsc

import (
	"errors"
	"fmt"
)

// Sort 是站方 sortNumber 的语义封装。取值全部实测得出，见 docs/lcsc-api-notes.md。
type Sort struct {
	Name   string
	Number int
}

var (
	SortDefault   = Sort{"综合排序", 0}
	SortPriceAsc  = Sort{"价格升序", 1}
	SortPriceDesc = Sort{"价格降序", 2}
	SortStockDesc = Sort{"库存降序", 4}
	SortStockAsc  = Sort{"库存升序", 5}
	SortSalesDesc = Sort{"销量降序", 6}
	sorts         = []Sort{SortDefault, SortPriceAsc, SortPriceDesc, SortStockAsc, SortStockDesc, SortSalesDesc}
)

// Sorts 返回全部可选排序。
func Sorts() []Sort { return sorts }

// ParseSort 按中文名解析排序，空字符串取默认值。
func ParseSort(name string) (Sort, error) {
	if name == "" {
		return SortDefault, nil
	}
	for _, s := range sorts {
		if s.Name == name {
			return s, nil
		}
	}
	return Sort{}, fmt.Errorf("未知排序 %q，可选：%s", name, sortNames())
}

func sortNames() string {
	out := ""
	for i, s := range sorts {
		if i > 0 {
			out += "/"
		}
		out += s.Name
	}
	return out
}

// Query 是一次搜索的参数。
type Query struct {
	Keyword  string
	Sort     Sort
	Page     int
	PriceMin string // 元，空串表示不限
	PriceMax string
}

// Item 是输出给 agent 的一条候选。字段顺序即 YAML 输出顺序。
type Item struct {
	Code         string // LCSC 编号 C20917
	Brand        string // AOS
	MPN          string // AO3400A
	Pkg          string // SOT-23
	Description  string // 商品描述
	Datasheet    string // 数据手册文件号或文件名
	DatasheetURL string // 数据手册的 HTTP(S) 链接（如有）
	Category     string // 场效应管(MOSFET)
	Params       string // 关键参数，单行 k=v | k=v
	SMT          string // 基础库 / 扩展库
	Pack         string // 3000/圆盘
	Sales        int    // 近期销量
	Valid        int64  // 可售库存
	Price        string // 1+=0.475, 10+=0.3742
	MOQ          int    // 起订量
	Stock        int64  // 总库存
}

// Meta 是一次搜索的分页元信息。
type Meta struct {
	Query      string
	Sort       string
	Page       string // 用户写的原样，如 "1" 或 "2-3"
	PageSize   int
	TotalPages int
	TotalItems int
	Note       string
}

// Result 是命令层的完整返回。
type Result struct {
	Meta
	Items []Item
}

// 错误分类，供命令层映射退出码。
var (
	ErrNeedLogin  = errors.New("需要登录")
	ErrBlocked    = errors.New("请求被拦截")
	ErrSchema     = errors.New("响应结构变化")
	ErrSchemaHint = errors.New("未找到 result.searchResult.productRecordList")
)

// APIError 是接口在 HTTP 200 下返回的业务错误（例如 code=411）。
type APIError struct {
	Code int
	Msg  string
}

func (e *APIError) Error() string { return fmt.Sprintf("接口返回 %d：%s", e.Code, e.Msg) }

// wrap 把业务错误翻译成分类型错误。
func wrap(code int, msg string) error {
	switch code {
	case 411:
		return fmt.Errorf("%w：%w", ErrNeedLogin, &APIError{code, msg})
	default:
		return &APIError{code, msg}
	}
}
