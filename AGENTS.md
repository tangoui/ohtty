# ohtty repository instructions

- Keep `main.go` as the only Go file at the repository root. Tango builds and runs the app from this entry point.
- Put application code in `internal/{ui,core}/<module>`. Keep unit tests with their package and put end-to-end tests in `e2e/`, named by feature.
- Use `tango <903300326@qq.com>` as the commit author and omit commit-message trailers. Keep machine-specific paths out of public documentation.
- Use a temporary `HOME` and an isolated `--data-dir` when testing the desktop app. Leave the real `~/.claude`, `~/.codex`, and `~/.ssh` alone.
- Use `exec-clean` during hot upgrades as described in the README.
