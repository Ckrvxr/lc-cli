# lc-cli

在终端搜索立创商城元器件。一次查询即可获取型号、封装、关键参数、阶梯价格、库存和 SMT 库别，结果以 YAML 输出，适合交给脚本或 AI 助手进一步筛选。

## 安装

### Homebrew（macOS / Linux）

```sh
brew install Ckrvxr/tap/lc-cli
```

### Scoop（Windows x64）

```powershell
scoop bucket add ckrvxr https://github.com/Ckrvxr/scoop-bucket.git
scoop install ckrvxr/lc-cli
```

也可以从 [GitHub Releases](https://github.com/Ckrvxr/lc-cli/releases) 下载适合当前系统的可执行文件。

### 从源码构建

需要 Go 1.27.4 或更新版本。在项目目录中运行：

```sh
go build -o lc-cli .
```

## 快速开始

安装后运行：

```sh
lc-cli login
lc-cli search AO3400
```

从源码构建时，使用 `./lc-cli` 运行上述命令。

`login` 会在终端显示二维码。使用微信扫码；如果手机出现提示，按提示完成操作。会话失效时重新登录，也可以用 `./lc-cli doctor` 检查会话和搜索接口。

下方示例使用源码构建后的 `./lc-cli`；使用包管理器安装时可直接运行 `lc-cli`。

## 搜索

```sh
# 按型号搜索
./lc-cli search NE555

# 按价格排序，查询第 1 至 2 页
./lc-cli search NE555 --sort 价格升序 --page 1-2

# 按品类搜索，并设置价格上限
./lc-cli search "电平转换器" --price-max 2
```

| 选项 | 说明 |
| --- | --- |
| `--sort` | `综合排序`（默认）、`价格升序`、`价格降序`、`库存升序`、`库存降序`、`销量降序` |
| `--page` | 单页 `N` 或区间 `A-B`，默认第 1 页；每页最多 30 条，一次最多查询 30 页 |
| `--price-min` | 单价下限，单位为元 |
| `--price-max` | 单价上限，单位为元 |

多页查询按 1.2 秒间隔串行请求。若中途部分页面失败，已获取的结果仍会输出，并在 `note` 中说明；处理结果时请留意该字段。

## 输出示例

以下为一次查询结果的节选；价格、库存和搜索排序会随商城数据变化。

```yaml
query: NE555
sort: 综合排序
page: 1
total_pages: 3
total_items: 67
items:
  - code: C7593
    brand: TI(德州仪器)
    mpn: NE555DR
    pkg: SOIC-8
    cat: 555定时器/计时器
    description: NE555 单精度定时器
    params: 定时器数=1 | 工作电压=4.5V~16V | 输出电流=200mA | 工作电流=2mA
    datasheet: https://www.ti.com/cn/lit/ds/symlink/sa555.pdf
    smt: 扩展库
    pack: 2500/圆盘
    price: 1+=0.6442, 10+=0.5078, 30+=0.4377
    moq: 1
    sales: 1808
    stock: 133142
    valid: 26628
```

| 字段 | 含义 |
| --- | --- |
| `code` / `brand` / `mpn` | 立创商品编号、品牌、厂商型号 |
| `pkg` / `cat` | 封装、商品类别 |
| `description` / `params` | 商品描述、商城提供的关键参数 |
| `datasheet` | 商城搜索结果提供的外部数据手册链接，仅在有链接时出现 |
| `smt` / `pack` | SMT 库别、包装数量 |
| `price` / `moq` | 人民币含税阶梯单价、起订量 |
| `sales` | 近期销量 |
| `stock` / `valid` | 总库存、可售库存 |

`price` 中的 `10+=0.5078` 表示对应阶梯从 10 件起，单价为 0.5078 元。空字段通常不会输出；`stock` 和 `valid` 即使为零也会显示。

站方搜索并非精确参数筛选，关键规格应以数据手册为准。当前只输出搜索结果中直接提供的外部手册链接；没有 `datasheet` 字段不代表商品一定没有手册。

## 其他命令

```sh
./lc-cli doctor       # 检查会话和搜索接口
./lc-cli logout       # 删除本地会话
./lc-cli version      # 显示版本
./lc-cli help         # 查看完整命令说明
go test ./...         # 运行测试
```

会话保存在系统用户配置目录的 `lc-cli/cookie.txt`；macOS 上通常为 `~/Library/Application Support/lc-cli/cookie.txt`。`logout` 删除该文件。商城接口和登录流程可能随站方更新而变化。

更多实现细节与接口实测见 [输入输出设计](docs/io-design.md)和[接口记录](docs/lcsc-api-notes.md)。

## 许可证

本项目采用 [Apache License 2.0](LICENSE)。
