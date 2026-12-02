# Build and development

## Build the app

Use Go 1.27 and the Tango CLI version in **go.mod**. On macOS, install the Xcode Command Line Tools.

~~~sh
git clone https://github.com/tangoui/ohtty.git
cd ohtty
go install github.com/tangoui/tango/cmd/tan@v0.4.1-0.20261201004012-570bf98593db
tan doctor
tan build
~~~

If your shell cannot find **tan**, add the **bin** directory under **go env GOPATH** to PATH. Find the app under **build/**. Use **tan package** to generate installers or archives and **tan package -h** to list supported platforms and formats.

## Run tests

~~~sh
go test ./...
~~~

Desktop integration tests on macOS use an explicit opt-in. Start with a temporary home to isolate Claude, Codex, and SSH data. The tests pass a temporary **--data-dir** when launching the app.

~~~sh
test_home=$(mktemp -d)
mod_cache=$(go env GOMODCACHE)
build_cache=$(go env GOCACHE)
env -u SSH_AUTH_SOCK HOME="$test_home" ZDOTDIR="$test_home" \
  GOMODCACHE="$mod_cache" GOCACHE="$build_cache" \
  CLAUDE_CONFIG_DIR="$test_home/.claude" CODEX_HOME="$test_home/.codex" \
  TANGO_E2E=1 TANGO_LAUNCH_BACKGROUND=1 go test ./e2e
~~~

Keep **main.go** as the Go entry point and the only Go file at the repository root. Place app code under **internal/**, unit tests alongside their packages, and end-to-end tests by feature in **e2e/**. Read the repository instructions before contributing. [AGENTS.md](https://github.com/tangoui/ohtty/blob/main/AGENTS.md)

## Preview the documentation

~~~sh
cd docs
pnpm install
pnpm build
pnpm preview
~~~

Use **/ohtty/** at the preview address printed in your terminal. The English site is at **/ohtty/en/**.
