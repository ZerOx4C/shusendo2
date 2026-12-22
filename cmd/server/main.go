// shusendo2 のサーバー本体。
package main

import (
	"log"
	"net/http"

	"shusendo2/internal/config"
	"shusendo2/internal/handler"
	"shusendo2/internal/receipt"
	"shusendo2/internal/store"
)

func main() {
	cfg := config.Load()

	db, err := store.Open(cfg.DataDir)
	if err != nil {
		log.Fatalf("DBを開けない: %v", err)
	}
	defer db.Close()

	var rd *receipt.Reader
	if cfg.OllamaURL != "" && cfg.OllamaModel != "" {
		rd = receipt.NewReader(cfg.OllamaURL, cfg.OllamaModel)
		log.Printf("レシート読み取り: %s (モデル: %s)", cfg.OllamaURL, cfg.OllamaModel)
	}
	h, err := handler.New(db, rd)
	if err != nil {
		log.Fatalf("ハンドラーを作れない: %v", err)
	}

	log.Printf("待ち受け開始 %s (データ: %s)", cfg.Addr, cfg.DataDir)
	log.Fatal(http.ListenAndServe(cfg.Addr, h))
}
