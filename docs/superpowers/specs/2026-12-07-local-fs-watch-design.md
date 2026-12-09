# 本地文件监听设计（Git 页、文件页自动更新）

日期：2026-12-07　状态：待用户审批（已经过一轮实现者视角审查）

## 1. 为什么要做

用户经常让 Agent 或其他编辑器在 ohtty 之外改代码，然后回到 ohtty 的 Git 页、文件页查看。现在这两页跟不上磁盘：

- **Git 页**：变更列表只在几种时候自动刷新——ohtty 里的 Git 写操作、Agent 钩子（一轮结束）、ohtty 终端里命令结束（`gitChangedLocked` / `refreshGitWrite` 递增 `gitVersions`，经 `GitUpdates` 推给窗口）。在别的编辑器、IDE、其他终端改文件或提交，列表不动，只能点顶栏的刷新按钮。
- **文件页·打开的文件**：活动标签每 1.2 秒轮询一次（`workspaceWatchInterval`，`checkFileTab` → `openDocument`），后台标签切换过来时检查。能用，但最多晚 1.2 秒，且一直在轮询。
- **文件页·文件树**：完全不会自动刷新，新增、删除的文件只有点刷新才出现或消失。

用户原话：「git 变更要帮我加个刷新功能，或者自动监听文件更新，文件那里也是一样，打开的文件如果从别的地方更新了，她也要更新，未打开的文件列表如果新增了或者删除了也要自动更新」。

## 2. 目标、非目标、反目标

**目标**
- 本机仓库：磁盘上的改动（包括 `.git` 里的提交、切分支、暂存）在约 0.5 秒内反映到 Git 变更列表。
- 文件页：已加载（展开）的目录里新增、删除、改名的文件自动出现或消失；打开的文件被外部修改后自动更新（有未保存修改时沿用现有冲突提示）。
- macOS、Windows、Linux 都能用。

**非目标**
- SSH 远程标签（用户明确：远程暂不考虑）。远程标签保持现状。
- 不改变 Git 页刷新按钮、冲突提示等现有交互。
- 不做「哪些行变了」的增量 diff，只触发已有的刷新路径。

**反目标（做了反而失败）**
- 没人看时还在耗 CPU、电量或文件句柄。
- 构建、`npm install` 等大批量写文件时，界面被刷新风暴拖慢，或疯狂跑 `git status`。
- 大仓库里因为监听把文件句柄或 inotify 额度耗光，影响其他程序。

## 3. 约束

- Go 1.27；macOS 构建有 cgo，但现有平台代码一律用 purego（`file_app_darwin.go`），保持同样风格；Windows、Linux 构建是 `CGO_ENABLED=0`。
- 依赖里已有 `golang.org/x/sys`、`github.com/ebitengine/purego`。不引入新依赖为佳（fsnotify 在 macOS 用 kqueue，每个文件一个句柄，不适合递归监听大仓库）。
- 本机标签的窗口进程与守护进程在同一台机器上，窗口能直接访问 Git 根目录和文件根目录的绝对路径（`g.root.Path`、`f.root.Path`）。
- 仓库提交规则：作者 `tango <903300326@qq.com>`，无尾注；不跑会弹窗口的桌面测试。

## 4. 方案

考虑过三种：

| 方案 | 做法 | 取舍 |
| --- | --- | --- |
| A 系统原生监听 | macOS FSEvents、Windows ReadDirectoryChangesW（都能整树递归）、Linux inotify（逐目录登记）；合并 0.3 秒内的改动后触发刷新 | 近实时、空闲零开销；三套平台代码，Linux 有额度上限，需要过滤噪声目录 |
| B 定时轮询 | 页面可见时每 2 秒 `git status`、重列展开目录 | 最简单；延迟 2 秒，大仓库持续耗 CPU |
| **C 以 A 为主，B 兜底（已选）** | 平时原生监听；某个根目录监听失败（如 inotify 超额）时，仅在页面可见时退回轮询；窗口重新获得焦点时补刷一次 | 兼得实时和可靠，代价是 A 的平台代码加一点兜底逻辑 |

用户选择了 C（推荐方案）。

## 5. 已定的做法

### 5.1 监听放在窗口进程
监听器在窗口进程里，只服务本窗口当前可见的本机 Git 页和文件页：

