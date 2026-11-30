# lc-cli v1 输入输出设计（基于 szlcsc.com 实测数据）

> 数据依据：`docs/lcsc-api-notes.md`。文中每个字段值都取自 2026-11-30 的真实响应，不是示例占位。

## 1. 三个改变设计的实测结论

1. **必须登录，但不是为了价格。** 匿名请求打到第 10 几次后接口返回 `{"code":411,"msg":"强制用户登录！！！"}`。带 `.szlcsc.com` 会话 cookie 后恢复。而同一个料（C20917 / AO3400A）登录前后的单价完全一致（1+=0.475），所以 **cookie 的作用是过闸门，不是会员价**。
2. **每页是 30 条，不是 25。** `pageSize` 传 100 返回空数组，站方硬固定 30。
3. **一个请求就能拿到全套选型数据。** `productVO` 里自带 `smtLabel`（`SMT基础库` / `SMT扩展库`，直接决定贴片费）、`productCycle`、`recentlySalesCount`、`validStockNumber`、`paramLinkedMap`（4~6 个关键参数）、阶梯价、数据手册文件号。**不需要再抓详情页**。

## 2. 命令面（v1）

```
lc-cli help                        # 显示帮助
lc-cli login                       # 微信扫码登录，保存会话到本地文件
lc-cli logout                      # 清除本地会话
lc-cli doctor                      # 会话/接口/字段/延迟 体检
lc-cli search <keyword> [flags]    # 唯一的核心命令
```

`search` 的 flags：

| flag | 默认 | 映射到的接口字段 | 实测 |
|---|---|---|---|
| `--sort` | `综合排序` | `sortNumber` | `综合排序=0`、`价格升序=1`、`价格降序=2`、`库存降序=4`、`库存升序=5`、`销量降序=6` |
| `--page` | `1` | `currentPage` | 单页 `N` 或区间 `A-B`，区间串行抓取后合并（见 §3.5） |
| `--price-min` / `--price-max` | 空 | `startPrice` / `endPrice` | `0.1~0.3` → 62 条 |

不提供 `--limit`：一页就是 30，要更少由 agent 自己截断。

排序号是实测出来的：同一 query 下按返回数据单调性判定（首条是站方置顶热销，从第 2 条起才严格有序）。`sort=4/8/10` 都是库存降序，`5/9/11` 都是库存升序，取主值 4 和 5。

### 2.1 页码语法

- 不传 `--page` → 只抓第 1 页（30 条，≈15 KB）。默认不替 agent 预取。
- `--page 3` → 只第 3 页。
- `--page 1-3` / `2-3` → 显式区间，逐个 `currentPage` 串行请求后合并（90 / 60 条，≈45 / 30 KB）。
- 区间超出 `total_pages` 的部分直接跳过，不空翻。

## 3. 输出（真实数据）

```yaml
# lc-cli search AO3400 --sort 价格升序 --page 1-3
query: AO3400
sort: 价格升序
page: 1-3
total_pages: 3
total_items: 86
items:
  - code: C20917
    brand: AOS
    mpn: AO3400A
    pkg: SOT-23
    cat: 场效应管(MOSFET)
    params: 数量=1个N沟道 | 漏源电压(Vdss)=30V | 连续漏极电流(Id)=5.7A | 导通电阻(RDS(on))=48mΩ@2.5V
    smt: 基础库
    pack: 3000/圆盘
    price: 1+=0.475, 10+=0.3742, 30+=0.3223, 100+=0.2796, 600+=0.2647, 1200+=0.2546
    moq: 1
    sales: 22933
    stock: 650511
    valid: 130102

  - code: C5296723
    brand: JSMSEMI(杰盛微)
    mpn: AO3400
    pkg: SOT-23
    cat: 场效应管(MOSFET)
    params: 数量=1个N沟道 | 漏源电压(Vdss)=30V | 连续漏极电流(Id)=5.8A | 导通电阻(RDS(on))=40mΩ@4.5V
    smt: 扩展库
    pack: 3000/圆盘
    price: 1+=0.162, 10+=0.1406, 30+=0.1288, 150+=0.1216, 450+=0.1155, 1050+=0.1121
    moq: 1
    sales: 242
    stock: 298689
    valid: 14934

  - code: C7593
    brand: TI(德州仪器)
    mpn: NE555DR
    pkg: SOIC-8
    cat: 555定时器/计时器
    params: 定时器数=1 | 工作电压=4.5V~16V | 输出电流=200mA | 工作电流=2mA
    smt: 扩展库
    pack: 2500/圆盘
    price: 1+=0.6442, 10+=0.5078, 30+=0.4377, 100+=0.3799, 500+=0.3597, 1000+=0.3461
    moq: 1
    sales: 1808
    stock: 138307
    valid: 27661
```

