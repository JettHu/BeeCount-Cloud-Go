# BeeCount-Cloud-Go 候选包

此项目是独立的 BeeCount 兼容服务。当前候选包仅用于私有测试，未开放公共发行。上游名称用于说明兼容目标。项目原创代码采用 [AGPL-3.0-only](LICENSE)，历史来源与依赖声明见 [发布复核](RELEASE_REVIEW.md)。

## 从源码生成

使用干净 Git 检出、Go 1.27.5、原生 C 工具链和 Python 3.12 或更高版本。不要设置交叉编译环境变量。Python 只负责打包和验证，运行服务不依赖 Python。

```sh
python3 scripts/candidate.py
cd dist
shasum -a 256 -c *.sha256
```

构建脚本启用 CGO、只读模块和路径清理。为每个当前平台生成一个 tar.gz 和一个校验文件。包名带 Git 提交前 12 位、操作系统与架构。包内 BUILD.txt 和 `./beecount-go version` 显示完整提交。脚本会解压生成物，在临时目录用模拟服务管理器验证安装、启动、升级和回滚。校验文件只能检查内容完整性，不能代替可信来源或签名。

## 私有 CI

在私有主分支手动触发 Private candidates。Linux amd64、Linux arm64、macOS arm64 分别使用原生运行器构建，保留 7 天。仅授予代码读取权限，不创建标签、GitHub Release 或部署任务。不要直接上传整个工作目录，脚本按白名单打包。包中仅包含部分文档，完整链接请在对应提交的源码仓库查看。

Linux 包使用 Ubuntu 24.04 的 C 运行库，其他发行版及较旧 glibc 需要在目标环境验证或原生重新编译。macOS 包用于本地验证，未签名公证，不支持 systemd。Linux 部署前先核对目标架构、动态依赖与备份可恢复性，再阅读 [部署手册](deploy/README.md)，以解压出的 beecount-go 替代示例中的 trial。

## 发布门槛

1. 同一提交的兼容性、竞态检测与各架构包验证通过。复查依赖版本、THIRD-PARTY-NOTICES.txt、系统库及内嵌声明。
2. 确认历史来源授权并准备与运行版本相对应的源码和获取方式。核对 Git 历史、作者元数据与运维信息。
3. 发布前另行确定版本、签名和分发途径。当前流程到生成候选包为止。
