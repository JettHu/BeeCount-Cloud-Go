# 下载与验证 BeeCount-Cloud-Go

从 [GitHub Releases](https://github.com/JettHu/BeeCount-Cloud-Go/releases/latest) 下载一个压缩包和同一版本的 `SHA256SUMS`。运行 `uname -sm` 确认系统和架构。

| 系统 | 处理器 | 文件名后缀 |
| --- | --- | --- |
| Linux | x86_64 | linux-amd64.tar.gz |
| Linux | aarch64 / arm64 | linux-arm64.tar.gz |
| macOS | Apple Silicon | darwin-arm64.tar.gz |
| macOS | Intel | darwin-amd64.tar.gz |

Linux 包静态链接 musl 和 SQLite，部署无需额外安装 Go 或数据库。Linux 安装器要求 systemd 和 useradd。macOS 包用于本机运行，没有 Apple Developer ID 签名和公证，不提供 systemd 安装。未提供 Windows 原生包。

## 校验和解压

在空目录中用 Bash 执行，版本和平台按实际下载修改。校验失败时不要安装。SHA-256 可以检测下载损坏，不能代替独立的签名验证。

```bash
set -euo pipefail
tag=v0.1.0
platform=linux-amd64
name="beecount-go-$tag-$platform"
base="https://github.com/JettHu/BeeCount-Cloud-Go/releases/download/$tag"
curl -fLO "$base/SHA256SUMS"
curl -fLO "$base/$name.tar.gz"
awk -v file="$name.tar.gz" '$2==file {print; n++} END {exit n!=1}' SHA256SUMS > selected.sha256
if command -v sha256sum >/dev/null; then
  sha256sum -c selected.sha256
else
  shasum -a 256 -c selected.sha256
fi
tar -xzf "$name.tar.gz"
cd "$name"
./beecount-go version
```

核对输出的提交号与发布标签一致。Linux 用户请继续阅读[安装与升级](deploy/README.md)。本机试用时跳过 README 的编译步骤，把 `./trial` 换成 `./beecount-go`。包内含许可证、依赖声明、配置示例及运维文档，完整源码见对应发布标签。第三方来源见[发布复核](RELEASE_REVIEW.md)。

## 维护者发布流程

1. 在干净的 Git 检出中，用 Go 1.27.5、原生 C 工具链及 Python 3.12 或更高版本执行 `python3 scripts/candidate.py`。Linux 复现发布构建时安装 musl-tools 和 binutils，设置 `CC=musl-gcc BC_STATIC_LINUX=1`。包输出到 dist，默认以提交号命名。
2. 手动运行 [Release binaries](https://github.com/JettHu/BeeCount-Cloud-Go/actions/workflows/release.yml) 只生成四个平台的候选包，保留七天。每个平台会解压并启动包内程序，以模拟的服务管理器验证安装、升级、回滚和数据库保留。
3. 确认同一提交的 Compatibility 工作流通过，复核来源和第三方声明。推送指向该提交的轻量标签，格式为 `vMAJOR.MINOR.PATCH`。工作流重新构建，检查架构、提交号及校验和，再创建未发布的 GitHub Release 草稿。仅草稿任务有仓库写权限。
4. 核对草稿中的四个包和 SHA256SUMS，补齐版本说明、限制和升级步骤后发布。已发布版本使用新标签进行修订。工作流不会连接生产服务器。