单条约 490 字节：默认单页 30 条 ≈ 14 KB ≈ 4 K token；显式 `--page 1-3` 拿满 86 条 ≈ 42 KB ≈ 12 K token（原始响应 3×267 KB，砍掉 94%）。

### 3.5 多页聚合规则

- `--page` 接受 `2` 或 `1-3`；区间逐个 `currentPage` 串行请求，请求间隔 ≥ 1.2s（实测安全阈值，更快会撞 411 配额）。
- 到达 `total_pages` 就停，不空翻：`--page 4-5` 在只有 3 页的关键词上返回 `total_pages: 3, items: []` + `note`。代价是**最多多发 1 个请求**（必须先问一次才知道总页数），实现已如此。
- 站方分页无重叠（实测 AO3400 三页 30/30/26，两两无交集），仍按 `code` 去重作为兜底。
- 置顶热销只出现在第 1 页，所以“排序从第 2 条起才严格有序”只对第 1 页成立。
- 延迟预期：单页 ≈ 0.7s；三页区间 ≈ 4~6s。

### 字段取舍

| 出 | 理由 |
|---|---|
| `code` | 下单用的立创商品编号 |
| `smt` | `基础库`/`扩展库` 决定贴片费，选型必须知道 |
| `stock` + `valid` | 总库存和可售库存实测差 5 倍（650676 vs 130135），只给一个会误判 |
| `sales` | 判断"是不是主流料"，比综合排序更可靠 |
| `pack` | `3000/圆盘` 决定采购是否要凑整盘 |
| `params` | 站方给的关键参数正好是选型用的那几个（MOSFET 给 Vdss/Id/RDS(on)@Vgs） |

| 不出 | 理由 |
|---|---|
| `productPriceList[]` 里的 `minEncapsulationUnitPrice`/`addStockPrice`/`epEncapNum` | 计算用中间量 |
| 促销字段（`productCouponList`、`productDiscountList`、`groupActivityProductVO`） | 一次 30 条里占了 90% 的字节，选型用不上 |
| `jsWarehouseStockNumber` / `gdWarehouseStockNumber` / `hkStockNumber` | 分仓信息，先合并进 `stock` |
| `breviaryImageUrl` / `edaSvgInfo` / `lcedaProjectUrl` | 图和非结构化 |
| 详情页的 `paramList` 全量参数 | 搜索的 4~6 个关键参数已够粗筛；其余参数靠关键词收窄（见 §4.1） |

## 4. 排版规则

- 参数压单行 `名称=值`，用 ` | ` 分隔（中文值里会出现 `、`、`；`、`,`，只有 `|` 安全）。
- 阶梯价压单行 `起订量+=单价`，用 `, ` 分隔，币种（CNY 含税）在文档层说明，不逐条重复。
- 短键名、空值不出键，可能改变 YAML 语义的字符串加引号。

### 4.1 把参数塞进关键词：能筛不能看（实测）

| 关键词 | 结果数 | 结论 |
|---|---|---|
| `BSS138` | 268 | 基线 |
| `BSS138 阈值电压` | **25** | 加参数名能收窄，且命中的都是 BSS138 系列 |
| `BSS138 Vgs` | 62 | 同上，英文缩写也吃 |
| `BSS138 1.1V` | **1500** | 加数值反而把池子扩大 5 倍，污染严重 |
| `BSS138 阈值电压 1.1V` | 1500 | 只要出现数值，收窄效果就被冲掉 |

机制：站方的全文索引包含参数表，所以**参数名**是一个"文档里有没有这个字段"的过滤词，而**数值**会被当成普通词参与召回，把无关料一起捞进来。

所以 v1 的用法约定是：**关键词可以带参数名，不要带参数值**；数值判断交给 agent 读 `params` 自己做。代价是 `params` 里永远看不到阈值电压/Ciss 这类非关键参数——要看只能翻 datasheet。这是 2026-11-30 的决定：不做 `--params`。

