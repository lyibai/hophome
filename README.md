# 一跳到家 HopHome

**人在外地，电脑一跳就到。** 用手机或另一台电脑的浏览器，远程操作自己的电脑。不用注册账号，没有后台，中继看不到你的画面。

[English](README.en.md) · [安全设计](docs/SECURITY.md) · [参与](CONTRIBUTING.md)

> **现在是第一期原型。** 代码没有经过第三方安全审查，请先用在不重要的电脑上。

![已配对的电脑列表](docs/list.png)

## 它解决什么问题

电脑和你不在同一个地区时，远程常常又慢又卡，因为画面要先绕到很远的服务器。HopHome 会同时准备几条路，一直测往返时间，自动走更快的那条：

| 线路 | 什么时候用 | 谁的网络 |
|---|---|---|
| 直连 | 两边的网络能打通 | 你自己的 |
| 经自己的另一台电脑 | 直连不通，但你有别的电脑在线，比如办公室那台 | 你自己的 |
| 经中继 | 前两条都不通或更慢 | 中继的 |

线路断了会自动换另一条，没送到的内容会补发，远程不会中断。点画面上方的线路按钮，能看到每条线路的实测延迟。

跨区域到底快多少，还没有实测数据，这里先不写数字。

## 你的数据

- **中继只搬密文。** 画面、键鼠和剪贴板在你的两台设备之间加密，中继没有密钥。
- **没有账号，也没有后台。** 谁能连这台电脑，只记在这台电脑上，随时可以移除。
- **没有录像。** 连接记录只存在被远程的电脑上，用 `hophome log` 查看，用 `hophome log -clear` 清除。
- **被改动就断开。** 收到的内容只要改了一个字节，会话马上结束。

中继仍能看到双方的 IP、连接时间和流量大小。提供操作界面的网站也需要你信任，原因见[安全设计](docs/SECURITY.md)。

## 开始使用

目前还没有现成的公共中继，需要一台有公网地址和域名的服务器。程序只有一个，中继和电脑用同一个。

### 1. 编译

需要 Go 1.26 或更新版本。在 Debian 或 Ubuntu 上：

```sh
sudo apt install gcc libaom-dev libvpx-dev libx11-dev libxext-dev libxtst-dev libxfixes-dev libxdamage-dev libxrandr-dev xclip
./build.sh linux      # 得到 dist/hophome
./build.sh windows    # 可选，在 Linux 上编译出 dist/hophome.exe，需要的工具见 build.sh 开头
```

只跑中继的服务器不需要图形和编码库：

```sh
CGO_ENABLED=0 go build -o dist/hophome-relay ./cmd/hophome
```

### 2. 在服务器上运行中继

```sh
./hophome-relay relay -domain relay.example.com
```

它会自动申请证书，并提供操作界面。要放行 TCP 80、443 和 UDP 3478。如果前面已经有反向代理，改用 `-listen 127.0.0.1:8480 -proxy`，并让代理支持 WebSocket、保留原来的 Host。

每个会话的带宽、会话总数和每个来源的连接数都有上限，用 `hophome relay -h` 查看和修改。

### 3. 在要远程的电脑上

```sh
hophome setup -relay https://relay.example.com
hophome run
```

第一次运行会显示二维码。用手机扫，或把链接复制到另一台电脑的浏览器里，就配对好了。二维码只能用一次，10 分钟内有效。

### 4. 平时怎么用

打开 `https://relay.example.com`，点「连接」。`hophome run` 要一直开着。

| 命令 | 作用 |
|---|---|
| `hophome pair` | 再配对一台设备 |
| `hophome pair -view` | 再配对一台设备，它只能看，不能操作 |
| `hophome devices` | 已配对的设备和编号 |
| `hophome allow <编号> view` 或 `control` | 改成只能看，或可以操作 |
| `hophome remove <编号>` | 移除设备，正在进行的远程几秒内断开 |
| `hophome log` | 连接记录 |

在手机上，手指当触控板用：滑动移动光标，点一下是单击，两指点一下是右键，两指滑动是滚动，捏合是缩放，点一下马上按住再拖是拖动。

## 现在做到哪了

| | 状态 |
|---|---|
| 远程 Linux 电脑（X11） | 可用，自动测试覆盖 |
| 远程 Windows 电脑 | 能编译，**还没有在真的 Windows 上试过**。锁屏和管理员确认窗口操作不了 |
| 远程 Mac 电脑 | 还不支持 |
| 用浏览器操作 | 在 Chromium 上测过，包括模拟的手机触屏。Safari、Firefox 和真的 iPhone、iPad 还没试过 |
| 扫码配对、端到端加密、三种线路、自动换线 | 可用 |
| 跨区域实测 | 还没做 |

浏览器要支持 X25519 加密。太旧的浏览器打开后会提示更新。

接下来：跨区域实测，Mac 版，开机自动运行；然后是多台中继择优和可以核对的中继名单，让任何人都能贡献服务器。文件传输、终端、声音和临时协助在更后面。

## 测试

```sh
go test -race ./...
go build -o /tmp/hophome ./cmd/hophome && node test/e2e.mjs /tmp/hophome
```

第二条会开一台真的中继、两台有虚拟屏幕的「电脑」和一个真的浏览器，从配对一直走到移除设备。需要 Xvfb、xterm、xclip、xdotool 和 Playwright。

## 许可证

[AGPL-3.0](LICENSE)。如果你修改了它并通过网络给别人用，也要把修改后的源代码提供给他们。用到的第三方组件见 [THIRD_PARTY.md](THIRD_PARTY.md)。
