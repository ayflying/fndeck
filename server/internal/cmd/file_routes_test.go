package cmd

import (
	"net/http"
	"strings"
	"testing"
)

func TestApplySafeFileDownloadHeaders(t *testing.T) {
	// 1. HTML / SVG 必须带 nosniff、sandbox CSP 与 attachment 附件下载头，防止在平台主域执行同源脚本
	for _, tc := range []struct {
		path string
		ct   string
	}{
		{"poc.html", "text/html; charset=utf-8"},
		{"icon.svg", "image/svg+xml"},
		{"app.js", "application/javascript"},
		{"evil.htm", "text/plain"},
	} {
		h := make(http.Header)
		applySafeFileDownloadHeaders(h, tc.path, tc.ct)
		if h.Get("X-Content-Type-Options") != "nosniff" {
			t.Fatalf("%s 缺少 nosniff 头", tc.path)
		}
		if !strings.Contains(h.Get("Content-Security-Policy"), "sandbox") {
			t.Fatalf("%s 缺少 CSP sandbox 头: %q", tc.path, h.Get("Content-Security-Policy"))
		}
		if !strings.HasPrefix(h.Get("Content-Disposition"), "attachment;") {
			t.Fatalf("%s 必须强制 attachment 下载，实际=%q", tc.path, h.Get("Content-Disposition"))
		}
	}

	// 2. 普通图片保留内联展示但仍附带 nosniff 与 sandbox CSP
	hImg := make(http.Header)
	applySafeFileDownloadHeaders(hImg, "images/banner.png", "image/png")
	if hImg.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("图片响应缺少 nosniff 头")
	}
	if hImg.Get("Content-Disposition") != "" {
		t.Fatalf("普通 PNG 图片不应强制附件下载，实际=%q", hImg.Get("Content-Disposition"))
	}
}
