package webui

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var distFS embed.FS

// FS 返回内嵌的前端静态资源目录（web/dist 构建拷贝到此目录后可实现单二进制托管）。
func FS() (fs.FS, error) {
	return fs.Sub(distFS, "dist")
}
