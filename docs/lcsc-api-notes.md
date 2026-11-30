# szlcsc.com 接口侦察报告

> 采集方式：Chrome（已登录）+ HAR；以及无 cookie 的 curl 直连复现。
> 采集时间：2026-11-30。所有字段名均为实测原文。

## 1. 搜索接口（核心）

```
POST https://so.szlcsc.com/query/product
Content-Type: application/json
Origin:  https://so.szlcsc.com
Referer: https://so.szlcsc.com/global.html?k=NE555
```

**不需要登录**：curl 无 cookie 直接 200，30 条，0.70s。实测浏览器发出的这个 XHR 本身也不带 cookie。

### 请求体（17 个字段，全部实测）

```json
{
  "currentPage": 1,
  "pageSize": 30,
  "catalogIdFilter": "",
  "brandIdFilter": "",
  "standardFilter": "",
  "arrangeFilter": "",
  "labelFilter": "",
  "authenticationFilter": "",
  "keyword": "NE555",
  "sortNumber": 1,
  "satisfyStockType": "",
  "startPrice": "",
  "endPrice": "",
  "demandNumber": "",
  "spotFilter": 1,
  "discountFilter": 1,
  "hasDataFile": false,
  "brandPlaceFilter": "",
  "secondKeyword": "",
  "queryParameterValue": "",
  "lastParamName": ""
}
```

已实测的字段语义：

| 字段 | 实测结论 |
|---|---|
| `pageSize` | 站方固定 30，传 100 返回空（`n=0, total=null`），**每页就是 30** |
| `currentPage` | 翻页有效（`currentPage=2` → 第 2 页 30 条，三页无重叠） |
| `standardFilter` | 封装过滤，**必须是字符串**（`"SOT-23"` → 86→61 条；传数组返回 0 条） |
| `startPrice` / `endPrice` | 单价区间，字符串，有效（`0.1~0.3` → 62 条） |
| `sortNumber` | 见下表；`0=综合, 1=价格升, 2=价格降, 4=库存降, 5=库存升, 6=销量降`（按返回数据单调性判定，非猜测） |
| `satisfyStockType` | 传 `2` 无变化，语义未定 |
| `demandNumber` | 传 1000 不改变返回的阶梯价，语义未定 |
| `catalogIdFilter` / `brandIdFilter` | 未验证（UI 上对应类目/品牌筛选，取值应来自 `searchResult.catalogGroup` / `gradePlateGroup`） |

排序实测（AO3400，第 2 条起看单调性）：

| sortNumber | 观察 |
|---|---|
| 0 | 综合排序，首条固定为热销（C20917，销量 22933） |
| 1 | 价格升序（0.1620 → 0.1012 → 0.1234） |
| 2 | 价格降序（2.9728 → 0.7489 → 0.6888 → 0.6323） |
| 4 / 8 / 10 | 库存降序（1047286 → 876021 → 566820 → 298709），取主值 4 |
| 5 / 9 / 11 | 库存升序（0 → 0 → 9 → 0），取主值 5 |
| 6 | 销量降序（5164 → 3418 → 1112 → 790 → 497 → 397 → 317） |
| 3 | 未知（227 → 5101 → 1894，非单调） |
| 7 | 只返回 1 条，更像筛选而非排序 |

首次是站方置顶热销，从第 2 条起才严格有序。

### 分页实测

AO3400（total 86）：`currentPage=1/2/3` → 30 / 30 / 26 条，三页两两无交集，并集正好 86。置顶条目只出现在第 1 页。

### 响应结构

```
result.searchResult
  ├ productRecordList[30]
  │   ├ productVO            ← 商品主数据（60+ 字段）
  │   ├ paramLinkedMap       ← 关键参数，4~6 项（这就是站方列表页显示的那几个）
  │   ├ totalStockNumber     ← 总库存（与 productVO.stockNumber 偶有差异，实测 138312 vs 133035）
  │   ├ smtStockNumber       ← 嘉立创 SMT 库存
  │   ├ jsWarehouseStockNumber / gdWarehouseStockNumber    ← 江苏/广东仓
  │   ├ productDiscountList / productCouponList …          ← 促销噪音，选型用不上
  │   └ isFavorite / rs_log …                              ← 埋点噪音
  ├ totalCount / countPage / pageSize / currentPage
  └ catalogGroup / gradePlateGroup / encapsulationGroup / arrangeGroup   ← 可用的筛选项清单
```

