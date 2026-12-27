# 第三方组件

许可证原文在 [THIRD_PARTY_LICENSES.txt](THIRD_PARTY_LICENSES.txt)，网页解码器和 xterm.js 的在 `web/vendor/`。

| 组件 | 用途 | 许可证 |
|---|---|---|
| libaom | AV1 编码 | BSD-2-Clause，附 AOMedia 专利许可 1.0 |
| libvpx | VP9 编码 | BSD-3-Clause |
| Opus | 声音编码 | BSD-3-Clause |
| dav1d、libvpx、Opus（WebAssembly） | 浏览器解不了时用软件解码 | BSD-2-Clause、BSD-3-Clause、BSD-3-Clause |
| xterm.js 和 fit 插件 | 网页终端 | MIT |
| Emscripten 运行时 | 上面解码器的运行环境 | MIT |
| flynn/noise | Noise 协议 | BSD-3-Clause |
| pion/* | 直连 | MIT |
| coder/websocket | WebSocket | ISC |
| creack/pty | Linux 和 macOS 的终端 | MIT |
| godbus/dbus | Wayland 桌面的授权、键鼠和剪贴板 | BSD-2-Clause |
| huin/goupnp | 请路由器打开端口（UPnP） | BSD-2-Clause |
| rsc.io/qr | 二维码 | BSD-3-Clause |
| golang.org/x/*、google/uuid、wlynxg/anet、Go 标准库 | 基础库 | BSD-3-Clause |
| Zig 自带的运行时（compiler-rt、libc++） | Mac 版静态链接的运行时，只在编译时用到 Zig | MIT、Apache-2.0 带 LLVM 例外 |
| mingw-w64、winpthreads、libgcc | Windows 版静态链接的运行时 | 公有领域、MIT、GPL 带运行时例外 |

Linux 版动态链接系统里的 libaom、libvpx、Opus 和 X11，用 Wayland 时还会加载系统里的 PipeWire（MIT），都不随本仓库分发。
