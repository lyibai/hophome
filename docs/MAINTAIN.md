# 维护者要做的事

私钥只放在维护者自己的电脑上，并离线备份。不要放进仓库、GitHub 的 Secrets 或任何服务器。

## 第一次

1. 建两把密钥，名单和发布各用一把：

   ```sh
   hophome list keygen -out list.key
   hophome list keygen -out release.key
   ```

2. 把显示的公钥填进代码：名单的填 `internal/roster/default.go` 的 `defaultKey`，发布的填 `cmd/hophome/list.go` 的 `updateKey`。
3. 在仓库的 Settings → Pages 里，把来源改成 GitHub Actions，再手动运行「发布操作界面」。把得到的网址填进 `internal/roster/default.go` 的 `Page`，名单网址（`网址/list.json`）填进 `defaultURLs`。
4. 在 Settings → Code security 里打开 Private vulnerability reporting。

## 名单

```sh
hophome list check relays/entries.json
hophome list sign -key list.key -days 30 relays/entries.json > relays/list.json
hophome list verify -pub 公钥 relays/list.json
```

提交 `relays/list.json`，再运行「发布操作界面」。到期前要重新签，否则新装的电脑取不到名单；已经在用的会继续用原来的中继。

收到新的中继时，除了自动检查，还要看：提供者是不是同一个人用几个名字、服务器在哪个地区、当地是否允许。

改到 `relays/` 的 PR 会自动检查，只查有变化的条目。要在自己的电脑上查，运行 `hophome list check -base 旧的文件 relays/entries.json`。

### 移出一台中继

从 `relays/entries.json` 删掉它，在 `relays/removed.json` 里加一条，再重新签名和发布：

```json
{"url": "https://relay.example.com", "date": "31/01/2027", "reason": "为什么移出", "back": "做到什么可以恢复"}
```

恢复时把这一条删掉。原因只写能核实的事实，因为这个文件是公开的。

## 发布

1. 推送 `v1.2.3` 这样的标签。「编译发布版」会把各个系统的程序放进一个还没公开的发布页。
2. 下载到一个目录，核对 `SHA256SUMS`。能的话，自己再编译一遍对比。
3. 签名，把生成的 `release.json` 也传到发布页，然后公开：

   ```sh
   hophome release -key release.key -version v1.2.3 那个目录
   ```

已经装好的程序运行 `hophome update` 时，只认这把公钥签过、并且比自己新的版本。

## 密钥丢了或泄露

- 名单密钥：换新的，发布新版本。旧版本不再认新名单，会继续用原来的中继，直到更新。
- 发布密钥：换新的，在发布页说明。旧版本不能再自动更新，要重新下载。
