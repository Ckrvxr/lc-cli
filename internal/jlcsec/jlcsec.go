// Package jlcsec 复刻 passport.jlc.com 前端 sm2.js 里的 sm2Encrypt()。
//
// 前端实现（sm2.js 尾部，逐行对照）：
//
//	function sm2Encrypt(data, publickey, cipherMode) {
//	    cipherMode = cipherMode == 0 ? cipherMode : 1;          // 1 = C1C3C2
//	    var msgData = CryptoJS.enc.Utf8.parse(data);
//	    msgData = CryptoJS.enc.Base64.stringify(msgData);        // 先 base64
//	    msgData = CryptoJS.enc.Utf8.parse(msgData);              // 再按字节取
//	    ...
//	    return '04' + encryptData;                               // C1C3C2 的 hex
//	}
//
// 明文要先 base64 一遍再加密，这是最容易漏的一步。
// 公钥是打包进前端 bundle 的常量（store.state.sm2PublicKey），不是接口下发的。
package jlcsec

import (
	"crypto/ecdsa"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"math/big"

	"github.com/emmansun/gmsm/sm2"
)

// PublicKeyHex 是前端 bundle 里写死的 SM2 公钥（U4 开头的非压缩点）。
// 从 https://static-passport.jlc.com/jlc/prod/app/nuxt/js/e76bd8c4cdb709ec.js
// 的 store 初始 state.sm2PublicKey 抄出；站方换 key 时这里要跟着换。
const PublicKeyHex = "043b2759c70dab4718520cad55ac41eea6f8922c1309afb788f7578b3e585b167811023effefc2b9193cd93ae9c9a2a864e5fffbf7517c679f40cbf4c4630aa28c"

// ExtendedParam 按前端的方式把业务参数加密成 extendedParam 字段。
// 入参是 JSON 字符串，返回十六进制密文（04 前缀 + C1C3C2）。
func ExtendedParam(jsonString string) (string, error) {
	return encryptWith(PublicKeyHex, jsonString)
}

func encryptWith(pubKeyHex, plaintext string) (string, error) {
	pub, err := parsePublicKey(pubKeyHex)
	if err != nil {
		return "", err
	}

	// base64(utf8(plaintext)) 的字节，和前端一致
	b64 := base64.StdEncoding.EncodeToString([]byte(plaintext))

	ct, err := sm2.Encrypt(rand.Reader, pub, []byte(b64),
		sm2.NewPlainEncrypterOpts(sm2.MarshalUncompressed, sm2.C1C3C2))
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(ct), nil
}

// parsePublicKey 支持 "04"+X+Y 或裸 X+Y 两种写法（前端会自己截尾 128 位）。
func parsePublicKey(pubKeyHex string) (*ecdsa.PublicKey, error) {
	h := pubKeyHex
	if len(h) > 128 {
		h = h[len(h)-128:]
	}
	if len(h) != 128 {
		return nil, fmt.Errorf("公钥长度应为 128 位十六进制，实际 %d", len(h))
	}
	x, ok := new(big.Int).SetString(h[:64], 16)
	if !ok {
		return nil, fmt.Errorf("公钥 X 解析失败")
	}
	y, ok := new(big.Int).SetString(h[64:], 16)
	if !ok {
		return nil, fmt.Errorf("公钥 Y 解析失败")
	}
	curve := sm2.P256()
	if !curve.IsOnCurve(x, y) {
		return nil, fmt.Errorf("公钥点不在 SM2 曲线上")
	}
	return &ecdsa.PublicKey{Curve: curve, X: x, Y: y}, nil
}
