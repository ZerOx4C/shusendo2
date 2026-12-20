// Package store はSQLiteの接続と取引データの読み書きを扱う。
package store

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite" // CGO不要のSQLiteドライバ
)

// DBFileName はデータフォルダ内のDBファイル名。
const DBFileName = "shusendo2.db"

// ErrNotFound は指定したIDの取引が無いことを表す。
var ErrNotFound = errors.New("取引が見つからない")

// schema は起動時に作るテーブル。総額は単価×件数で求めるため保存しない。
const schema = `
CREATE TABLE IF NOT EXISTS transactions (
	id         INTEGER PRIMARY KEY AUTOINCREMENT,
	date       TEXT    NOT NULL DEFAULT '',
	payee      TEXT    NOT NULL DEFAULT '',
	purpose    TEXT    NOT NULL DEFAULT '',
	unit_price INTEGER NOT NULL DEFAULT 0,
	tax_rate   INTEGER NOT NULL DEFAULT 0,
	quantity   INTEGER NOT NULL DEFAULT 0,
	note       TEXT    NOT NULL DEFAULT ''
)`

// Transaction は取引1件。日付は "YYYY-MM-DD" 形式の文字列(未入力なら空)。
type Transaction struct {
	ID        int64  `json:"id"`
	Date      string `json:"date"`
	Payee     string `json:"payee"`
	Purpose   string `json:"purpose"`
	UnitPrice int64  `json:"unitPrice"`
	TaxRate   int64  `json:"taxRate"` // 消費税率(%)。総額の計算には使わない
	Quantity  int64  `json:"quantity"`
	Note      string `json:"note"`
}

// Open はデータフォルダ内のDBファイルを開き(無ければ作る)、テーブルを用意する。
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
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("テーブルを作れない: %w", err)
	}
	if err := migrate(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("テーブルを更新できない: %w", err)
	}
	return db, nil
}

// migrate は古いDBファイルに無い列を足す。既存の行の値は列の既定値になる。
func migrate(db *sql.DB) error {
	has, err := hasColumn(db, "transactions", "tax_rate")
	if err != nil {
		return err
	}
	if !has {
		if _, err := db.Exec(`ALTER TABLE transactions ADD COLUMN tax_rate INTEGER NOT NULL DEFAULT 0`); err != nil {
			return err
		}
	}
	return nil
}

// hasColumn はテーブルに指定の列があるかを返す。
func hasColumn(db *sql.DB, table, column string) (bool, error) {
	var n int
	err := db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info(?) WHERE name = ?`, table, column).Scan(&n)
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// ListTransactions は取引を表示順で返す。
// 日付の昇順、同じ日付ならIDの昇順。日付が空の行は末尾に置く。
func ListTransactions(db *sql.DB) ([]Transaction, error) {
	rows, err := db.Query(`SELECT id, date, payee, purpose, unit_price, tax_rate, quantity, note
		FROM transactions ORDER BY date = '', date, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []Transaction{}
	for rows.Next() {
		var t Transaction
		if err := rows.Scan(&t.ID, &t.Date, &t.Payee, &t.Purpose, &t.UnitPrice, &t.TaxRate, &t.Quantity, &t.Note); err != nil {
			return nil, err
		}
		list = append(list, t)
	}
	return list, rows.Err()
}

// AddTransaction は取引を追加し、採番したIDを入れて返す。t.ID は無視する。
func AddTransaction(db *sql.DB, t Transaction) (Transaction, error) {
	res, err := db.Exec(`INSERT INTO transactions (date, payee, purpose, unit_price, tax_rate, quantity, note)
		VALUES (?, ?, ?, ?, ?, ?, ?)`, t.Date, t.Payee, t.Purpose, t.UnitPrice, t.TaxRate, t.Quantity, t.Note)
	if err != nil {
		return Transaction{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Transaction{}, err
	}
	t.ID = id
	return t, nil
}

// UpdateTransaction は t.ID の取引の全項目を t の内容で置き換える。
func UpdateTransaction(db *sql.DB, t Transaction) error {
	res, err := db.Exec(`UPDATE transactions
		SET date = ?, payee = ?, purpose = ?, unit_price = ?, tax_rate = ?, quantity = ?, note = ?
		WHERE id = ?`, t.Date, t.Payee, t.Purpose, t.UnitPrice, t.TaxRate, t.Quantity, t.Note, t.ID)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteTransaction は id の取引を削除する。無ければ ErrNotFound を返す。
func DeleteTransaction(db *sql.DB, id int64) error {
	res, err := db.Exec(`DELETE FROM transactions WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}
