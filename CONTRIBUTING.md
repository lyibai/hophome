# 参与

欢迎提 issue 和 PR，尤其是这些：

- 在真的 Windows、iPhone、iPad、Safari、Firefox 上试用的结果
- 不同地区之间三种线路的实测延迟，请写清两边的大致地区和网络类型，不要贴 IP
- 对加密和会话部分的审查

提交代码前请注意：

- 运行 `gofmt`、`go vet ./...`、`go test -race ./...` 和 `node test/e2e.mjs`。
- 改了 `internal/e2e` 或 `internal/link`，要同时改 `web/e2e.js` 或 `web/session.js`，两边必须一致。
- 新依赖只用 MIT、BSD、ISC 或 Apache-2.0 许可，并更新 `THIRD_PARTY.md` 和 `THIRD_PARTY_LICENSES.txt`。
- 不要提交密钥、密码、真实的域名和 IP。
- 你提交的内容按 AGPL-3.0 发布。

安全问题请按[安全设计](docs/SECURITY.md)开头的方式私下告诉我们。