## 5. 错误与退出码

| 退出码 | 场景 | 输出 |
|---|---|---|
| 0 | 成功 | 正常记录 |
| 0 | 无结果 | `total_items: 0`，`items: []` |
| 0 | 页码越界 | 首次请求获知总页数后停止，`note: page 4-5 超出范围（共 3 页）`，`items: []` |
| 0 | 部分页失败 | 返回已拿到的条目 + `note: page 2 请求失败（411，需要登录），已跳过` |
| 2 | 用法错误 | `错误: 未知排序 "价格"，可选：综合排序/价格升序/价格降序/库存升序/库存降序/销量降序` |
| 3 | 未登录 / 会话失效（接口 411 `强制用户登录！！！`） | 第一页就 411 时：`错误: 需要登录（接口返回 411），运行 lc-cli login` |
| 4 | 风控拦截（缺 Origin/Referer 时的 403） | `错误: 请求被拦截（403），检查请求头后重试` |
| 5 | 响应结构变化 | `错误: 解析失败——未找到 result.searchResult.productRecordList（szlcsc 可能改版）` |
| 6 | 网络/超时 | `错误: 请求超时（15s）` |

## 6. `doctor`

```
$ lc-cli doctor
cookie   ok     2 项 cookie，119 字节，含 PRO_NEW_SID（来源 ~/Library/Application Support/lc-cli/cookie.txt）
search   ok     AO3400 → 86 条，本页 30 条，耗时 0.63s
fields   ok     code/brand/mpn/pkg/price/params/smt 全部存在
source   szlcsc.com（中文站，CNY 含税），共 3 页，3 项检查
```

三项检查：会话、搜索接口、输出字段。失败那一行直接给下一步（`没有会话，运行 lc-cli login`、
`缺少字段：smt（站方可能改版）`），搜索或会话失败就按错误类型返回退出码。

## 7. `login`：微信扫码（原生，已真机跑通）

```
$ lc-cli login
<终端二维码 41 列 × 21 行>
请用微信扫码扫描上面的二维码登录嘉立创，二维码将在 291 秒后失效。
已扫码，请在手机上点「关注公众号」完成登录
登录确认中（SUCCESS）…
已登录：2 项 cookie，119 字节，含 PRO_NEW_SID
  保存到 ~/Library/Application Support/lc-cli/cookie.txt
下一步：lc-cli doctor 验证会话是否可用
```

提示语画在二维码下方，剩余秒数每秒原地刷新一次（`
` + 清行）；输出不是 tty 时不刷新，只打印一次，
避免往管道和日志里塞控制序列。状态一变就停掉倒计时、擦掉那一行，再接着打印提示。

`login --debug` 额外打印 keyId、轮询附带字段、authCode 长度（打码）、每一跳后的 cookie 条数。
失败分三种：`EXPIRED` → "二维码已过期，重新运行 lc-cli login"（退出码 6）；服务端拒绝 → 带上站方 code（如 10220）；Ctrl+C → "已取消"。

链路（真机 HAR + 前端 bundle 还原，细节见 `docs/lcsc-api-notes.md` §5）：

1. `POST /api/cas/secret/update`，**空 body、不带 Content-Type**（带 JSON 会 500）→ `keyId`。
   `keyId` 每次调用会变（实测见过 `defaultKeyId` 和 UUID），只作为 `secretkey` 头随行。
2. `POST /api/cas/login/get-official-qrcode` `{appId, extendedParam, salesmanCode:""}` → `{url, token, expireSeconds:300}`。
   `extendedParam` 用前端 bundle 里的常量公钥 SM2 加密（`internal/jlcsec`），明文要先 base64 一遍。
3. `GET {url}` → 微信 `showqrcode` 返回 JPEG 430×430（37×37 模块，模块 10px，静区 3 模块）。
4. `POST /api/cas/login/get-official-scan-result` `{token}`，2s 一次 → `status`：
   `CREATED` → `SCANNED`（已扫、手机上还没点确认，继续轮询）→ `SUCCESS`；超时 `EXPIRED`。
   真机实测这个响应只有 `status`，没有 `loginOauthCode`。
