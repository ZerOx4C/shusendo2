// Package web はフロントエンドの静的ファイルを埋め込む。
package web

import "embed"

// Static は web/static 以下の静的ファイル。
//
//go:embed static
var Static embed.FS