`productVO` 里选型真正需要的字段：

| 字段 | 实测值示例 |
|---|---|
| `productCode` | `C20917` |
| `productModel` | `AO3400A` |
| `productGradePlateName` | `TI(德州仪器)` / `万代…`（品牌带括号中文名） |
| `encapsulationModel` | `SOT-23` |
| `productType` | `场效应管(MOSFET)`（类目） |
| `stockNumber` | `650676` |
| `productPriceList[]` | `[{startPurchasedNumber:1, productPrice:0.475}, …]` 人民币，列表页标注「价格梯度(含税)」 |
| `minBuyNumber` | 起订量 |
| `productMinEncapsulationNumber` + `productMinEncapsulationUnit` | `3000` + `圆盘`（整盘数） |
| `smtLabel` | **`SMT基础库` / `SMT扩展库`** ← 直接决定贴片费，列表接口里就有 |
| `productCycle` | `normal` |
| `pdfDESProductId` | `E74608F71D3BAB2A` |
| `fileTypeVOList` | 数据手册直链：`{fileType:"pdf_property", detailVOList:[{fileName:"…英文规格书", linkAddress:"https://www.ti.com/cn/lit/ds/symlink/sa555.pdf"}]}` |
| `recentlySalesCount` | `1808`（销量） |
| `validStockNumber` / `usableTransitNum` / `hasStockNow` | 可用库存 / 在途 / 是否现货 |

## 2. 详情页（只在需要全量参数时才用）

```
GET https://item.szlcsc.com/{productId}.html     # 例：https://item.szlcsc.com/8070.html
```

Next.js SSR，`__NEXT_DATA__.props.pageProps`：

- `webData.paramList` ← **全量参数**（`{parameterName:"工作电流", parameterValue:"2mA"}`），NE555DR 6 条，而搜索接口的 `paramLinkedMap` 只有 4 条
- `webData.productRecord.smtLabel` / `productCycle` / `productPdfDesc`
- `productPdfDesc.productPDFDescVO` ← 产品介绍 + 特性（长文本，选型时很少需要）

**坑**：详情页的实时价格/库存走签名接口
`GET https://item.szlcsc.com/product/stock/price/sign?productId=8070&cvt=<base64>&nonce=<ms>&sign=<hash>`，
自己构造签名不现实。所以**价格库存一律从搜索接口拿**，详情页只用来补全量参数。

## 3. 其他接口（观察到的，v1 不一定要）

| 接口 | 用途 |
|---|---|
| `POST https://list.szlcsc.com/product/series` `{productCodeList:[30 个]}` | 同型号不同包装的 SPU 聚合（返回整包 productVO，无 cookie） |
| `POST https://icsearch.szlcsc.com/pc/p/sub/search/num` `{productCodes:[…]}` | 每个料的替代料数量 `subNum`（99 表示很多） |
| `POST https://overseas.szlcsc.com/overseas/search/{digikey,mouser,rscomponents,…}` | 海外渠道库存报价 |
| `POST https://activity.szlcsc.com/select/sku/tag` | 促销标签 |

## 4. 风控与容量

- 缺 `Origin` 的一次 curl 直接 403（2785B 的拦截页）；补齐 `Origin` + `Referer` 后正常。**Origin/Referer 必须带**。
- 连续请求之间留 1.2s 以上，实测 10+ 次连发未被拦。
- 单条响应原始 JSON ≈ 8.9KB（30 条 ≈ 267KB），其中 90% 是促销/埋点字段。投影到 12 个字段后约 450B/条。

## 5. 登录链路（真机 HAR 完整还原，2026-11-30）

