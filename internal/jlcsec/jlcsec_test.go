package jlcsec

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"math/big"
	"strings"
	"testing"

	"github.com/emmansun/gmsm/sm2"
)

// 用自生成的密钥对跑一遍：证明"base64 预编码 + C1C3C2 + 非压缩点"这套格式自洽，
// 且解密方需要先把解出的字节再 base64-decode 才拿回原始 JSON（前端反过来做）。
func TestRoundTrip(t *testing.T) {
	priv, err := sm2.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pubHex := "04" + hex.EncodeToString(priv.PublicKey.X.Bytes()) + hex.EncodeToString(priv.PublicKey.Y.Bytes())

	plain := `{"marketing":{"from":"shop"}}`
	got, err := encryptWith(pubHex, plain)
	if err != nil {
		t.Fatalf("加密失败：%v", err)
	}
	if !strings.HasPrefix(got, "04") {
		t.Errorf("密文应以 04 开头（非压缩点），得到 %s…", got[:4])
	}
	// 04 + C1(128) + C3(64) + C2(2*len(base64(plain)))
	b64len := len(base64.StdEncoding.EncodeToString([]byte(plain)))
	if want := 2 + 128 + 64 + 2*b64len; len(got) != want {
		t.Errorf("密文长度应为 %d，实际 %d", want, len(got))
	}

	ct, _ := hex.DecodeString(got)
	pt, err := priv.Decrypt(rand.Reader, ct, sm2.NewPlainDecrypterOpts(sm2.C1C3C2))
	if err != nil {
		t.Fatalf("解密失败：%v", err)
	}
	back, err := base64.StdEncoding.DecodeString(string(pt))
	if err != nil {
		t.Fatalf("解密结果不是 base64：%v", err)
	}
	if string(back) != plain {
		t.Errorf("往返不一致：%q != %q", back, plain)
	}
}

// 按前端算出来的那段 extendedParam 反推的明文长度应该是整数 JSON。
func TestBundledPublicKeyUsable(t *testing.T) {
	pub, err := parsePublicKey(PublicKeyHex)
	if err != nil {
		t.Fatalf("bundle 里的公钥解析失败：%v", err)
	}
	if pub.Curve.Params().Name != "" && !strings.Contains(strings.ToLower(pub.Curve.Params().Name), "sm2") {
		t.Logf("曲线名：%s", pub.Curve.Params().Name)
	}
	s, err := ExtendedParam(`{"bing":{"msclkid":"` + strings.Repeat("a", 16) + `"}}`)
	if err != nil {
		t.Fatal(err)
	}
	if len(s) < 200 || !strings.HasPrefix(s, "04") {
		t.Errorf("extendedParam 形状不对：%d 字节起头 %s", len(s), s[:6])
	}
}

func TestParsePublicKeyRejectsGarbage(t *testing.T) {
	if _, err := parsePublicKey("abcd"); err == nil {
		t.Error("长度不足应报错")
	}
	if _, err := parsePublicKey(strings.Repeat("0", 128)); err == nil {
		t.Error("(0,0) 不在曲线上，应报错")
	}
}

var _ = big.NewInt
