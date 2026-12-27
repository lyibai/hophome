#!/bin/bash
# 开一个没有显示器的 GNOME Wayland 桌面，在里面运行后面的命令。要用普通用户运行，不能是 root。
# 需要 gnome-shell、xdg-desktop-portal-gnome、pipewire、wireplumber、zenity 和 dbus。
# 用法：test/wayland.sh node test/smoke.mjs <hophome 程序>
set -e
if [ -z "$HOP_WL" ]; then export HOP_WL=1; exec dbus-run-session -- "$0" "$@"; fi
export XDG_RUNTIME_DIR=$(mktemp -d) XDG_SESSION_TYPE=wayland XDG_CURRENT_DESKTOP=GNOME WAYLAND_DISPLAY=hop-0 WLOG=${WLOG:-/dev/null}
unset DISPLAY; chmod 700 "$XDG_RUNTIME_DIR"; trap 'r=$?; set +e; kill $(jobs -p) 2>/dev/null; rm -rf "$XDG_RUNTIME_DIR" 2>/dev/null; exit $r' EXIT
pipewire >"$WLOG" 2>&1 & for i in $(seq 40); do [ -S "$XDG_RUNTIME_DIR/pipewire-0" ] && break; sleep .2; done; sleep 1; wireplumber >>"$WLOG" 2>&1 &
gsettings set org.gnome.desktop.interface enable-animations false; gsettings set org.gnome.shell welcome-dialog-last-shown-version 99
# --unsafe-mode 让测试能代替人去点授权窗口、查鼠标在哪里
gnome-shell --headless --unsafe-mode ${MONITORS:---virtual-monitor 1280x800} --wayland-display hop-0 >>"$WLOG" 2>&1 &
for i in $(seq 60); do [ -S "$XDG_RUNTIME_DIR/hop-0" ] && break; sleep .5; done; sleep 3
dbus-update-activation-environment XDG_RUNTIME_DIR XDG_SESSION_TYPE XDG_CURRENT_DESKTOP WAYLAND_DISPLAY
"$@"
