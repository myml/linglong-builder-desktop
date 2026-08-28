# 模板目录

这里存放「Linglong 工程构建器」的**所有模板**。**一个模板 = 一个子目录**，
目录名即模板 id，目录里必须有一个 `linglong.yaml`，还可以放模板自带的其它文件
（源码骨架、CMakeLists.txt、图标、desktop 文件等）。

**选择模板时，本工具会把整个模板目录递归复制进「当前项目目录」**
（新建项目时用户先输入项目名，生成 `<项目根目录>/<项目名>/`，模板文件就复制到这里），
模板自带的文件会一并带过去。

本目录由 Go 后端用 `//go:embed templates` 嵌入二进制，桌面版离线可用。
**新增模板后需要重新 `wails build`（或 `wails dev` 重启）** 才会被收录。

## 目录结构

```
templates/
├── empty/
│   └── linglong.yaml
└── <新模板id>/
    ├── linglong.yaml
    └── …（模板自带的其他文件，可选）
```

## 如何新增一个模板

1. 复制 `empty/` 整个目录为 `<新模板id>/`（目录名即模板 id）。
2. 修改 `<新模板id>/linglong.yaml` 里的 `builder_ui` 与各字段（见下）。
3. 往目录里放入模板自带的文件（可选）。
4. 重新 `wails build` / 重启 `wails dev`，模板即出现在步骤 1。

## builder_ui 字段（可选）

`builder_ui` 是本工具专用扩展字段，只用于 UI 展示与桌面端配置，**ll-builder
构建/导出时不参与**。目前支持：

| 字段 | 说明 |
| --- | --- |
| `name` | 模板名（UI 卡片标题），缺省用目录名 |
| `description` | 模板介绍（UI 卡片副标题） |
| `order` | 排序权重，越小越靠前（缺省 100） |
| `env_vars` | 启动环境变量（可多行，每行 `KEY=VALUE`），对应表单「环境变量」 |
| `pre_exec` | 启动前的预执行命令（可多行），对应表单「前置命令」 |
| `script.build` | 表单「构建」脚本原文 |
| `script.install` | 表单「安装」脚本原文 |

## 表单字段 ↔ linglong.yaml 对应关系

| 表单（BuilderState） | linglong.yaml |
| --- | --- |
| `id` / `name` / `version` / `description` | `package.id` / `package.name` / `package.version` / `package.description` |
| `base` / `runtime` | 顶层 `base` / `runtime` |
| `sources[]` | 顶层 `sources[]`（`kind` 仅支持 git / local / archive / file） |
| `aptBuildDepends` / `aptDepends` | `buildext.apt.build_depends` / `buildext.apt.depends`（字符串数组） |
| `buildScript` | `builder_ui.script.build` |
| `installScript` | `builder_ui.script.install` |
| `envVars` | `builder_ui.env_vars`（顶层扩展字段，**不要**写进 `command`） |
| `preExec` | `builder_ui.pre_exec`（顶层扩展字段，**不要**写进 `command`） |
| `exec` | 顶层 `command`（数组，元素以空格拼成一条命令） |

**顶层 `build` 字段每次运行都动态生成**：由 `builder_ui.script.build` +
`builder_ui.script.install` 合并（中间加 `# ============ install ============` 分隔注释），
环境变量 / 前置命令非空时再追加 profile 安装段。模板里的顶层 `build` 只是参考，
选择模板后即被覆盖，无需手动维护。

**反向解析优先级**：存在 `builder_ui.script` 时直接读 `script.build` / `script.install`
（原文，无需拆分）；打开**没有 `builder_ui`（或没有 script）的项目**时，
把顶层 `build` 字段整体作为 `buildScript`，`installScript`、`env_vars`、`pre_exec` 默认为空。

## profile 文件（自动生成）

当**环境变量（`builder_ui.env_vars`）或前置命令（`builder_ui.pre_exec`）任一非空**时，
工具会自动：

1. 把两者合并成项目目录下的 `profile` 文件 —— **环境变量的内容在前，前置命令的内容在后**；
2. 在动态生成的 `build` 脚本末尾自动追加一段 `# ============ profile ============`
   安装段（与 install 段并列），内容固定只有两行：
   ```
   mkdir $PREFIX/etc
   cp profile $PREFIX/etc/
   ```

即构建时把 `profile` 拷进容器 `/etc/profile`，应用启动时被 source，
从而注入环境变量并执行前置命令。两者都为空时不生成 `profile` 段、也不写 `profile` 文件。

- 环境变量 / 前置命令在表单中变动时（或选择模板 / 打开项目填充后）会自动同步写 `profile` 文件；
- 构建 / 测试运行 / 导出前也会再同步一次，确保 `profile` 与当前配置一致；
- profile 段只存在于动态生成的顶层 `build`，不会写进 `builder_ui.script`，不会污染表单。

> `builder_ui` 是本工具写入生成 yaml 的顶层扩展字段（目前写 `script`、`env_vars`、
> `pre_exec`），ll-builder 解析时会忽略未知顶层键；反向打开项目时从它读回脚本、
> 环境变量与前置命令，保证表单往返无损。模板里的 `builder_ui` 还额外携带 `name` /
> `description` / `order` 等 UI 元信息（这些只用于模板卡片展示，不会写入生成的项目 yaml）。
