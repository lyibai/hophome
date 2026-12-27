package say

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"unicode"
)

func han(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool { return unicode.Is(unicode.Han, r) })
}

var verb = regexp.MustCompile(`%[a-z]`)

// 源码里每一句会给人看的中文都要有英文，占位符也要一致
func TestEveryStringTranslated(t *testing.T) {
	missing := map[string]bool{}
	used := map[string]bool{}
	filepath.WalkDir("../..", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (d.Name() == "deps" || d.Name() == "say") {
			return filepath.SkipDir
		}
		if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(token.NewFileSet(), p, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			if l, ok := n.(*ast.BasicLit); ok && l.Kind == token.STRING {
				if s, _ := strconv.Unquote(l.Value); han(s) && !strings.HasPrefix(s, "[Desktop Entry]") {
					for _, x := range append([]string{s}, strings.Split(s, "：")...) {
						used[x] = true
					}
					if en[s] == "" {
						ok := strings.Contains(s, "：")
						for _, x := range strings.Split(s, "：") {
							ok = ok && (x == "" || !han(x) || en[x] != "")
						}
						if !ok {
							missing[p+"\t"+strconv.Quote(s)] = true
						}
					}
				}
			}
			return true
		})
		return nil
	})
	for s := range missing {
		t.Errorf("没有英文：%s", s)
	}
	for z, e := range en {
		if !used[z] {
			t.Errorf("用不到了：%s", z)
		}
		if a, b := verb.FindAllString(z, -1), verb.FindAllString(e, -1); strings.Join(a, "") != strings.Join(b, "") {
			t.Errorf("占位符不一致：%q → %q", z, e)
		}
	}
}
