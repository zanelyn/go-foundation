# Go Foundation

[English](README.md) | 简体中文

[![CI](https://github.com/zanelyn/go-foundation/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/zanelyn/go-foundation/actions/workflows/ci.yml)
[![Go Reference](https://pkg.go.dev/badge/github.com/zanelyn/go-foundation/architecture.svg)](https://pkg.go.dev/github.com/zanelyn/go-foundation/architecture)
[![Go Version](https://img.shields.io/github/go-mod/go-version/zanelyn/go-foundation)](go.mod)
[![Version](https://img.shields.io/github/v/tag/zanelyn/go-foundation?sort=semver&label=version)](https://github.com/zanelyn/go-foundation/tags)
[![License](https://img.shields.io/badge/License-Apache--2.0-blue)](LICENSE)

[快速接入](#快速接入) · [升级](#升级) · [策略示例](engineering/architecture/policy.go) · [反馈](#反馈与安全)

Go Foundation 是 zanelyn 各 Go 仓库共用的工程工具与规范。接入后，项目会一并安装 11 个内嵌的配置、协作规则和 VS Code 工作区文件，同时完全保留自身 `Taskfile.yaml`、架构策略和发布流程的控制权。

## 核心组件

| 组件 | 导入路径或位置 | 职责 |
| --- | --- | --- |
| 架构边界检查库 | [`github.com/zanelyn/go-foundation/architecture`](https://pkg.go.dev/github.com/zanelyn/go-foundation/architecture) | 校验模块与包登记、导入边界、跨平台编译依赖闭包以及公开 API 引用的类型来源。 |
| 格式化 CLI | `github.com/zanelyn/go-foundation/cmd/format` | 格式化 Go 文件与编辑器缓冲区；检查工作树和暂存区的 Go 格式、JSON/JSONC 语法、YAML 冲突标记以及文本编码与换行。 |
| 共享资产同步 CLI | `github.com/zanelyn/go-foundation/cmd/foundation` | 基于内嵌资产和 `engineering/foundation.lock` 初始化、核验并更新 11 个共享工程文件。 |
| Hook 安装器 | `github.com/zanelyn/go-foundation/cmd/hooks` | 安装可选的 `pre-commit` 钩子，在不修改暂存区和工作树的前提下检查已暂存改动。 |
| Composite Action | `zanelyn/go-foundation/ci@<commit-sha>` | 在 GitHub Actions 中安装固定版本 Task 3.55.0，以及与当前检出匹配的 Go 和 `golangci-lint` 版本。 |

## 快速接入

环境要求：Go 1.27.4 及以上、Git、[Task 3.55.0](https://github.com/go-task/task/releases/tag/v3.55.0) 与 [golangci-lint 2.15.0](https://github.com/golangci/golangci-lint/releases/tag/v2.15.0)。

在接入项目的 Git 根目录执行以下命令，并将 `example.org/project` 替换为项目模块路径：

```sh
export GOFLAGS=" " GOWORK=off
mkdir -p engineering
go -C engineering mod init example.org/project/engineering
go -C engineering get -tool \
  github.com/zanelyn/go-foundation/cmd/format@v0.1.4 \
  github.com/zanelyn/go-foundation/cmd/foundation@v0.1.4 \
  github.com/zanelyn/go-foundation/cmd/hooks@v0.1.4
go -C engineering tool foundation init -root ..
go -C engineering tool foundation check -root ..
```

`init` 会创建缺失文件，并将内容完全一致的现有普通文件纳入管理；如遇冲突文件会先报错并保留现场。完成后请审阅 `engineering/go.mod`、`engineering/go.sum` 与 `engineering/foundation.lock`。

在根目录 `Taskfile.yaml` 中引入共享任务：

```yaml
version: "3"

includes:
  foundation:
    taskfile: ./engineering/tasks.yaml
    flatten: true
```

运行共享检查：

```sh
task fmt:check
task check:foundation
```

暂存接入文件后，运行 `task check:staged`。如需自动检查，可运行 `task hooks:install`，或把 `task check:staged` 加入现有预提交钩子。

接入后生成的 `AGENTS.md` 会指向项目自有的 `docs/architecture.md` 和 `engineering/architecture/policy.go`，请由项目补充这两个文件并在工程命令中调用 `architecture.Check`。可参考[单模块策略示例](engineering/architecture/policy.go)和[双模块接入示例](acceptance/testdata/probe/main.go)。

在 GitHub Actions 中请固定引用 `zanelyn/go-foundation/ci@<commit-sha>`（使用所选发布标签对应的完整提交 SHA）。当检出目录位于工作区子路径时，传入 `directory` 输入参数。

## 升级

在接入项目的 Git 根目录指定目标版本并执行同步：

```sh
export GOFLAGS=" " GOWORK=off
version=v0.1.4
go -C engineering get "github.com/zanelyn/go-foundation@${version}"
go -C engineering tool foundation sync -root ..
task check:foundation
task fmt:check
```

`sync` 会将每个受管文件与 `engineering/foundation.lock` 中的旧 SHA-256 及目标版本内嵌字节做比对。若检测到本地修改冲突，请先另存本地改动，将冲突文件恢复为旧版本内容（或直接换成目标版本原件），再用同一版本重试。请将模块版本更新、受管文件变更和锁文件更新放在同一次评审中。

## 文档与开发

- [架构与发布验证](docs/architecture.md)
- [工程规范](AGENTS.md)
- [Go 包与文件边界](docs/development/structure.md)
- [格式化与验证说明](docs/development/verification.md)
- [Git 与发布规范](docs/development/git.md)
- [贡献指南](CONTRIBUTING.md)
- [变更日志](CHANGELOG.md)

本仓库的本地检查命令与协作流程见 [CONTRIBUTING.md](CONTRIBUTING.md)。

## 反馈与安全

- [报告缺陷](https://github.com/zanelyn/go-foundation/issues/new?template=bug_report.yml)
- [建议功能](https://github.com/zanelyn/go-foundation/issues/new?template=feature_request.yml)
- 上报安全漏洞：**请勿创建公开 Issue。** 请遵循[安全策略](SECURITY.md)通过 [GitHub Security Advisories](https://github.com/zanelyn/go-foundation/security/advisories/new) 私密上报。

## 许可证

Copyright 2026 zanelyn

采用 Apache License 2.0 许可协议。详见 [LICENSE](LICENSE)。
