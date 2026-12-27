#!/bin/bash
# 开一个没有显示器的 Wayland 桌面，在里面运行后面的命令。要用普通用户运行，不能是 root。
# 默认是 GNOME，需要 gnome-shell、xdg-desktop-portal-gnome、pipewire、wireplumber、zenity 和 dbus。
# DESK=sway 换成 Sway，需要 sway、foot 和 wl-clipboard。
# 用法：test/wayland.sh node test/smoke.mjs <hophome 程序>
set -e
if [ -z "$HOP_WL" ]; then export HOP_WL=1; exec dbus-run-session -- "$0" "$@"; fi
export XDG_RUNTIME_DIR=$(mktemp -d) XDG_SESSION_TYPE=wayland XDG_CURRENT_DESKTOP=${DESK:-GNOME} WAYLAND_DISPLAY=hop-0 WLOG=${WLOG:-/dev/null}
unset DISPLAY; chmod 700 "$XDG_RUNTIME_DIR"; trap 'r=$?; set +e; kill $(jobs -p) 2>/dev/null; rm -rf "$XDG_RUNTIME_DIR" 2>/dev/null; exit $r' EXIT
if [ "$DESK" = sway ]; then
  printf 'output HEADLESS-1 resolution 1280x800 %s\noutput * bg #204060 solid_color\nxwayland disable\n%s\n' "$OUT" "$MORE" >"$XDG_RUNTIME_DIR/conf"; unset WAYLAND_DISPLAY
  WLR_BACKENDS=headless WLR_LIBINPUT_NO_DEVICES=1 WLR_RENDERER=pixman WLR_HEADLESS_OUTPUTS=${SCREENS:-1} SWAYSOCK="$XDG_RUNTIME_DIR/sway" sway -c "$XDG_RUNTIME_DIR/conf" >"$WLOG" 2>&1 &
  export SWAYSOCK="$XDG_RUNTIME_DIR/sway"; for i in $(seq 40); do swaymsg -t get_version >/dev/null 2>&1 && break; sleep .5; done
  export WAYLAND_DISPLAY=$(cd "$XDG_RUNTIME_DIR" && ls -d wayland-? | head -1); "$@"; exit
fi
pipewire >"$WLOG" 2>&1 & for i in $(seq 40); do [ -S "$XDG_RUNTIME_DIR/pipewire-0" ] && break; sleep .2; done; sleep 1; wireplumber >>"$WLOG" 2>&1 &
gsettings set org.gnome.desktop.interface enable-animations false; gsettings set org.gnome.shell welcome-dialog-last-shown-version 99
# --unsafe-mode 让测试能代替人去点授权窗口、查鼠标在哪里
gnome-shell --headless --unsafe-mode ${MONITORS:---virtual-monitor 1280x800} --wayland-display hop-0 >>"$WLOG" 2>&1 &
for i in $(seq 60); do [ -S "$XDG_RUNTIME_DIR/hop-0" ] && break; sleep .5; done; sleep 3
dbus-update-activation-environment XDG_RUNTIME_DIR XDG_SESSION_TYPE XDG_CURRENT_DESKTOP WAYLAND_DISPLAY
"$@"
