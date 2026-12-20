// Package store はSQLiteの接続を扱う。
package store

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite" // CGO不要のSQLiteドライバ
)

// DBFileName はデータフォルダ内のDBファイル名。
const DBFileName = "shusendo2.db"

// Open はデータフォルダ内のDBファイルを開く(無ければ作る)。
func Open(dataDir string) (*sql.DB, error) {
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, fmt.Errorf("データフォルダを作れない: %w", err)
	}
	db, err := sql.Open("sqlite", filepath.Join(dataDir, DBFileName))
	if err != nil {
		return nil, err
	}
	// 接続時にファイルが作られる
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}
