package roster

import (
	"encoding/base64"
	"strings"
)

// 软件自带的中继名单：公钥和网址。正式发布前由维护者填入，也可以在编译时用 -ldflags 指定
var (
	defaultKey  = ""
	defaultURLs = ""

	// Page 操作界面的网址。用名单里的中继时，界面不能由贡献者的中继提供：给界面的人能看到一切
	Page = ""
)

// Default 没有填时返回空，用户要自己指定中继
func Default() []Source {
	k, err := base64.RawURLEncoding.DecodeString(defaultKey)
	if err != nil || len(k) != 32 || defaultURLs == "" {
		return nil
	}
	return []Source{{Name: "HopHome", URLs: strings.Fields(defaultURLs), Key: k}}
}
