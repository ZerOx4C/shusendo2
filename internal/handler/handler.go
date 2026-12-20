// Package handler はルーティングと静的ファイル配信を担う。
package handler

import (
	"io/fs"
	"net/http"

	"shusendo2/web"
)

// New はルーティング済みのハンドラーを返す。
func New() (http.Handler, error) {
	sub, err := fs.Sub(web.Static, "static")
	if err != nil {
		return nil, err
	}
	mux := http.NewServeMux()
	mux.Handle("/", http.FileServerFS(sub))
	return mux, nil
}
