# 第三方组件

许可证原文在 [THIRD_PARTY_LICENSES.txt](THIRD_PARTY_LICENSES.txt)，网页解码器的在 `web/vendor/`。

| 组件 | 用途 | 许可证 |
|---|---|---|
| libaom | AV1 编码 | BSD-2-Clause，附 AOMedia 专利许可 1.0 |
| libvpx | VP9 编码 | BSD-3-Clause |
| dav1d、libvpx（WebAssembly） | 浏览器解不了时用软件解码 | BSD-2-Clause、BSD-3-Clause |
| Emscripten 运行时 | 上面解码器的运行环境 | MIT |
| flynn/noise | Noise 协议 | BSD-3-Clause |
| pion/* | 直连 | MIT |
| coder/websocket | WebSocket | ISC |
| rsc.io/qr | 二维码 | BSD-3-Clause |
| golang.org/x/*、google/uuid、wlynxg/anet、Go 标准库 | 基础库 | BSD-3-Clause |
| mingw-w64、winpthreads、libgcc | Windows 版静态链接的运行时 | 公有领域、MIT、GPL 带运行时例外 |

Linux 版动态链接系统里的 libaom、libvpx 和 X11，不随本仓库分发。
