# 贡献指南 · Contributing

欢迎提交最小复现、文档修正和兼容性测试。请用虚构账本和临时凭证。涉及隐私或安全问题时先看 [SECURITY.md](SECURITY.md)。

Use a disposable database and synthetic credentials. Include the Go version, OS, architecture, client version, expected behavior and a minimal reproduction. For protocol changes, identify the corresponding upstream revision and add a regression test.

## 本地检查 · Local checks

```sh
go build -o trial .
go vet ./...
go test -race ./...
BC_TEST_BINARY="$PWD/trial" go test -count=1 ./deploy
```

用 [REFERENCE.md](REFERENCE.md) 中的固定版本搭建官方对照环境，安装 rclone 并运行以下检查。不要在测试中连接实际服务。新接口需在 go_routes.txt 中登记。先审阅差异和响应语义，再决定是否更新基线。

Set BC_OFFICIAL_ROOT to a trusted checkout of the Python revision pinned in the compatibility workflow. Use a Python 3.12 virtual environment and install rclone. These checks execute code from that checkout. Review changes to the response contract before updating any baseline.

```sh
python3 -m pip install -c parity-constraints.txt -r "$BC_OFFICIAL_ROOT/requirements.txt"
python3 official_contract.py
python3 coverage_matrix.py --check
```

提交前确认没有密钥、数据库、真实网络地址或生产日志。说明引入的第三方代码、测试样本和许可来源。原创贡献按 [AGPL-3.0-only](LICENSE) 提交。

Keep private data out of commits. Document the origin and terms of any third-party material. Original contributions use [AGPL-3.0-only](LICENSE).
