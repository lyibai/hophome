package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRemovedRelays(t *testing.T) {
	d := t.TempDir()
	p := filepath.Join(d, "entries.json")
	put := func(f, s string) {
		if err := os.WriteFile(filepath.Join(d, f), []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	put("entries.json", `[{"url":"https://a.example","owner":"a"},{"url":"https://b.example","owner":"b"}]`)
	if es, err := readEntries(p); err != nil || len(es) != 2 {
		t.Fatal(es, err)
	}
	put("removed.json", `[{"url":"https://c.example","date":"27/12/2026","reason":"改动数据","back":"换掉程序后重新提交"}]`)
	if _, err := readEntries(p); err != nil {
		t.Fatal(err)
	}
	put("removed.json", `[{"url":"https://b.example","date":"27/12/2026","reason":"改动数据","back":"换掉程序后重新提交"}]`)
	if _, err := readEntries(p); err == nil {
		t.Fatal("撤下的中继又签进去了")
	}
	put("removed.json", `[{"url":"https://c.example","date":"27/12/2026"}]`)
	if _, err := readEntries(p); err == nil {
		t.Fatal("没写原因也能撤下")
	}
}
