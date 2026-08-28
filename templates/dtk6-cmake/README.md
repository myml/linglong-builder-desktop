# dtk6-hello

使用 DTK6（`Dtk6Widget`）+ Qt6 的最小 Hello World 示例。

## 依赖

- Qt6 基础开发包：`qt6-base-dev`
- DTK Core / Gui（DTK6）：`dtk6core-dev`、`dtkgui6-dev`（提供 `Dtk6Core` / `Dtk6Gui` 的 CMake 配置）
- **dtkwidget6 开发包**：系统通常只装运行时库（`libdtk6widget.so.6`），没有头文件和 CMake 配置，需要从本仓库源码构建安装（见下）

### 从源码构建安装 dtkwidget6

仓库顶层默认构建 DTK5（Qt5）；构建 DTK6 需关闭 `DTK5` 选项：

```bash
cd <dtkwidget 源码目录>
cmake -B build -DCMAKE_INSTALL_PREFIX=/usr -DDTK5=OFF
cmake --build build -j$(nproc)
sudo cmake --install build
```

安装后即提供 `Dtk6WidgetConfig.cmake` 和 `Dtk6::Widget` 目标。

## 构建并运行本示例

```bash
cd dtk6-hello
cmake -B build
cmake --build build -j$(nproc)
./build/dtk6-hello
```

## 要点

- `find_package(Dtk6Widget REQUIRED)` 提供 `Dtk6::Widget` 目标
- `#include <DApplication>` 这类大写头是转发头，实际实现在 `include/widgets/`（小写文件名）
- `DWIDGET_USE_NAMESPACE` 展开为 `using namespace DTK_WIDGET_NAMESPACE;`
