# 参与

[English](CONTRIBUTING.en.md)

欢迎提 issue 和 PR，尤其是这些：

- 贡献一台中继，见 [RELAY.md](docs/RELAY.md)
- 在真的 Windows、Mac、iPhone、iPad、Safari、Firefox 上试用的结果
- 不同地区之间三种线路的实测延迟，请写清两边的大致地区和网络类型，不要贴 IP
- 对加密和会话部分的审查

提交代码前请注意：

- 运行 `gofmt`、`go vet ./...`、`go test -race ./...`、`node test/say.mjs`、`node test/roster.mjs`、`node test/hop.mjs` 和 `node test/e2e.mjs`。
- `internal/e2e`、`internal/link`、`internal/roster` 在网页里都有对应的一份：`web/e2e.js`、`web/session.js`、`web/roster.js`。改了一边，另一边也要改。
- 给人看的话在代码里写中文，英文写进 `internal/say/en.go` 或 `web/en.js`。
- 新依赖只用 MIT、BSD、ISC 或 Apache-2.0 许可，并更新 `THIRD_PARTY.md` 和 `THIRD_PARTY_LICENSES.txt`。
- 不要提交密钥、密码、真实的域名和 IP。
- 你提交的内容按 AGPL-3.0 发布。

安全问题请按[安全设计](docs/SECURITY.md)开头的方式私下告诉我们。
