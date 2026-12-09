# 构建与开发

## 构建应用

使用 Go 1.27 和 **go.mod** 对应的 Tango CLI。在 macOS 上准备 Xcode Command Line Tools。

~~~sh
git clone https://github.com/tangoui/ohtty.git
cd ohtty
go install github.com/tangoui/tango/cmd/tan@v0.5.1
tan doctor
tan build
~~~

如果找不到 **tan**，把 **go env GOPATH** 对应目录下的 **bin** 加到 PATH。应用在 **build/**。打包时使用 **tan package**，通过 **tan package -h** 查看平台及安装包格式参数。

## 测试

~~~sh
go test ./...
~~~

macOS 的桌面集成测试有显式开关。运行前用临时 HOME 隔离 Claude、Codex 和 SSH 数据。测试在启动应用时会指定临时 **--data-dir**。

~~~sh
test_home=$(mktemp -d)
mod_cache=$(go env GOMODCACHE)
build_cache=$(go env GOCACHE)
env -u SSH_AUTH_SOCK HOME="$test_home" ZDOTDIR="$test_home" \
  GOMODCACHE="$mod_cache" GOCACHE="$build_cache" \
  CLAUDE_CONFIG_DIR="$test_home/.claude" CODEX_HOME="$test_home/.codex" \
  TANGO_E2E=1 TANGO_LAUNCH_BACKGROUND=1 go test ./e2e
~~~

仓库根目录只保留 **main.go** 作为 Go 入口。界面与桌面集成代码在 **internal/ui/**，无窗口依赖的逻辑在 **internal/core/**，单元测试和包放在一起，端到端用例在 **e2e/** 并按功能命名。提交前阅读仓库规则。[AGENTS.md](https://github.com/tangoui/ohtty/blob/main/AGENTS.md)

## 预览文档站

~~~sh
cd docs
pnpm install
pnpm build
pnpm preview
~~~

预览时访问终端输出的地址下的 **/ohtty/**，英文版在 **/ohtty/en/**。
