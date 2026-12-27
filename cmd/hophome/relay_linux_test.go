package main

import (
	"strings"
	"testing"
)

func TestUnit(t *testing.T) {
	u, err := unit([]string{"-install", "-domain", "relay.example.com", "-share=yes", "-certs", "x", "--owner", "两 个字", "-share", "no"}, true)
	if err != nil {
		t.Fatal(err)
	}
	want := `ExecStart=/usr/local/bin/hophome-relay relay "-domain" "relay.example.com" "--owner" "两 个字" -share yes -certs /var/lib/hophome-relay` + "\n"
	if !strings.Contains(u, want) {
		t.Fatal(u)
	}
	if _, err := unit([]string{"-owner", "a\nExecStart=/bin/sh"}, false); err == nil {
		t.Fatal("换行混进了服务文件")
	}
}