- 不改 IPC 协议、不加能力位，旧守护进程也能用。
- 窗口关闭即停止，符合「没人看就不耗资源」。
- 刷新仍然走已有路径：Git 用 `refreshGit(false)`（以及 `refreshGitTabs`/`queueFileGitRefresh`），目录用 `requestFileDirectory(dir, true)`，打开的文件用 `checkFileTab`。

### 5.2 新包 `internal/core/fswatch`
平台无关接口，大致：

```go
// Watch 递归监听 root，变化经合并后以「变化过的目录（相对 root、斜杠分隔）」批量回调。
// 失败或中途失效时回调 err，调用方据此退回轮询。
func Watch(root string, opts Options, onChange func(Batch)) (Stopper, error)

type Batch struct {
    Dirs     []string // 内容有变化的目录（新增/删除/改名/修改都归到所在目录），"." 为根
    Files    []string // 有变化的文件路径（用于判断打开的文件是否受影响）
    Overflow bool     // 事件太多被丢弃或系统报告溢出：调用方当作「全部可能变了」
    Err      error    // 监听失效
}
```

- **macOS**：purego 调 CoreServices `FSEventStreamCreate`（`kFSEventStreamCreateFlagFileEvents | NoDefer | WatchRoot`），`FSEventStreamSetDispatchQueue` 用自建串行队列，回调用 `purego.NewCallback`。`MustScanSubDirs`/`UserDropped`/`KernelDropped` 标志映射为 `Overflow`；`RootChanged` 映射为 `Err`。
- **Windows**：`x/sys/windows` 的 `ReadDirectoryChangesW`，`bWatchSubtree=TRUE`，重叠 I/O + 单 goroutine；缓冲区溢出（返回 0 字节）映射为 `Overflow`。
- **Linux**：`x/sys/unix` inotify，启动时遍历目录逐个 `inotify_add_watch`，新建目录时补登记；`IN_Q_OVERFLOW` → `Overflow`；`ENOSPC`（额度不够）或单个根超过上限（建议 8192 个目录）→ 返回错误，调用方退回轮询。
- **合并**：同一根目录 300 ms 内的事件合并成一个 Batch（尾沿触发），单批最多保留约 512 个目录、2048 个文件，超出即 `Overflow`。
- **噪声过滤**（只影响「是否值得触发」，不影响 Linux 是否登记子目录——Linux 对这些目录不登记以省额度）：`.git/objects/`、`.git/logs/`、`*.lock` 临时文件、`node_modules/`、`.DS_Store`。`.git` 下其余变化（`HEAD`、`index`、`refs/`、`packed-refs`、`MERGE_HEAD` 等）要保留，并在 Batch 里能识别出来（Git 页需要它们，文件页不需要）。

### 5.3 窗口里的监听管理
新增一个小管理器（如 `internal/ui/window/fs_watch.go`），每帧（或页面/根目录变化时）根据当前状态计算「需要监听的根目录集合」：

- Git 页可见且是本机标签：Git 工作树根；若 `.git` 是文件（链接工作树），还要监听它指向的 gitdir（以及 commondir 里的 `HEAD`、`refs`，builder 可按需取舍，至少要能发现在别处提交和切分支）。
- 文件页可见且是本机标签：文件根目录（`f.root.Path`）。
- 根目录一律用守护进程回复里的 `Root.Path`（Git 用 `gitStatus` 回复的 `g.root`，文件用 `listDir` 回复的 `f.root`）；回复前、`Repository == false` 时不监听 Git；根目录变化（跟随终端 `cd`、固定根目录等）时停旧开新。链接工作树的 gitdir 由窗口读 `.git` 文件自行解析（我的决定）。
- 同一路径只监听一次，引用计数；文件根在 Git 根之内时允许两个嵌套监听（FSEvents/ReadDirectoryChangesW 开销很小；Linux 下同一目录的重复 inotify 登记由实现合并），不强求合并（我的决定）。不再需要时 0.5～1 秒后再停（避免切标签时反复启停）。
- 只监听当前可见的页面。其他 Git 标签、侧栏分支与改动数不实时更新，切到该标签或窗口重新获得焦点时刷新——与现状一致，不在本次范围（我的决定）。
- 远程标签（`isRemoteInspectionTab()` / `tab.HostID != ""`）一律不监听。

