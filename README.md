# lc-cli

立创商城（szlcsc.com）元器件选型数据命令行工具。搜索结果包含型号、商品描述、关键参数、阶梯价、库存和 SMT 库别，输出紧凑 YAML。

## 构建与测试

需要 Go 1.27.4 或更新版本。项目根目录执行：

```sh
make build          # 更新当前目录的 ./lc-cli
make test           # 运行全部测试
./lc-cli help
```

也可以直接执行 `go build -o lc-cli .` 和 `go test ./...`。`dist/` 里的文件是独立构建的发布产物，不会由 `make build` 更新。

## 登录与使用

```sh
./lc-cli login
./lc-cli doctor
./lc-cli search AO3400 --sort 价格升序 --page 1-2
./lc-cli logout
```

`login` 在终端显示微信扫码二维码。登录后使用 `doctor` 检查会话与接口。

会话默认存放在系统用户配置目录下的 `lc-cli/cookie.txt`（macOS 通常为 `~/Library/Application Support/lc-cli/cookie.txt`），文件权限设为仅当前用户可读写。`logout` 删除本地会话文件。

## 搜索说明

`search` 支持 `--sort`、`--page N|A-B`、`--price-min` 和 `--price-max`，详见 `./lc-cli help`。每页最多 30 条，多页请求按 1.2 秒间隔串行执行，以降低触发商城限流的概率。中途失败时可能返回已取得的部分结果，注意检查输出中的 `note`。

价格为人民币含税阶梯价；`stock` 是总库存，`valid` 是可售库存。站方检索并非严格参数过滤，选型时仍需核对规格和数据手册。部分结果提供站方返回的外部数据手册链接，是否可访问由链接来源决定；接口和登录流程依赖商城行为，可能随站方变更。

更详细的设计、接口实测和已知限制见 [输入输出设计](docs/io-design.md) 和 [接口记录](docs/lcsc-api-notes.md)。
