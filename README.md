# 一跳到家 HopHome

**人在外地，电脑一跳就到。** 用手机或另一台电脑的浏览器，远程操作自己的电脑。不用注册账号，没有后台，中继看不到你的画面。

[English](README.en.md) · [安全设计](docs/SECURITY.md) · [贡献一台中继](docs/RELAY.md) · [参与](CONTRIBUTING.md)

> **现在是试用版。** 代码没有经过第三方安全审查，也还没有人在自己家里的 Windows 和 Mac 上长期用过，请先用在不重要的电脑上。

![已配对的电脑列表](docs/list.png)

## 它解决什么问题

电脑和你不在同一个地区时，远程常常又慢又卡，因为画面要先绕到很远的服务器。HopHome 会同时准备几条路，一直测往返时间，自动走更快的那条：

| 线路 | 什么时候用 | 谁的网络 |
|---|---|---|
| 直连 | 两边的网络能打通 | 你自己的 |
| 经自己的另一台电脑 | 直连不通，但你有别的电脑在线，比如办公室那台 | 你自己的 |
| 经中继 | 前两条都不通或更慢；同时接着几台，走最快的 | 中继的 |

线路断了会自动换另一条，没送到的内容会补发，远程不会中断。点画面上方的「线路」，能看到每条线路的实测延迟。

跨区域到底快多少，还没有实测数据，这里先不写数字。

## 能做什么

- **远程桌面**：键鼠、触屏、剪贴板、声音、多个屏幕。
- **传文件**：上传、下载、改名、删除。
- **终端**：在浏览器里用远程电脑的命令行。
- **临时帮忙**：让别人帮你一次。每次都要你当面同意，只能看和操作画面，结束后两边都不留下记录。
- **丢了手机也不怕**：用另一台设备移除它，它马上断开。有新设备配对时，你的其他设备会收到提醒。

## 你的数据

- **中继只搬密文。** 画面、声音、键鼠、剪贴板和文件在你的两台设备之间加密，中继没有密钥。
- **没有账号，也没有后台。** 谁能连这台电脑，只记在这台电脑上，随时可以移除。
- **没有录像。** 连接记录只存在被远程的电脑上，用 `hophome log` 查看，用 `hophome log -clear` 清除。
- **被改动就不用。** 收到的内容只要改了一个字节，那条线路马上断开。

中继仍能看到双方的 IP、连接时间和流量大小。提供操作界面的网站也需要你信任，原因见[安全设计](docs/SECURITY.md)。

## 开始使用

目前还没有公共中继，也还没有正式发布的安装包。需要自己编译，并准备一台有公网地址的服务器，有没有域名都可以。

### 1. 编译

需要 Go 1.26 或更新版本。在 Debian 或 Ubuntu 上：

```sh
sudo apt install gcc pkg-config libaom-dev libvpx-dev libopus-dev libx11-dev libxext-dev libxtst-dev libxfixes-dev libxdamage-dev libxrandr-dev libpipewire-0.3-dev xclip pulseaudio-utils
./build.sh linux       # 被远程的 Linux 电脑
./build.sh relay       # 只跑中继的服务器，不需要图形和编码库
./build.sh windows     # 下面三个可选，都在 Linux 上编译，需要的工具见 build.sh 开头
./build.sh mac-arm64   # Apple 芯片的 Mac
./build.sh mac-amd64   # Intel 芯片的 Mac
```

编译好的程序在 `dist/`，下面都简称 `hophome`。

### 2. 在服务器上运行中继

```sh
hophome relay -domain relay.example.com   # 有域名
hophome relay -ip 你的公网地址             # 没有域名
```

先这样在窗口里试一下。没问题以后，加上 `-install` 装成系统服务，开机会自动运行：

```sh
sudo ./hophome relay -install -domain relay.example.com
```

它会自动申请证书。第一次运行时会说明并询问要不要把它分享给其他人，见[贡献一台中继](docs/RELAY.md)。要放行 TCP 80、443 和 UDP 3478。前面已经有反向代理时，改用 `-listen 127.0.0.1:8480 -proxy`，并让代理支持 WebSocket、保留原来的 Host。

不分享时，中继会同时提供操作界面。分享的中继不提供，操作界面要放在别处，见 `hophome relay -h` 里的 `-page`。

### 3. 在要远程的电脑上

双击程序，按数字选择。也可以用命令：

```sh
hophome setup -relay https://relay.example.com    # 多台用逗号分开
hophome install
```

装好后会显示二维码。用手机扫，或把链接复制到另一台电脑的浏览器里，就配对好了。二维码只能用一次，10 分钟内有效。