收到 Batch（经 `w.post` 回到 UI 线程）后：

- **Git**：只要 Batch 落在 Git 根或 gitdir 内就触发刷新，但**不能直接调 `refreshGit(false)`**——它会 `closeAllDiffs()`、重载历史和选中的提交，Agent 连续写文件时会让打开的 diff 每秒被重置。改为分级（我的决定）：
  - 只有工作区文件变化：只重取 `gitStatus`（新拆出一个只更新状态的轻量路径，保留当前选中项与打开的 diff）；当前打开的 diff 只有在它的文件出现在 Batch 里时才重新加载。
  - `.git` 下 `HEAD`、`refs/`、`packed-refs`、`index`、`MERGE_HEAD` 等变化：等同现在的刷新（状态 + 历史）。Batch 因此需要区分「工作区变化」和「Git 元数据变化」（如 `GitMeta bool`）。
  - 节流复用现有的 `gitRefresh.observe` 防抖（`gitRefreshDelay`，250 ms），不另起一套，避免与 `GitUpdates` 推送重复刷新；在其上加持续写入的退避：连续 5 次由监听触发的刷新后，间隔拉长到 3 秒，安静 2 秒后恢复（我的决定，防构建输出到 `dist/`、`target/` 时持续跑 `git status`）。刷新请求进行中时只标记「完成后再来一次」。
- **文件树**：Batch.Dirs 与 `f.directories` 里已加载的目录取交集，逐个 `requestFileDirectory(dir, true)`；`Overflow` 时刷新全部已加载目录。只看改动模式下改为触发 `queueFileGitRefresh()`。噪声过滤只用于 Git 触发判断；文件树里用户展开了的目录（哪怕是 `node_modules`）照样按 Batch 刷新。Linux 上没登记的噪声目录收不到事件，只靠焦点刷新兜底（我的决定，接受）。
- **打开的文件**：Batch.Files 命中任何已打开标签的路径（或 Overflow），对活动标签立刻 `checkFileTab`；后台标签打上「需要检查」，切过来时已有逻辑会读。
- 文件页的 Git 标记（`queueFileGitRefresh`）在有文件变化时也触发一次。

### 5.4 兜底轮询与焦点刷新
- 某根目录 `Watch` 返回错误或 Batch.Err：该根进入轮询模式——仅当对应页面可见且窗口有焦点时，每 3 秒按 5.3 的规则做一次「全部可能变了」的刷新；每 60 秒尝试重新建立监听。
- 窗口从失去焦点变为获得焦点时：对可见的本机 Git 页、文件页做一次「全部可能变了」的刷新（不论监听是否正常），弥补睡眠、休眠或监听漏报。
- 现有的活动文件 1.2 秒轮询保留不动（作为兜底；监听正常时可以由 builder 决定是否放宽到更长间隔，但不是必须）。

### 5.5 可观测与测试
- 监听失败只在调试日志里记录，不打扰用户；轮询模式下不弹提示。
- `internal/core/fswatch` 三平台各自有单元测试：在临时目录里新建/修改/删除/改名文件与目录、在子目录深处写文件、写 `.git/HEAD`，断言 Batch 内容；合并与上限逻辑用假时钟测。macOS 测试在本机跑；仓库没有测试 CI，Windows 原生与 Linux（WSL Ubuntu 24.04）都用 xtest 推到局域网 Windows 机上跑，三平台测试都通过才合入（我的决定）。
- 窗口层用 Driver 无窗口测试：注入假 watcher，验证 Batch → 刷新的路由（Git 刷新节流、只刷新已加载目录、Overflow 全刷、远程标签不监听、焦点恢复补刷）。
- 不跑会弹窗口的桌面 E2E；装到本机后由用户实际使用验证。

## 6. 留给实现者的
- 各平台 API 调用细节、缓冲区大小、合并窗口的精确数值（在上面范围内可调）。
- 链接工作树 gitdir 的具体监听范围。
- 文件根目录与 Git 根目录重合时是否共用一个监听（建议共用，回调里分别路由）。
- 活动文件轮询间隔是否放宽。