5. `POST /api/cas/login/get-init-session` `{appId, clientType:"PC-WEB", extendedParam}`。
6. `POST /api/cas/login/with-official-qrcode` `{token, isAutoLogin:true}` → `code:2017`、`data.authCode`（`AC-…`，35 字节）。
   未扫码的 token 也回 `10220`，所以不能拿它区分"缺参数"和"没扫码"。
7. `POST /api/cas/secure/check-callback-url` `{"callbackUrl":"https://member.szlcsc.com"}`。
8. `GET member.szlcsc.com/member/login.html?s=&c=&f=shop&…&code=<authCode>` → 302 `www.szlcsc.com?code=<authCode>`，
   `PRO_NEW_SID` 在这条链上落下。**code 必须拼在 member 这一跳**，直接给 www.szlcsc.com 不换票。
9. `GET www.szlcsc.com/cas/user/info` 校验会话（未登录 401）。

终端渲染：`internal/qrterm` 先量出模块边长（左上定位图案首个深色游程 ÷ 7），按网格采样，再用半块字符
`▀` 加前景/背景色输出 1 模块宽 × 2 模块高的格子，不依赖二维码编解码库。

颜色只能用固定色。第一版用了 SGR `107`/`97`（ANSI「亮白」），那是调色板索引，显示成什么由终端主题决定，
实测在 Warp 下渲染成灰底。现在默认走 256 色固定调色板的 `231`(#ffffff)/`16`(#000000)，
`COLORTERM=truecolor|24bit` 时走 24 位真彩；`NO_COLOR` 或输出不是 tty 时不发转义序列，只画 `▀▄█` 形状。
一格可能是"上深下浅"，所以前景色和背景色分开取。

验收方式：`cmd/qrpreview`（开发用）把测试图按指定配色打到 stdout，经 ANSI→PNG 还原后用 zxing-cpp 解码，
两种配色都能读出 `http://weixin.qq.com/q/…`，像素统计为纯白 36864 / 纯黑 25128，无灰。

## 8. 待定 / 风险

1. **数据手册链接只在站方提供外部地址时输出。** 搜索响应的 `pdf_property.linkAddress` 有时包含厂商的 HTTP(S) 数据手册链接；2026-12-01 查询 NE555 时返回了 TI 链接，抽查可访问。覆盖率和长期可用性未知。站方托管的相对 `fileUrl` 曾返回 403，因此不把它当作直链。
2. **`satisfyStockType` / `spotFilter` / `demandNumber` 语义未定**，暂时不暴露成 flag。
4. **411 的触发阈值**：匿名约 10~15 次后开始 411，具体次数没测出来；登录态是否也有配额上限未知。“区间页码×多次搜索”会不会撞墙，实现时要拿真机跑一遍。
5. **鉴权形式**：目前是整包 cookie 回放。若站方加 `sign`/`nonce`（详情页的价格接口已经有 `cvt/nonce/sign`），搜索接口可能也会加，届时整个方案要重做。

## 9. 实现状态

已实现（`main.go` + `internal/{lcsc,session,render,login,qrterm,jlcsec}`，依赖 `github.com/emmansun/gmsm`）：

| 项 | 状态 |
|---|---|
| `search` 关键词 + 6 种排序 + `--page N\|A-B` + 价格区间 | 可跑，实测 AO3400 `--page 1-3` 输出 86 条 38 KB，耗时 4.0s |
| 分页聚合：1.2s 间隔、按 `code` 去重、尾页失败降级 | 可跑 |
| 退出码 0/2/3/4/5/6 | 可跑（411 → 3 已实测） |
| `doctor` 三项检查（会话 / 搜索 / 字段） | 可跑 |
| `login` 微信扫码（出码/轮询/SUCCESS/with-official-qrcode）/ `logout` | 出码、轮询及换取会话曾真机验证；具体见 §7 |
| YAML 手写 emitter（单行参数、裸数字、只有必要时加引号） | 可跑，`yq` 解析通过 |
| `--params` 全量参数（抓详情页） | **决定不做**：详情页有 405 频控（实测 4 个里挡了 3 个），代价高于收益 |
| keychain 存放 | 未做（当前 0600 文件） |
| 结果缓存 | 不提供，每次搜索直接请求接口 |
| 单元测试（排序表、参数压缩、页码解析、Item 映射、登录链路、SM2 往返、二维码配色） | 32 个，`go test ./...` 通过 |
| 输出字段 | 原有选型字段不变；有可用的外部 `linkAddress` 时额外输出 `datasheet` |
