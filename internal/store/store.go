// Package store はSQLiteの接続と取引データの読み書きを扱う。
package store

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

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
	quantity   INTEGER NOT NULL DEFAULT 1,
	note       TEXT    NOT NULL DEFAULT '',
	category   TEXT    NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS categories (
	id          INTEGER PRIMARY KEY AUTOINCREMENT,
	name        TEXT    NOT NULL UNIQUE,
	description TEXT    NOT NULL DEFAULT '',
	sort_order  INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS members (
	id         INTEGER PRIMARY KEY AUTOINCREMENT,
	name       TEXT    NOT NULL UNIQUE,
	sort_order INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS pins (
	id       INTEGER PRIMARY KEY AUTOINCREMENT,
	payee    TEXT    NOT NULL DEFAULT '',
	purpose  TEXT    NOT NULL DEFAULT '',
	category TEXT    NOT NULL DEFAULT '',
	UNIQUE (payee, purpose, category)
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
	Category  string `json:"category"` // 分類の名前(未設定なら空)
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

// migrate は古いDBファイルに無い列を足し(既存の行の値は列の既定値になる)、件数が0の取引を1にする。
func migrate(db *sql.DB) error {
	columns := []struct{ name, def string }{
		{"tax_rate", "INTEGER NOT NULL DEFAULT 0"},
		{"category", "TEXT NOT NULL DEFAULT ''"},
	}
	for _, c := range columns {
		has, err := hasColumn(db, "transactions", c.name)
		if err != nil {
			return err
		}
		if !has {
			if _, err := db.Exec(`ALTER TABLE transactions ADD COLUMN ` + c.name + ` ` + c.def); err != nil {
				return err
			}
		}
	}
	// 件数の下限は1。0以下の取引は1に直す
	if _, err := db.Exec(`UPDATE transactions SET quantity = 1 WHERE quantity < 1`); err != nil {
		return err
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
	rows, err := db.Query(`SELECT id, date, payee, purpose, unit_price, tax_rate, quantity, note, category
		FROM transactions ORDER BY date = '', date, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []Transaction{}
	for rows.Next() {
		var t Transaction
		if err := rows.Scan(&t.ID, &t.Date, &t.Payee, &t.Purpose, &t.UnitPrice, &t.TaxRate, &t.Quantity, &t.Note, &t.Category); err != nil {
			return nil, err
		}
		list = append(list, t)
	}
	return list, rows.Err()
}

// AddTransaction は取引を追加し、採番したIDを入れて返す。t.ID は無視する。
func AddTransaction(db *sql.DB, t Transaction) (Transaction, error) {
	res, err := db.Exec(`INSERT INTO transactions (date, payee, purpose, unit_price, tax_rate, quantity, note, category)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, t.Date, t.Payee, t.Purpose, t.UnitPrice, t.TaxRate, t.Quantity, t.Note, t.Category)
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
		SET date = ?, payee = ?, purpose = ?, unit_price = ?, tax_rate = ?, quantity = ?, note = ?, category = ?
		WHERE id = ?`, t.Date, t.Payee, t.Purpose, t.UnitPrice, t.TaxRate, t.Quantity, t.Note, t.Category, t.ID)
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

// Category は分類1件。表示順は一覧の並び順で表す。
type Category struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

// InvalidCategoriesError は分類の一覧の内容が不正なことを表す。
type InvalidCategoriesError struct {
	Reason string
}

func (e *InvalidCategoriesError) Error() string {
	return "分類が不正: " + e.Reason
}

// ListCategories は分類を表示順で返す。
func ListCategories(db *sql.DB) ([]Category, error) {
	rows, err := db.Query(`SELECT id, name, description FROM categories ORDER BY sort_order, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []Category{}
	for rows.Next() {
		var c Category
		if err := rows.Scan(&c.ID, &c.Name, &c.Description); err != nil {
			return nil, err
		}
		list = append(list, c)
	}
	return list, rows.Err()
}

// ReplaceCategories は分類の一覧全体を list で置き換え、置き換え後の一覧を返す。
// list の並び順が表示順になる。ID が 0 の分類は新規、既存のIDは同じ分類の更新として扱い、
// list に無い既存の分類は削除する。名前は前後の空白を除き、空や重複は
// InvalidCategoriesError を返す。存在しないIDも同じエラーにする。
// 名前を変えた分類は、旧名を使っている取引の分類を新しい名前に置き換える。
// 削除した分類を使っている取引はそのままにする。全体を1つのDBトランザクションで行う。
func ReplaceCategories(db *sql.DB, list []Category) ([]Category, error) {
	names := map[string]bool{}
	ids := map[int64]bool{}
	for i := range list {
		list[i].Name = strings.TrimSpace(list[i].Name)
		c := list[i]
		if c.Name == "" {
			return nil, &InvalidCategoriesError{Reason: "名前が空の分類がある"}
		}
		if names[c.Name] {
			return nil, &InvalidCategoriesError{Reason: "名前が重複している: " + c.Name}
		}
		names[c.Name] = true
		if c.ID != 0 {
			if ids[c.ID] {
				return nil, &InvalidCategoriesError{Reason: fmt.Sprintf("IDが重複している: %d", c.ID)}
			}
			ids[c.ID] = true
		}
	}

	tx, err := db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	oldNames := map[int64]string{}
	rows, err := tx.Query(`SELECT id, name FROM categories`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id int64
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			rows.Close()
			return nil, err
		}
		oldNames[id] = name
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// 旧名→新名。入れ替え(A→B、B→A)でも崩れないよう1つのUPDATEでまとめて置き換える。
	var cases []string
	var args []any
	var olds []any
	for _, c := range list {
		if c.ID == 0 {
			continue
		}
		old, ok := oldNames[c.ID]
		if !ok {
			return nil, &InvalidCategoriesError{Reason: fmt.Sprintf("存在しないID: %d", c.ID)}
		}
		if old != c.Name {
			cases = append(cases, "WHEN ? THEN ?")
			args = append(args, old, c.Name)
			olds = append(olds, old)
		}
	}
	if len(cases) > 0 {
		q := `UPDATE transactions SET category = CASE category ` + strings.Join(cases, " ") +
			` END WHERE category IN (?` + strings.Repeat(", ?", len(olds)-1) + `)`
		if _, err := tx.Exec(q, append(args, olds...)...); err != nil {
			return nil, err
		}
	}

	// 名前の一意制約に入れ替えで引っかからないよう、全部消してから入れ直す。
	if _, err := tx.Exec(`DELETE FROM categories`); err != nil {
		return nil, err
	}
	for i, c := range list {
		var id any
		if c.ID != 0 {
			id = c.ID
		}
		if _, err := tx.Exec(`INSERT INTO categories (id, name, description, sort_order) VALUES (?, ?, ?, ?)`,
			id, c.Name, c.Description, i); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return ListCategories(db)
}

// ErrPinNotFound は指定したIDのピン留めが無いことを表す。
var ErrPinNotFound = errors.New("ピン留めが見つからない")

// ErrEmptyPin は取引先・用途・分類がすべて空の組をピン留めしようとしたことを表す。
var ErrEmptyPin = errors.New("取引先・用途・分類がすべて空の組はピン留めできない")

// Pin はピン留めした「取引先、用途、分類」の組。
type Pin struct {
	ID       int64  `json:"id"`
	Payee    string `json:"payee"`
	Purpose  string `json:"purpose"`
	Category string `json:"category"`
}

// ListPins はピン留めをIDの昇順で返す。
func ListPins(db *sql.DB) ([]Pin, error) {
	rows, err := db.Query(`SELECT id, payee, purpose, category FROM pins ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []Pin{}
	for rows.Next() {
		var p Pin
		if err := rows.Scan(&p.ID, &p.Payee, &p.Purpose, &p.Category); err != nil {
			return nil, err
		}
		list = append(list, p)
	}
	return list, rows.Err()
}

// AddPin は組をピン留めし、IDを入れて返す。各項目は前後の空白を除いて保存する。
// 同じ組が既にあれば追加せずにそれを返し、created は false になる。
// すべて空なら ErrEmptyPin を返す。p.ID は無視する。
func AddPin(db *sql.DB, p Pin) (pin Pin, created bool, err error) {
	p.Payee = strings.TrimSpace(p.Payee)
	p.Purpose = strings.TrimSpace(p.Purpose)
	p.Category = strings.TrimSpace(p.Category)
	if p.Payee == "" && p.Purpose == "" && p.Category == "" {
		return Pin{}, false, ErrEmptyPin
	}
	res, err := db.Exec(`INSERT OR IGNORE INTO pins (payee, purpose, category) VALUES (?, ?, ?)`,
		p.Payee, p.Purpose, p.Category)
	if err != nil {
		return Pin{}, false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return Pin{}, false, err
	}
	err = db.QueryRow(`SELECT id FROM pins WHERE payee = ? AND purpose = ? AND category = ?`,
		p.Payee, p.Purpose, p.Category).Scan(&p.ID)
	if err != nil {
		return Pin{}, false, err
	}
	return p, n > 0, nil
}

// DeletePin は id のピン留めを削除する。無ければ ErrPinNotFound を返す。
func DeletePin(db *sql.DB, id int64) error {
	res, err := db.Exec(`DELETE FROM pins WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrPinNotFound
	}
	return nil
}

// Member はメンバー1件。表示順は一覧の並び順で表す。取引からは id で参照する。
type Member struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// InvalidMembersError はメンバーの一覧の内容が不正なことを表す。
type InvalidMembersError struct {
	Reason string
}

func (e *InvalidMembersError) Error() string {
	return "メンバーが不正: " + e.Reason
}

// ListMembers はメンバーを表示順で返す。
func ListMembers(db *sql.DB) ([]Member, error) {
	rows, err := db.Query(`SELECT id, name FROM members ORDER BY sort_order, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []Member{}
	for rows.Next() {
		var m Member
		if err := rows.Scan(&m.ID, &m.Name); err != nil {
			return nil, err
		}
		list = append(list, m)
	}
	return list, rows.Err()
}

// ReplaceMembers はメンバーの一覧全体を list で置き換え、置き換え後の一覧を返す。
// list の並び順が表示順になる。ID が 0 のメンバーは新規、既存のIDは同じメンバーの更新として扱い、
// list に無い既存のメンバーは削除する。名前は前後の空白を除き、空や重複、
// IDの重複、存在しないIDは InvalidMembersError を返す。
func ReplaceMembers(db *sql.DB, list []Member) ([]Member, error) {
	names := map[string]bool{}
	ids := map[int64]bool{}
	for i := range list {
		list[i].Name = strings.TrimSpace(list[i].Name)
		m := list[i]
		if m.Name == "" {
			return nil, &InvalidMembersError{Reason: "名前が空のメンバーがいる"}
		}
		if names[m.Name] {
			return nil, &InvalidMembersError{Reason: "名前が重複している: " + m.Name}
		}
		names[m.Name] = true
		if m.ID != 0 {
			if ids[m.ID] {
				return nil, &InvalidMembersError{Reason: fmt.Sprintf("IDが重複している: %d", m.ID)}
			}
			ids[m.ID] = true
		}
	}

	tx, err := db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	existing := map[int64]bool{}
	rows, err := tx.Query(`SELECT id FROM members`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		existing[id] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, m := range list {
		if m.ID != 0 && !existing[m.ID] {
			return nil, &InvalidMembersError{Reason: fmt.Sprintf("存在しないID: %d", m.ID)}
		}
	}

	// 名前の一意制約に入れ替えで引っかからないよう、全部消してから入れ直す。
	if _, err := tx.Exec(`DELETE FROM members`); err != nil {
		return nil, err
	}
	for i, m := range list {
		var id any
		if m.ID != 0 {
			id = m.ID
		}
		if _, err := tx.Exec(`INSERT INTO members (id, name, sort_order) VALUES (?, ?, ?)`, id, m.Name, i); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return ListMembers(db)
}
