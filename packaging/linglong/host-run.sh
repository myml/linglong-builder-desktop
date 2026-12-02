#!/bin/sh
# 宿主侧执行入口：由玲珑包内的应用释放到 $HOME，经 systemd-run 在宿主 systemd
# user manager 上执行（见 docs/linglong-packaging.md）。
#
# 只接受固定动作，不接受任意 shell 字符串；项目目录必须位于 $HOME 下。
#
# 用法：
#   host-run.sh check
#   host-run.sh open   <dir> [file:// URI]
#   host-run.sh build  <dir> <linglong.yaml> <debug:0|1>
#   host-run.sh export <dir> <linglong.yaml> <debug:0|1> [-- <额外参数>]
#   host-run.sh run    <dir> <linglong.yaml> <debug:0|1>
#   host-run.sh stop   <unit>
set -u

# systemd-run 的 unit 不继承容器环境。XAUTHORITY 在容器里是
# /run/linglong/Xauthority，宿主上不存在，改用宿主家目录的 .Xauthority；
# XDG_RUNTIME_DIR / DBUS 缺失时按宿主 uid 补上（dconf、portal 需要）。
prepare_gui_env() {
    if [ -f "$HOME/.Xauthority" ]; then
        export XAUTHORITY="$HOME/.Xauthority"
    else
        unset XAUTHORITY
    fi
    export XDG_RUNTIME_DIR="${XDG_RUNTIME_DIR:-/run/user/$(id -u)}"
    export DBUS_SESSION_BUS_ADDRESS="${DBUS_SESSION_BUS_ADDRESS:-unix:path=$XDG_RUNTIME_DIR/bus}"
}

kind=${1:-}
case "$kind" in
check)
    exec ll-builder --version
    ;;
open)
    dir=${2:-}
    uri=${3:-}
    case "$dir" in
    "$HOME"/*) ;;
    *)
        echo "host-run: dir must be under \$HOME: $dir" >&2
        exit 65
        ;;
    esac
    [ -d "$dir" ] || { echo "host-run: no such dir: $dir" >&2; exit 67; }
    prepare_gui_env
    # 有 URI 时走 freedesktop 的 FileManager1.ShowItems，让文件管理器选中该条目；
    # 接口或 dbus-send 不可用时退化为只打开目录。
    if [ -n "$uri" ]; then
        case "$uri" in
        "file://$HOME"/*)
            if command -v dbus-send >/dev/null 2>&1; then
                dbus-send --session --print-reply --reply-timeout=5000 \
                    --type=method_call \
                    --dest=org.freedesktop.FileManager1 \
                    /org/freedesktop/FileManager1 \
                    org.freedesktop.FileManager1.ShowItems \
                    array:string:"$uri" string: >/dev/null 2>&1 && exit 0
            fi
            ;;
        esac
    fi
    exec xdg-open "$dir"
    ;;
stop)
    unit=${2:-}
    case "$unit" in
    llbuilder-*) exec systemctl --user stop "$unit" ;;
    *) echo "host-run: invalid unit" >&2; exit 64 ;;
    esac
    ;;
build | export | run) ;;
*)
    echo "host-run: unsupported action: $kind" >&2
    exit 64
    ;;
esac

dir=${2:-}
file=${3:-}
debug=${4:-0}

case "$dir" in
"$HOME"/*) ;;
*)
    echo "host-run: project dir must be under \$HOME: $dir" >&2
    exit 65
    ;;
esac
case "$file" in
*/* | "") echo "host-run: invalid manifest name" >&2; exit 66 ;;
esac
[ -d "$dir" ] || { echo "host-run: no such dir: $dir" >&2; exit 67; }
[ -f "$dir/$file" ] || { echo "host-run: no such manifest: $dir/$file" >&2; exit 68; }

if [ "$debug" = "1" ]; then
    export LINYAPS_BACKTRACE=true
    export LINYAPS_LOG_LEVEL=DEBUG
fi

prepare_gui_env

cd "$dir" || exit 69
shift 4
# export 允许追加 --icon 之类的参数；build/run 不接受额外参数。
if [ "$kind" = "export" ] && [ "$#" -gt 0 ] && [ "$1" = "--" ]; then
    shift
fi
exec ll-builder "$kind" -f "$file" "$@"
