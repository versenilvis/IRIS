<div align="center">
  <!-- <img width="50%" alt="banner" src="https://github.com/user-attachments/assets/c5ec623b-8259-473f-b7c3-3d01a64deb5d" /> -->
  <!-- <img width="25%" alt="logo" src="https://github.com/user-attachments/assets/79d3913c-56b7-42cb-8b07-53e98f39322b" /> -->
  <img width="15%" alt="logo" src="https://github.com/user-attachments/assets/10b7ca98-872b-44a2-bdcd-265f18aa0564" />

  <!-- <h1>IRIS</h1> -->

[![macOS](https://img.shields.io/badge/macOS-FFFFFF?style=for-the-badge&logo=apple&logoColor=black)](https://www.apple.com/macos/)
[![Linux](https://img.shields.io/badge/Linux-131415?style=for-the-badge&logo=linux&logoColor=white)](https://www.kernel.org/)
<br>
<a href="https://trendshift.io/repositories/95378?utm_source=repository-badge&amp;utm_medium=badge&amp;utm_campaign=badge-repository-95378" target="_blank" rel="noopener noreferrer"><img src="https://trendshift.io/api/badge/repositories/95378" alt="versenilvis%2FIRIS | Trendshift" width="250" height="55"/></a>
  <!--[![GitHub Actions](https://img.shields.io/github/actions/workflow/status/versenilvis/IRIS/release.yml?branch=main&style=for-the-badge&logo=github&logoColor=white&label=Actions)](https://github.com/versenilvis/IRIS/actions/workflows/release.yml)-->

[![Status](https://img.shields.io/badge/status-beta-yellow?style=for-the-badge&logo=github&logoColor=white)](<>)
[![License: 0BSD](https://img.shields.io/badge/License-0BSD-blue?style=for-the-badge&logo=github&logoColor=white)](../LICENSE)
[![Documentation](https://img.shields.io/badge/docs-available-brightgreen?style=for-the-badge&logo=github&logoColor=white)](#安装)
[![PRs Welcome](https://img.shields.io/badge/PRs-welcome-brightgreen?style=for-the-badge&logo=github&logoColor=white)](./CONTRIBUTING.md)

<a href="#为什么选择-iris-而不是-fig">对比</a> · <a href="#安装">安装</a> · <a href="#默认快捷键">快捷键</a> · <a href="#配置指南">配置</a> · <a href="#问题反馈与-bug-报告">问题反馈</a> · <a href="../README.md">English</a>
  <p>IRIS (Intelligent Real-time Input Suggestion) - 像代码编辑器 IntelliSense 一样工作的终端 Shell 自动补全工具</p>

</div>
<div align="center">
  <!-- <img width="800" height="450" alt="output" src="https://github.com/user-attachments/assets/fd586c5b-89b6-4f6a-af9c-29248db5edc3" />-->
  <!-- <img width="1280" height="720" alt="output" src="https://github.com/user-attachments/assets/a1003bda-7722-4185-9514-f1bf83fbb504" /> -->
  <img width="100%" alt="Ghostty terminal showcase" src="https://github.com/user-attachments/assets/dc2434c2-4f59-4432-b77f-78e65c4d412e" />
  👻 <i>Ghostty 终端</i>
</div>

<br>

**IRIS 基于 TTY 构建，因此随处可用，只需要一个终端即可！**

无论是在本地机器、远程服务器，还是任何可以通过 SSH 连接的环境中，都可以直接运行 IRIS。每个补全菜单都会直接内联渲染在真实的终端会话中，而不是由外部应用模拟出来的浮窗，因此不会破坏全屏 TUI 程序或终端排版。它会自动索引你的别名 (alias) 和 Shell 历史记录，实时推荐贴合你日常工作流的命令。修改配置后无需重启 Shell 即可即时生效。仅需单个本地原生 Go 二进制文件，没有 GUI、没有 Electron、不绑定 macOS 独占封装、无需账号、零遥测数据。(如果你用过 Fig：这就是纯粹基于 TTY 重建的开源替代品)

<!--
  [![Status](https://img.shields.io/badge/status-beta-yellow?style=for-the-badge&logo=github&logoColor=white)]()
  [![Documentation](https://img.shields.io/badge/docs-available-brightgreen?style=for-the-badge&logo=github&logoColor=white)](./docs)
  [![PRs Welcome](https://img.shields.io/badge/PRs-welcome-brightgreen?style=for-the-badge&logo=github&logoColor=white)](./.github/CONTRIBUTING.md)
-->

## AI 智能建议

<div align="center">
  <img width="100%" alt="output" src="https://github.com/user-attachments/assets/ab80fe75-b5dd-4acd-84bb-45bca17ee3b7" />
  <i>IRIS 支持像代码编辑器一样的 AI 命令建议 (支持 API Key / 本地模型)</i>
</div>

## 为什么选择 IRIS 而不是 Fig

> [!IMPORTANT]
> **[Fig](https://app.fig.io/) 已于 2024 年 9 月正式停止服务，并迁移至 Amazon Q Developer (需要云端登录认证且包含大量闭源臃肿组件)。**\
> **IRIS 是一个轻量、开源、零遥测的替代方案，纯原生 Go 与 TTY 打造，无需账号、无需桌面 GUI 应用，也无需常驻后台守护进程。**

### 特性对比

| 特性               | IRIS               | Fig             |
| :----------------- | :----------------- | :-------------- |
| **支持平台**       | Linux, macOS       | 仅限 macOS      |
| **底层引擎**       | 原生 Go (TTY)      | Electron        |
| **启动开销**       | 几乎零开销         | 较低开销        |
| **界面形态**       | 终端内联浮层       | GUI 弹出窗口    |
| **远程 SSH**       | 原生 TTY，随处可用 | 依赖 macOS GUI  |
| **Tmux**           | ✓                  | 支持有限        |
| **Linux 虚拟终端** | ✓                  | -               |
| **内存占用**       | 轻量               | Electron 运行时 |

## 为什么不直接用 Shell 自动补全插件？

Shell 插件很好用，但也有取舍。而且并不是所有环境都会装 Zsh 或 Fish，尤其是在 SSH 远程服务器上。

| 特性               | IRIS                    | Shell 插件            |
| :----------------- | :---------------------- | :-------------------- |
| **安装方式**       | 单个二进制文件          | 需要插件管理器        |
| **Shell 支持**     | 支持主流 Shell          | 通常绑定特定 Shell    |
| **启动速度**       | 不增加 Shell 初始化耗时 | 会拖慢 Shell 启动速度 |
| **SSH 场景**       | 一份配置通用            | 需要按 Shell 分别配置 |
| **Tmux**           | ✓                       | 取决于具体 Shell      |
| **Linux 虚拟终端** | ✓                       | 取决于具体 Shell      |

## 安装

#### 环境要求

- 操作系统：Linux 或 macOS
- 支持 ANSI 颜色的终端模拟器
- Go 1.24 或更高版本 (仅从源码编译时需要)

> [!WARNING]
> 目前暂不支持 Windows

#### 方式一：包管理器

<details>
<summary><b>Arch Linux (AUR)</b></summary>
<br>

IRIS 已上架 Arch User Repository，可以使用你喜欢的 AUR helper 安装：

```bash
yay -S iris-autocomplete
```

或者：

```bash
paru -S iris-autocomplete
```

</details>

<details>
<summary><b>macOS / Linux (Homebrew)</b></summary>
<br>

通过 Homebrew tap 安装 IRIS：

```bash
brew install versenilvis/iris/iris
```

</details>

<details>
<summary><b>Nix Flakes</b></summary>
<br>

如果你使用 Nix Flakes，可以直接引入本仓库，无需手动编译。

1. 在 `flake.nix` 的 inputs 中添加：

    ```nix
    iris.url = "github:versenilvis/iris/main";
    ```

2. 然后选择以下任一方式将 IRIS 添加到系统中：

    **方式 A：临时试用 (不安装)**

    ```bash
    nix run github:versenilvis/iris
    ```

    **方式 B：安装到当前用户环境**

    ```bash
    nix profile add github:versenilvis/iris
    ```

    **方式 C：通过 Home Manager**\
    _(请确保已通过 `extraSpecialArgs` 将 `inputs` 传入模块)_

    ```nix
    home.packages = [ inputs.iris.packages.${pkgs.system}.default ];
    ```

    **方式 D：不使用 Home Manager (NixOS 系统级配置)**\
    _(请确保已通过 `specialArgs` 将 `inputs` 传入模块)_

    ```nix
    environment.systemPackages = [ inputs.iris.packages.${pkgs.system}.default ];
    ```

</details>

<details>
<summary><b>Debian / Ubuntu (.deb)</b></summary>
<br>

```bash
curl -sLO https://github.com/versenilvis/iris/releases/latest/download/iris_linux_amd64.deb
sudo dpkg -i iris_linux_amd64.deb
rm iris_linux_amd64.deb
```

_(ARM64 架构请将 `amd64` 替换为 `arm64`)_
</details>

<details>
<summary><b>Fedora / RHEL (.rpm)</b></summary>
<br>

```bash
curl -sLO https://github.com/versenilvis/iris/releases/latest/download/iris_linux_amd64.rpm
sudo rpm -i iris_linux_amd64.rpm
rm iris_linux_amd64.rpm
```

_(ARM64 架构请将 `amd64` 替换为 `arm64`)_
</details>

<details>
<summary><b>Aqua</b></summary>
<br>

如果你使用 [aqua](https://aquaproj.github.io/)，可以将 IRIS 添加到 `aqua.yaml`：

```yaml
packages:
    - name: versenilvis/iris
```

然后运行 `aqua i`。
</details>

<details>
<summary><b>asdf</b></summary>
<br>

如果你使用 [asdf](https://asdf-vm.com/)，可以通过插件安装 IRIS：

```bash
asdf plugin add iris https://github.com/versenilvis/asdf-iris.git
asdf install iris latest
asdf set -u iris latest
asdf current iris
```

</details>

#### 方式二：安装脚本 (推荐)

```bash
curl -sSL https://raw.githubusercontent.com/versenilvis/iris/main/scripts/install.sh | sh
```

#### 方式三：Go install

```bash
go install github.com/versenilvis/iris/cmd/iris@latest
```

#### 方式四：从源码编译 (面向开发者)

```bash
git clone https://github.com/versenilvis/iris.git
cd iris
just reload
```

## 更新

```bash
iris update
```

检查并安装最新版本。如果想先查看更新内容：

```bash
iris changelog       # 最新版本更新日志
iris changelog -n 3  # 最近 3 个版本的更新日志
```

IRIS 也支持自动检查并安装更新，详情参见下方[配置指南](#配置指南)中的 `updater.auto-update`。

## 卸载

如需彻底卸载 IRIS、移除所有配置文件并清理 Shell 集成代码，只需运行：

```bash
iris uninstall
```

## Shell 配置

> [!WARNING]
> **IRIS 可能会与其他 Shell 自动建议插件或第三方补全工具产生视觉冲突或快捷键重叠。为避免此问题，请先停用它们 (例如 zsh-autosuggestions、zsh-autocomplete、atuin、flyline 等)。**

> [!NOTE]
> **使用安装脚本时已自动写入以下配置；如果你的 Shell 配置文件中缺少该内容，请手动添加。**

为了让 IRIS 在每次打开新 Shell 会话时自动启动，请将初始化命令添加到你的 Shell 配置文件中：

**Zsh (`~/.zshrc`)：**

```zsh
eval "$(iris init zsh)"
```

**Bash (`~/.bashrc`)：**

```bash
eval "$(iris init bash)"
```

**Fish (`~/.config/fish/config.fish`)：**

```fish
eval (iris init fish | string collect)
```

## 配置指南

IRIS 使用简洁的 TOML 配置文件，默认路径为 `~/.config/iris/config.toml`。

### 创建与查看配置

```bash
iris config init
iris config show
```

### 自定义配置目录

`config.toml` 和 `theme.toml` 默认从 `$XDG_CONFIG_HOME/iris` 读取，若未设置则回退至 `~/.config/iris`。你可以通过 `--config-dir` 参数或 `IRIS_CONFIG_DIR` 环境变量指定其他目录：

```bash
iris --config-dir ~/iris-profiles/work
IRIS_CONFIG_DIR=~/iris-profiles/work iris
```

命令行参数优先级高于环境变量，两者均高于 `XDG_CONFIG_HOME`。`iris config init`、`iris theme init` 和 `iris setup` 都会将文件写入指定的目录。

> [!IMPORTANT]
> 若要对整个会话生效，请使用环境变量。Shell 启动脚本通常通过不带参数的 `exec iris` 启动 IRIS，会丢失之前命令行传入的参数，而环境变量会一直保留。NixOS 等声明式配置也应当使用环境变量。

指定的目录必须预先存在，因为指向不存在路径的情况通常属于拼写错误。目录内的配置文件是可选的：空目录配合 `iris config init` 即可快速初始化一套新配置。

状态与历史记录目录 (`~/.local/share/iris`) **不会**受到影响，因此多套配置之间会共享记忆的模式与 Frecency 排序权重。

### `config.toml` 示例

```toml
[core]
version = 1                    # 配置格式版本
shell = ""                     # "zsh"、"bash"、"fish"，留空则自动检测
shell-login = false            # 以 login shell 启动 (等价于: iris --shell-login)
mode = "last"                  # "last"、"spec" 或 "history"
debug = false                  # 输出详细日志到 iris.log (等价于: iris -d)
expand-alias = true            # 在输入空格和补全建议中展开别名
auto-execute = false           # 选中建议后立即执行，而非仅插入命令行
auto-close = false             # 自动闭合括号和引号 (会与 Shell 自动配对插件冲突)
atuin-history = 0              # 0 = Shell 历史, 1 = atuin, 2 = 两者都用
atuin-db-path = ""             # atuin history.db 路径，留空使用默认路径
cobra-probe-enabled = true     # 对 cobra 命令二进制文件回退探测补全
spec-in-history = true         # 在 history 模式下是否包含 spec 补全建议
navigate-closed = "history"    # 菜单关闭时："history" 浏览 iris 历史，"shell" 交还按键给 Shell (如 atuin)

[ui]
style = "modern"       # "modern" 或 "classic"
ghost-text = 1         # 0 = 关闭, 1 = 菜单 + 幽灵文本, 2 = 仅幽灵文本
hidden-files = false   # 在建议中包含以点开头的隐藏文件
max-suggestions = 100  # 展示前参与排序的最大建议数量
max-height = 6         # 菜单最多显示的行数
max-width = 0          # 菜单宽度：列数 (80) 或百分比 ("80%")，0 = 默认
nerd-fonts = true      # 使用 Nerd Font 图标

[keybindings]
toggle-mode = "ctrl+r"     # 切换 spec / history 模式
toggle-menu = "shift+tab"  # 显示或隐藏补全菜单
select = "tab"             # 采纳当前选中的建议
navigate-up = "up"         # 向上选择，或输入为空时打开历史记录
navigate-down = "down"     # 向下选择，或输入为空时打开历史记录
navigate-right = "right"   # 采纳幽灵文本
ai-toggle = ""             # 按需触发 AI 建议或修复 (例如 "ctrl+x"，默认禁用；设置后将关闭输入时自动请求 AI)

[git]
filter-active-branch = true  # 从建议中排除当前所在分支
deduplicate-branches = true  # 合并同名的本地与远程分支

[updater]
check-on-startup = true  # 启动时检查更新
channel = "stable"       # "stable" 或 "nightly"
check-interval = "24h"   # 两次检查更新的最小间隔
auto-update = 0          # 0 = 关闭, 1 = 自动安装, 2 = 安装前确认

[zoxide]
extend-cd = false  # 使用 zoxide 数据库补全 `cd`，而不仅限于当前目录

[ai]
enabled = false
provider = "groq"  # "groq" 或 "ollama"
debounce_ms = 400  # 触发 AI 查询前的防抖等待时间 (毫秒)

# 推荐使用免费额度订阅，已足够日常使用
[ai.providers.groq]
endpoint = "https://api.groq.com/openai/v1/chat/completions"
api_key_env = "GROQ_API_KEY"       # 或直接设置 api_key
model = "llama-3.3-70b-versatile"
timeout_ms = 3000                  # 超时时间 (毫秒)

[ai.providers.ollama]
endpoint = "http://localhost:11434/v1/chat/completions"
model = "qwen2.5-coder"
timeout_ms = 5000  # 超时时间 (毫秒)
```

> [!NOTE]
> 建议使用 `api_key_env` 而不是将 `api_key` 明文硬编码在配置文件中，避免敏感凭证泄露。

> [!NOTE]
> `ghost-text` 早期是布尔值。现有配置文件依然兼容：`true` 会按 `1` 读取，`false` 会按 `0` 读取，升级时无需改动。

> [!NOTE]
> `auto-close` 会与 Shell 侧的自动配对插件 (如 `zsh-autopair` 或 fish autopair) 冲突，请勿同时开启。

## 默认快捷键

| 快捷键                            | 操作            | 说明                                                                            |
| :-------------------------------- | :-------------- | :------------------------------------------------------------------------------ |
| <kbd>Shift</kbd> + <kbd>Tab</kbd> | 切换菜单        | 显示或隐藏补全菜单。                                                            |
| <kbd>Esc</kbd>                    | 隐藏菜单        | 暂时隐藏菜单，直到下次按键。                                                    |
| <kbd>Tab</kbd>                    | 采纳建议        | 将当前选中的建议插入命令行。                                                    |
| <kbd>Enter</kbd>                  | 执行命令        | 关闭菜单并将当前命令发送给 Shell 执行。                                         |
| <kbd>↑</kbd>                      | 向上移动 / 历史 | 向上移动选中项，或在输入为空时打开命令历史。                                    |
| <kbd>↓</kbd>                      | 向下移动 / 历史 | 向下移动选中项，或在输入为空时打开命令历史。                                    |
| <kbd>→</kbd>                      | 采纳幽灵文本    | 当菜单打开时，采纳右侧淡显的幽灵文本建议。                                      |
| <kbd>←</kbd> / <kbd>→</kbd>       | 移动光标        | 在输入缓冲区内左右移动光标 (输入为空时禁用)。                                   |
| <kbd>Ctrl</kbd> + <kbd>R</kbd>    | 切换模式        | 在 `spec` 模式和 `history` 模式之间切换。                                       |
| _(可配置)_                        | 触发 AI 建议    | 为当前或上一条命令请求或切换 AI 建议/修复 (`keybindings.ai-toggle`，默认禁用)。 |
| <kbd>Ctrl</kbd> + <kbd>A</kbd>    | 行首            | 将光标移动到命令行开头。                                                        |
| <kbd>Ctrl</kbd> + <kbd>E</kbd>    | 行尾            | 将光标移动到命令行末尾。                                                        |
| <kbd>Ctrl</kbd> + <kbd>L</kbd>    | 清屏            | 清空终端屏幕，同时保留当前输入并重绘菜单。                                      |
| <kbd>Ctrl</kbd> + <kbd>U</kbd>    | 清空命令        | 删除整条当前命令并关闭菜单。                                                    |
| <kbd>Ctrl</kbd> + <kbd>C</kbd>    | 取消命令        | 发送 `SIGINT`，清空输入缓冲区并关闭菜单。                                       |
| <kbd>Ctrl</kbd> + <kbd>W</kbd>    | 删除单词        | 删除光标前的一个单词。                                                          |

> [!WARNING]
> 触发 `ai-fix` 时，失败的命令及其退出码、当前工作目录、Git 状态以及最多最近 3 条命令会被发送到配置的 AI 接口。请注意命令参数中可能包含敏感数据或密钥。

> [!NOTE]
> <kbd>Ctrl</kbd> + <kbd>A</kbd>、<kbd>Ctrl</kbd> + <kbd>E</kbd>、<kbd>Ctrl</kbd> + <kbd>W</kbd>、<kbd>Ctrl</kbd> + <kbd>U</kbd>、<kbd>Ctrl</kbd> + <kbd>L</kbd> 和 <kbd>Ctrl</kbd> + <kbd>C</kbd> 默认属于 Shell 快捷键。IRIS 会在 raw 模式下直接接管它们，以确保光标位置和菜单状态保持同步。

## 主题

<div align="center">
  <img width="100%" alt="Kitty terminal showcase" src="https://github.com/user-attachments/assets/d45cf36e-6d7d-437a-9af9-28cd994bf55f" />
  😺 <i>Kitty 终端</i>
</div>

> [!TIP]
> **所有可用主题模板都保存在 [`themes/`](../themes) 目录中。**\
> **欢迎创建自己的主题，或向该目录提交新的配色方案。**

IRIS 的主题 TOML 配置文件位于 `~/.config/iris/theme.toml`。

### 创建主题配置

```bash
iris theme init
```

`theme.toml` 与 `config.toml` 位于同一目录，因此 `--config-dir` 和 `IRIS_CONFIG_DIR` 也会同时改变它的读取路径。

### 默认主题

如果 `theme.toml` 不存在、为空或缺少某些配置项，IRIS 会自动回退到默认主题：

```toml
border = "#a277ff"
accent = "#61ffca"
muted = "#6d6a7f"
text = "#edecee"
text_sel = "#ffffff"
key = "#a277ff"
match = "#61ffca"
desc = "#9692a8"
desc_sel = "#edecee"
sel_bg = "#3d375e"
sel_text = "#110f18"
scroll_info = "#a277ff"
ghost_text = "#4B4A4C"
sys = "#1e1d28"
sys_sel = "#a277ff"
hist = "#1a2d36"
hist_sel = "#61ffca"
alias = "#2a2342"
alias_sel = "#a277ff"
```

> [!NOTE]
> IRIS 还内置了 2 种基础样式

<table>
  <tr>
    <td align="center"><b>Modern 样式</b></td>
    <td align="center"><b>Classic 样式</b></td>
  </tr>
  <tr>
    <td><img width="100%" alt="spec" src="https://github.com/user-attachments/assets/cb92cc64-a08d-43ad-a412-22ab479e53aa" /></td>
    <td><img width="100%" alt="spec" src="https://github.com/user-attachments/assets/6e68b330-39d9-4750-ac95-e94514ba4e7b" /></td>
  </tr>
  <tr>
    <td><img width="100%" alt="history" src="https://github.com/user-attachments/assets/fd1a272a-19fe-472a-83d6-eec790813403" /></td>
    <td><img width="100%" alt="history" src="https://github.com/user-attachments/assets/a1983d05-b771-4277-91cf-96009875979b" /></td>
  </tr>
</table>

## 自定义补全规范 (Specs)

新增两个 CLI 命令，支持用户自定义 Shell 补全规范：

- `iris spec init [name]`：在用户的 specs 目录生成一个可直接编辑的 `.jsonc` 模板文件
- `iris spec path`：打印 (并在需要时创建) specs 目录路径，方便直接打开

IRIS 启动时会自动扫描并加载这些规范文件，与内置 specs 合并，无需额外配置即可生效。

### 命令示例

```sh
# 为 "mycli" 创建一个新的补全规范
iris spec init mycli
# → initialized spec file at ~/.config/iris/specs/mycli.jsonc

# 打开 specs 目录
cd $(iris spec path)
```

### 规范格式示例 (JSONC)

```jsonc
{
    // $schema 可在 VS Code / Zed 中启用自动补全与校验
    "$schema": "https://raw.githubusercontent.com/versenilvis/iris/main/spec/schema.json",

    // 命令名必须与 PATH 中的可执行文件名一致
    "name": "mycli",

    // 可选：同一命令的简短别名 (例如 "mc" → "mycli")
    "aliases": ["mc"],

    "description": "Demo custom completion spec",

    // 所有子命令共享的顶层选项
    "options": [
        {
            "name": "--verbose",
            "aliases": ["-v"],
            "description": "Enable verbose output",
        },
        {
            "name": "--config",
            "aliases": ["-c"],
            "description": "Path to config file",
        },
    ],

    "subcommands": [
        {
            "name": "run",
            "description": "Run a script or entry file",
            // generator：按扩展名数组建议文件，或使用 "file" / "dir" 关键字
            "generator": [".go", ".js", ".ts", ".py"],
        },
        {
            "name": "service",
            "description": "Manage background services",
            // 支持任意深度的嵌套子命令
            "subcommands": [
                {
                    "name": "start",
                    "description": "Start the service daemon",
                    "options": [
                        {
                            "name": "--daemon",
                            "aliases": ["-d"],
                            "description": "Run in background",
                        },
                    ],
                },
                { "name": "stop", "description": "Stop the running service" },
                { "name": "restart", "description": "Restart the service" },
            ],
        },
        {
            "name": "deploy",
            "description": "Deploy to an environment",
            "options": [
                {
                    "name": "--dry-run",
                    "description": "Simulate without making changes",
                },
                {
                    "name": "--env",
                    "aliases": ["-e"],
                    "description": "Target environment",
                },
            ],
        },
    ],
}
```

> [!NOTE]
>
> - `$schema` 可在 VS Code、Zed 及任意支持 LSP 的编辑器中直接提供自动补全和实时校验，无需安装插件
> - 完整支持 JSONC：解析前会自动移除 `//` 单行注释、`/* */` 块注释和末尾多余逗号
> - 支持单文件定义多个命令，可使用数组 `[{...}, {...}]` 或 `{"specs": [...]}` 包装；每个文件相互独立，可以按需拆分：
>
> ```
> specs/
>  ab.jsonc   ← 定义命令 "a" 和 "b"
>  c.jsonc    ← 仅定义命令 "c"
> ```
>
> 三个命令都会被正常注册并生效！

## 问题反馈与 Bug 报告

> [!NOTE]
> 提交 Bug 报告时，请附上：
>
> - 详细的问题描述与复现步骤
> - 在调试模式下运行捕获到的相关日志文件

以调试模式启动 IRIS：

```bash
iris -d
```

或在 `config.toml` 中设置：

```toml
debug=true
```

> [!IMPORTANT]
> **由于 IRIS 会记录你输入的所有内容，请仅在需要报告 Bug 时开启调试模式。**

如果 IRIS 发生崩溃，它会自动保存崩溃日志并在终端显示路径 (`~/.iris/crash.log`)。你也可以运行以下命令查找最新的崩溃日志路径：

```bash
iris crash-log
```

提交崩溃报告时请一并附上该文件。

## 开发者文档

有关系统架构概览、引擎设计及贡献指南，请参阅[开发者文档](../docs/dev/README.md)。

## 开源协议

本项目基于 [0BSD 协议](../LICENSE) 开源，没有任何附加限制，你可以自由地将其用于任何用途。

如果你 fork 了本项目并希望发布新版本或做其他衍生作品，若方便的话欢迎注明出处或联合署名 :) (当然这并非强制要求)。

谢谢！

## 联系与反馈

非常欢迎你的任何意见和建议！

可以通过以下方式联系我：

- [Email](mailto:versedev.store@proton.me)
- [Twitter](https://twitter.com/versenilvis)
- [GitHub issues](https://github.com/versenilvis/iris/issues/new)
