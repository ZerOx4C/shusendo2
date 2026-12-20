// Package config は環境変数から設定を読み込む。
package config

import "os"

// Config はサーバーの設定。
type Config struct {
	// DataDir はSQLiteのDBファイルなどを置くフォルダ。
	DataDir string
	// Addr は待ち受けアドレス。
	Addr string
}

// Load は環境変数から設定を読み込む。
func Load() Config {
	dir := os.Getenv("SHUSENDO_DATA_DIR")
	if dir == "" {
		dir = "/data"
	}
	return Config{DataDir: dir, Addr: ":8080"}
}