以后登录这台电脑，HopHome 就会自动运行。它以当前用户的身份运行，不需要管理员权限，所以要登录以后才能远程。Linux 的 Wayland 桌面第一次会弹出系统的授权窗口：选好屏幕，打开「允许远程交互」（默认是关着的），再点「共享」。以后不会再问；有些较旧的桌面每次登录后都要同意一次。有人远程时，桌面顶上会一直显示「正在共享」，点它就能停止。

Mac 第一次使用要在「系统设置 → 隐私与安全性」里允许录屏和辅助功能。

### 4. 平时怎么用

打开操作界面的网址，点「连接」「文件」或「终端」。

在手机上，手指当触控板用：滑动移动光标，点一下是单击，两指点一下是右键，两指滑动是滚动，捏合是缩放，点一下马上按住再拖是拖动。

| 命令 | 作用 |
|---|---|
| `hophome pair` | 再配对一台设备；加 `-view` 时它只能看，不能操作 |
| `hophome devices` | 已配对的设备、编号和权限 |
| `hophome allow <编号> no-files no-shell` | 改权限，可以分别关掉操作、文件、终端、剪贴板和借网络 |
| `hophome remove <编号>` | 移除设备，正在进行的远程几秒内断开 |
| `hophome log` | 连接记录 |
| `hophome check` | 连不上时用：逐项检查，说出哪里不对 |
| `hophome help` | 临时让别人帮忙 |
| `hophome setup -port 41000` | 固定用一个 UDP 端口，并请家里的路由器临时打开它，更容易直连。默认不开 |
| `hophome uninstall` | 停止并移除；加 `-purge` 连同配对记录一起删除 |

## 现在做到哪了

| | 状态 |
|---|---|
| 远程 Linux 电脑（X11） | 可用，自动测试覆盖 |
| 远程 Linux 电脑（Wayland） | 在 GNOME 46 的真实桌面上测过：画面、键鼠、中文、剪贴板、两块屏幕、屏幕缩放。KDE 按同一套标准接口应当能用，**还没试过**。Sway、Hyprland 这类桌面没有提供远程操作的接口，用不了。锁屏时能不能操作还没测 |
| 远程 Windows 电脑 | 在 GitHub 的 Windows Server 2025 机器上自动试跑，下面列的都能用。**还没有在家用的 Windows 10、11 上试过**，声音也没测到，因为那台机器没有声卡。锁屏和管理员确认窗口操作不了 |
| 远程 Mac 电脑（macOS 13 起） | 在 GitHub 的 macOS 15（Apple 芯片）机器上自动试跑，下面列的都能用。**还没有在普通用户的 Mac 上走过授权的步骤**，Intel 芯片的只编译过。没有苹果的开发者签名，第一次打开会被系统拦住 |
| 用浏览器操作 | 在 Chromium、Firefox 和 WebKit（Safari 的内核）上自动试跑，手机触屏是模拟的。真的 iPhone、iPad 和安卓手机还没试过 |
| 几台中继同时接着，坏一台自动换 | 可用，自动测试覆盖 |
| 画面、键鼠、剪贴板、文件、终端、直连、装好后自动运行 | 可用，三种系统都自动试跑 |
| 声音、临时帮忙、移除设备 | 可用，自动测试在 Linux 上覆盖；Mac 上也收到了声音 |
| 贡献中继的限额、签名的中继名单 | 可用；还没有公共名单 |
| 带签名的更新 | 做好了；要等第一次正式发布才能用 |
| 跨区域实测 | 还没做 |

浏览器要支持 X25519 加密，太旧的会提示更新。界面和命令行都有中文和英文，跟随系统语言。

以后可能做什么、什么暂时不做，见[以后的打算](docs/LATER.md)。

## 测试

```sh
go test -race ./...
node test/say.mjs && node test/roster.mjs
go build -o /tmp/hophome ./cmd/hophome && node test/e2e.mjs /tmp/hophome
node test/slow.mjs /tmp/hophome                      # 在模拟的慢网络里量速度，只供前后比较
HOP_FAR=1 go test ./internal/link -run 'TestFar$' -v  # 同上，量有丢包的直连
```

`test/e2e.mjs` 会开两台真的中继、两台有虚拟屏幕的「电脑」和真的浏览器，从配对一直走到移除设备和临时帮忙。需要 Xvfb、xterm、xclip、xdotool、pulseaudio 和 Playwright。

想在自己的 Windows、Mac 或 Linux 电脑上快速试一遍，用下面这条。它会短暂移动鼠标、打字，并改动剪贴板：

```sh
node test/smoke.mjs <程序>          # 前面加 BROWSER=firefox 或 BROWSER=webkit 可以换浏览器
```

## 许可证

[AGPL-3.0](LICENSE)。如果你修改了它并通过网络给别人用，也要把修改后的源代码提供给他们。用到的第三方组件见 [THIRD_PARTY.md](THIRD_PARTY.md)。
