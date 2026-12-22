// Package config は環境変数から設定を読み込む。
package config

import "os"

// Config はサーバーの設定。
type Config struct {
	// DataDir はSQLiteのDBファイルなどを置くフォルダ。
	DataDir string
	// Addr は待ち受けアドレス。
	Addr string
	// OllamaURL はレシート読み取りに使うOllamaの接続先(例: http://192.168.1.10:11434)。空なら読み取りは使えない。
	OllamaURL string
	// OllamaModel はレシート読み取りに使うOllamaのモデル名(画像入力に対応したもの)。空なら読み取りは使えない。
	OllamaModel string
	// OpenURL は起動時のログに出す、ブラウザで開くURL。空なら出さない。
	OpenURL string
}

// Load は環境変数から設定を読み込む。
func Load() Config {
	dir := os.Getenv("SHUSENDO_DATA_DIR")
	if dir == "" {
		dir = "/data"
	}
	return Config{
		DataDir:     dir,
		Addr:        ":8080",
		OllamaURL:   os.Getenv("SHUSENDO_OLLAMA_URL"),
		OllamaModel: os.Getenv("SHUSENDO_OLLAMA_MODEL"),
		OpenURL:     os.Getenv("SHUSENDO_OPEN_URL"),
	}
}