浏览器实际顺序，每一步都验证过：

```
1. POST /api/cas/secret/update            → {keyId, privateHexKey, publicHexKey}
   （服务端直接下发 SM2 密钥对，含私钥）
2. POST /api/cas/sso/get-user-info        → 401
3. POST /api/cas/login/auto-login-with-cookie {appId:"LC_PUB"}
4. POST /api/cas/login/get-official-qrcode {appId, extendedParam, salesmanCode?}
                                          → {url, token, expireSeconds:300}
5. POST /api/cas/login/get-official-scan-result {token}   → {status:"CREATED"} … {status:"SUCCESS"}
6. POST /api/cas/login/get-init-session   {appId, clientType:"PC-WEB", extendedParam}
7. POST /api/cas/login/with-official-qrcode {token, isAutoLogin:true}
                                          → code:2017, data.authCode = "AC-xxxx"
8. POST /api/cas/secure/check-callback-url  {"callbackUrl":"https://member.szlcsc.com"}
9. GET  member.szlcsc.com/member/login.html?s=&c=&f=shop&bd_vid=&qhclickid=&jlc_vid=&msclkid=&jlcGroup_source=lc&spm=&code=AC-xxxx
      → 302 www.szlcsc.com?code=AC-xxxx，.szlcsc.com 会话 cookie 在这条链上落下
      （**code 必须拼在 member 这一跳**；直接访问 www.szlcsc.com?code= 不换票）
10. GET www.szlcsc.com/cas/user/info?code=AC-xxxx → 确认登录态
```

要点：

- **`extendedParam` 只在 URL 带营销参数时才发**（`bd_vid`/`msclkid`/`clickid`/`tx_callback`/`bili_track_id`/`from`/`s`，
  从 `location.search` 收集后持久化在 localStorage）。所以它不是设备指纹，**不是**登录失败的原因。
- **`PROD-JLC-CAS-SID` 是登录的结果，不是前提**：新开的浏览器在扫码前 `.jlc.com` 上只有
  `_jlc_fid`/`device_id`/`__sameSiteCheck__`/`_jlc_apm_cfg`，登录后才多出 `PROD-JLC-CAS-SID`。
  反过来拿"已登录"的 cookie 去跑新流程会得到 `500`（会话已消耗），当时被我误判成门槛。
- **`JSec-X-Df` 不是按请求体算的签名**：前端取的是埋点 SDK 的 `visitorId`，
  和 `X-JLC-ClientUuid`/`X-JLC-CAS-TaceId` 一样都是 **32 位十六进制随机值**，可以自建。
- **`extendedParam` 用的是 bundle 里的常量公钥**（`store.state.sm2PublicKey`，
  `043b2759c70dab47…`），不是 `secret/update` 返回的那对 key。`secret/update` 的
  `keyId` 只作为 `secretkey` 头随行；它每次调用会变（实测见 `defaultKeyId` 也见 UUID）。
- **`sm2Encrypt` 有个容易漏的细节**：明文要先 **base64 一次**再 SM2 加密，密文 = `04` + C1C3C2。
  已用 `github.com/emmansun/gmsm` 复刻（`internal/jlcsec`），长度与抓包样本逐项对上。
- **native 全链路已真机跑通到 authCode**：`login --debug` 打出 `with-official-qrcode: authCode=AC-…(35 字节)`。
- **每个 `/api/cas/` 请求都带 4 个自定义头**：`JSec-X-Df`（32 位十六进制，疑似按请求体+时间戳算的防重放签名）、
  `X-JLC-CAS-TaceId`（uuid）、`X-JLC-ClientInfo`（base64 的客户端信息 JSON）、`Support-Cookie-SameSite: true`。
  缺这些头时 `secret/update` 直接 500。
- 唯一还没在真机上确认的尾巴：第 9 跳落下 `PRO_NEW_SID` 的确切位置（早期版本把 code
  拼在了 `www.szlcsc.com` 上，导致拿到了 authCode 却没换到 cookie）。
