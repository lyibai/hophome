# 贡献一台中继

[English](RELAY.en.md)

有些人的网络连不通，或者直连很慢。你的服务器可以帮他们转发一段。你看不到内容，也解不开。

## 开始之前

- 会用掉你的流量和带宽，都有上限，默认值在下面。
- 你会看到来连接的设备的 IP，对方也会知道你服务器的地址。
- 请先确认服务商和当地法律允许。**服务器在中国大陆的，在法律问题确认之前请不要分享。**
- 普通电脑不会替陌生人转发。只有你在服务器上运行 `hophome relay` 并同意分享，才会。

## 运行

```sh
hophome relay -domain relay.example.com -share yes -owner 你的名字 -region Sydney
```

不加 `-share` 时，第一次在终端里运行会先说明再问你，直接按回车就是同意。用脚本或系统服务启动时不会问，按「不分享」处理，要分享必须写明 `-share yes`。随时可以用 `-share no` 关掉。

### 开机自动运行

用 systemd 的 Linux 服务器，加上 `-install` 就会装成服务：

```sh
sudo ./hophome relay -install -domain relay.example.com -share yes -owner 你的名字 -region Sydney
```

服务用单独的 `hophome-relay` 用户运行，不是 root，只能写 `/var/lib/hophome-relay`。证书和密钥都在那里，请备份 `relay.json`。以后要改参数，把整条命令改好再运行一次。

```sh
journalctl -u hophome-relay -e          # 看记录
sudo hophome-relay relay uninstall      # 移除，证书和密钥会留下
```

## 限额

下面都是暂定的默认值，等有了试用数据再调整。

| 参数 | 默认 | 管什么 |
|---|---|---|
| `-mbps` | 33 | 每个会话每个方向，Mbit/s |
| `-total` | 100 | 替别人转发的合计，Mbit/s |
| `-month` | 500 | 每月替别人转发，GB。用完就停，到下个月再开始 |
| `-hours` | 全天 | 只在某个时段分享，例如 `1-7`，按服务器时间 |
| `-sessions` | 200 | 同时转发的会话数 |
| `-each` | 8 | 同一台电脑、同一来源同时的会话数 |
| `-per-ip` | 32 | 同一来源同时的连接数 |

第一次来的电脑，头一小时内最多同时 6 个会话，合计也只能占一半，免得有人不停换身份占满位子。这个数也是暂定的。

## 和另一台中继接力

加入名单并分享的中继，可以和名单里的另一台接力：操作端连到离它近的一台，由这台转给离电脑近的一台。它只会连名单里的中继，不会替人连别的地址。两台看到的都是密文；离电脑近的那台看到的来源是前一台中继，不是操作端的 IP。流量在两台上各算一次。

## 你自己的电脑优先

贡献者的电脑在你的中继上不受上面的合计、每月和时段限制，在别人的中继上繁忙时也排在前面。要先给电脑开一张凭证：

```sh
hophome id                        # 在电脑上，得到它的编号
hophome relay vouch <编号>        # 在中继上；装成服务的前面加 sudo，没装的在运行中继的同一个目录里
hophome setup -vouch <凭证>       # 回到电脑上
```

只想给自己用，不给别人用，就加 `-private`。

## 进入公共名单

公共名单还没有开放。开放后的做法是：

1. 中继启动时会显示一条内容，把它加进 [`relays/entries.json`](../relays/entries.json)，提一个 PR。
2. PR 会自动检查：证书有效、愿意分享、公钥一致、UDP 3478 有回应、没有同时提供操作界面。维护者再人工看一遍。
3. 通过后，维护者在自己的电脑上签名，再发布名单。每份名单都有期限。

一台电脑不会全挂在同一个人的中继上，所以某一个贡献者关机或使坏，影响不了大家。

不守规矩的中继会被移出，地址、日期、原因和怎样才能恢复都写在 [`relays/removed.json`](../relays/removed.json)，谁都能看。在里面的地址不能再加进名单。

## 自己办一份名单

公司、社区或朋友之间也可以有自己的名单，步骤见 [MAINTAIN.md](MAINTAIN.md)。用的人运行：

```sh
hophome setup -list https://list.example.com/list.json#公钥 -page https://list.example.com
```

可以同时用几份，用逗号分开。
