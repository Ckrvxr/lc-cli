// Package session 负责会话 cookie 的存放。
//
// v1 只存一整包 cookie 字符串（登录 cookie 不区分会员价，只用于过 411 闸门），
// 见 docs/io-design.md §7。
package session

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Path 返回 cookie 文件路径：$XDG_CONFIG_HOME/lc-cli/cookie.txt。
func Path() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "lc-cli", "cookie.txt"), nil
}

// Load 读取本地会话文件；文件不存在时返回空串。
func Load() (string, string, error) {
	p, err := Path()
	if err != nil {
		return "", "", err
	}
	b, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return "", "", nil
	}
	if err != nil {
		return "", "", err
	}
	return strings.TrimSpace(string(b)), p, nil
}

// Save 写入 cookie，权限 0600。
func Save(cookie string) error {
	p, err := Path()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := f.Chmod(0o600); err != nil {
		return err
	}
	if err := f.Truncate(0); err != nil {
		return err
	}
	if _, err := f.WriteString(strings.TrimSpace(cookie) + "\n"); err != nil {
		return err
	}
	return f.Close()
}

// Clear 删除本地 cookie，文件不存在不算错误。
func Clear() error {
	p, err := Path()
	if err != nil {
		return err
	}
	if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// SessionKey 是真正的会话票据。实测只带这一个 cookie 就能搜出数据，
// 其余 cookie（埋点、购物车、风控辅助）都可以没有。
const SessionKey = "PRO_NEW_SID"

// HasSession 判断这份 cookie 里有没有会话票据。
func HasSession(cookie string) bool {
	for _, f := range strings.Split(cookie, ";") {
		k, _, ok := strings.Cut(strings.TrimSpace(f), "=")
		if ok && strings.TrimSpace(k) == SessionKey {
			return true
		}
	}
	return false
}

// Summary 描述一份 cookie 的规模，用来在 login/doctor 里回显（不打印内容）。
func Summary(cookie string) string {
	if cookie == "" {
		return "无"
	}
	fields := strings.Split(cookie, ";")
	keys := make([]string, 0, len(fields))
	for _, f := range fields {
		if k, _, ok := strings.Cut(strings.TrimSpace(f), "="); ok && k != "" {
			keys = append(keys, k)
		}
	}
	state := "缺少 " + SessionKey + "，可能未登录"
	if HasSession(cookie) {
		state = "含 " + SessionKey
	}
	return fmt.Sprintf("%d 项 cookie，%d 字节，%s", len(keys), len(cookie), state)
}
