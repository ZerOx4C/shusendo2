// Package store はSQLiteの接続と取引データの読み書きを扱う。
package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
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
	category   TEXT    NOT NULL DEFAULT '',
	payer      TEXT    NOT NULL DEFAULT '` + defaultPayerJSON + `',
	burden     TEXT    NOT NULL DEFAULT '` + defaultBurdenJSON + `',
	account_month TEXT NOT NULL DEFAULT '',
	sort_order INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS expense_categories (
	id          INTEGER PRIMARY KEY AUTOINCREMENT,
	name        TEXT    NOT NULL UNIQUE,
	description TEXT    NOT NULL DEFAULT '',
	sort_order  INTEGER NOT NULL DEFAULT 0,
	icon        TEXT    NOT NULL DEFAULT '',
	fixed       INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS members (
	id         INTEGER PRIMARY KEY AUTOINCREMENT,
	name         TEXT    NOT NULL UNIQUE,
	sort_order   INTEGER NOT NULL DEFAULT 0,
	icon         BLOB,
	icon_type    TEXT    NOT NULL DEFAULT '',
	icon_version INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS pins (
	id       INTEGER PRIMARY KEY AUTOINCREMENT,
	payee    TEXT    NOT NULL DEFAULT '',
	purpose  TEXT    NOT NULL DEFAULT '',
	category TEXT    NOT NULL DEFAULT '',
	UNIQUE (payee, purpose, category)
);
CREATE TABLE IF NOT EXISTS month_states (
	month TEXT PRIMARY KEY,
	state TEXT NOT NULL
)`

// Transaction は取引1件。日付は "YYYY-MM-DD" 形式の文字列(未入力なら空)。
type Transaction struct {
	ID        int64   `json:"id"`
	Date      string  `json:"date"`
	Payee     string  `json:"payee"`
	Purpose   string  `json:"purpose"`
	UnitPrice int64   `json:"unitPrice"`
	TaxRate   int64   `json:"taxRate"` // 消費税率(%)。総額の計算には使わない
	Quantity  int64   `json:"quantity"`
	Note      string  `json:"note"`
	Category  string  `json:"category"` // 分類の名前(未設定なら空)
	Payer     []Share `json:"payer"`    // 立替。未設定は空の配列
	Burden    []Share `json:"burden"`   // 負担。既定は家計のみ
	// AccountMonth は計上月("YYYY-MM"、未設定なら空)。画面で月の表示を絞り込むのに使う
	AccountMonth string `json:"accountMonth"`
}

// HouseholdID は負担で「家計」を表す memberId。メンバーのIDは1から採番されるため重ならない。
const HouseholdID = 0

// Share は立替・負担の1件。按分は同じ配列内の重みの割合で求める(合計は自由)。
type Share struct {
	MemberID int64 `json:"memberId"`
	Weight   int64 `json:"weight"`
}

// 立替・負担の列の既定値(JSON文字列)。古いDBに列を足すときも既存の行にこの値が入る。
const (
	defaultPayerJSON  = `[]`
	defaultBurdenJSON = `[{"memberId":0,"weight":1}]`
)

// InvalidTransactionError は取引の内容が不正なことを表す。
type InvalidTransactionError struct {
	Reason string
}

func (e *InvalidTransactionError) Error() string {
	return "取引が不正: " + e.Reason
}

// normalizeShares は立替・負担(収入では受領・帰属)の組を検証し、省略(nil)を既定値にする。
// 渡す側(立替・受領)は省略・空の配列とも未設定(空の配列)、按分する側(負担・帰属)は省略なら家計のみ。
// 重みが0以下、同じメンバーの重複、負のID、渡す側の家計、按分する側が空なら、理由を返す(正しければ空文字)。
// メンバーが存在するかは確かめない(削除済みメンバーのIDが残った行も保存し直せるように)。
func normalizeShares(giver, split *[]Share, giverLabel, splitLabel string) string {
	if *giver == nil {
		*giver = []Share{}
	}
	if *split == nil {
		*split = []Share{{MemberID: HouseholdID, Weight: 1}}
	}
	if len(*split) == 0 {
		return splitLabel + "が空"
	}
	if r := checkShares(giverLabel, *giver, false); r != "" {
		return r
	}
	return checkShares(splitLabel, *split, true)
}

func checkShares(label string, list []Share, allowHousehold bool) string {
	seen := map[int64]bool{}
	for _, s := range list {
		if s.MemberID < 0 || (!allowHousehold && s.MemberID == HouseholdID) {
			return fmt.Sprintf("%sのメンバーIDが不正: %d", label, s.MemberID)
		}
		if s.Weight <= 0 {
			return fmt.Sprintf("%sの重みが0以下: %d", label, s.Weight)
		}
		if seen[s.MemberID] {
			return fmt.Sprintf("%sのメンバーが重複している: %d", label, s.MemberID)
		}
		seen[s.MemberID] = true
	}
	return ""
}

// checkAccountMonth は計上月が空か "YYYY-MM" かを確かめ、不正なら理由を返す(正しければ空文字)。
func checkAccountMonth(m string) string {
	if m != "" && !accountMonthPattern.MatchString(m) {
		return "計上月の形式が不正: " + m
	}
	return ""
}

// accountMonthPattern は計上月の形式(YYYY-MM)。
var accountMonthPattern = regexp.MustCompile(`^\d{4}-(0[1-9]|1[0-2])$`)

// ValidateTransaction は t の計上月と立替・負担を検証し、省略された値を既定値で埋める。
// 計上月は空か "YYYY-MM" でなければ InvalidTransactionError を返す。
func ValidateTransaction(t *Transaction) error {
	t.Note = strings.TrimSpace(t.Note)
	if r := checkAccountMonth(t.AccountMonth); r != "" {
		return &InvalidTransactionError{Reason: r}
	}
	if r := normalizeShares(&t.Payer, &t.Burden, "立替", "負担"); r != "" {
		return &InvalidTransactionError{Reason: r}
	}
	return nil
}

func marshalShares(t Transaction) (payer, burden string, err error) {
	return marshalSharePair(t.Payer, t.Burden)
}

// marshalSharePair は立替・負担(受領・帰属)の組をDBに保存するJSON文字列にする。
func marshalSharePair(giver, split []Share) (string, string, error) {
	g, err := json.Marshal(giver)
	if err != nil {
		return "", "", err
	}
	sp, err := json.Marshal(split)
	if err != nil {
		return "", "", err
	}
	return string(g), string(sp), nil
}

// unmarshalSharePair はDBのJSON文字列を立替・負担(受領・帰属)の組に戻す。null は空の配列にする。
func unmarshalSharePair(giverJSON, splitJSON string) (giver, split []Share, err error) {
	if err := json.Unmarshal([]byte(giverJSON), &giver); err != nil {
		return nil, nil, err
	}
	if err := json.Unmarshal([]byte(splitJSON), &split); err != nil {
		return nil, nil, err
	}
	if giver == nil {
		giver = []Share{}
	}
	if split == nil {
		split = []Share{}
	}
	return giver, split, nil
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
	if err := renameTables(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("テーブルの名前を変えられない: %w", err)
	}
	if _, err := db.Exec(schema + ";" + incomeSchema); err != nil {
		db.Close()
		return nil, fmt.Errorf("テーブルを作れない: %w", err)
	}
	if err := migrate(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("テーブルを更新できない: %w", err)
	}
	return db, nil
}

// renamedTables は旧名→新名のテーブル名。古いDBファイルのテーブルを新しい名前に移す。
var renamedTables = []struct{ old, new string }{
	{"categories", "expense_categories"}, // 支出の分類(収入の分類と区別するため改名)
}

// renameTables は古いDBファイルのテーブルを ALTER TABLE ... RENAME TO で新しい名前に変え、データを保ったまま移す。
// schema で新しい名前の空のテーブルが先に作られないよう、schema より前に呼ぶ。
// 新しい名前のテーブルが既にあるときは何もしない。
func renameTables(db *sql.DB) error {
	for _, r := range renamedTables {
		hasOld, err := hasTable(db, r.old)
		if err != nil {
			return err
		}
		hasNew, err := hasTable(db, r.new)
		if err != nil {
			return err
		}
		if hasOld && !hasNew {
			if _, err := db.Exec(`ALTER TABLE ` + r.old + ` RENAME TO ` + r.new); err != nil {
				return err
			}
		}
	}
	return nil
}

// hasTable は table という名前のテーブルがあるかを返す。
func hasTable(db *sql.DB, table string) (bool, error) {
	var n int
	err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?`, table).Scan(&n)
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// migrate は古いDBファイルに無い列を足し(既存の行の値は列の既定値になる)、件数が0の取引を1にする。
// 計上月の列を足したときは、既存の行に日付の年月を入れる(日付が空なら空のまま)。
// 手動の並び順の列を足したときは、既存の行に以前の表示順(日付の昇順、空は末尾、同じならID順)で連番を入れる。
func migrate(db *sql.DB) error {
	hasAccountMonth, err := hasColumn(db, "transactions", "account_month")
	if err != nil {
		return err
	}
	hasSortOrder, err := hasColumn(db, "transactions", "sort_order")
	if err != nil {
		return err
	}
	columns := []struct{ name, def string }{
		{"tax_rate", "INTEGER NOT NULL DEFAULT 0"},
		{"category", "TEXT NOT NULL DEFAULT ''"},
		{"payer", "TEXT NOT NULL DEFAULT '" + defaultPayerJSON + "'"},
		{"burden", "TEXT NOT NULL DEFAULT '" + defaultBurdenJSON + "'"},
		{"account_month", "TEXT NOT NULL DEFAULT ''"},
		{"sort_order", "INTEGER NOT NULL DEFAULT 0"},
	}
	if err := addColumns(db, "transactions", columns); err != nil {
		return err
	}
	if !hasAccountMonth {
		if _, err := db.Exec(`UPDATE transactions SET account_month = substr(date, 1, 7) WHERE date <> ''`); err != nil {
			return err
		}
	}
	if !hasSortOrder {
		if _, err := db.Exec(`UPDATE transactions SET sort_order = (
			SELECT r.n FROM (SELECT id, ROW_NUMBER() OVER (ORDER BY date = '', date, id) AS n FROM transactions) r
			WHERE r.id = transactions.id)`); err != nil {
			return err
		}
	}
	// 支出の分類のアイコン名。既存の分類はアイコンなし(空文字)になる
	if err := addColumns(db, "expense_categories", []struct{ name, def string }{{"icon", "TEXT NOT NULL DEFAULT ''"}}); err != nil {
		return err
	}
	// 支出・収入の分類の固定かどうか。既存の分類は固定でない(0)になる
	for _, table := range []string{"expense_categories", "income_categories"} {
		if err := addColumns(db, table, []struct{ name, def string }{{"fixed", "INTEGER NOT NULL DEFAULT 0"}}); err != nil {
			return err
		}
	}
	// メンバーのアイコン。既存のメンバーはアイコン未設定(NULL)になる
	memberColumns := []struct{ name, def string }{
		{"icon", "BLOB"},
		{"icon_type", "TEXT NOT NULL DEFAULT ''"},
		{"icon_version", "INTEGER NOT NULL DEFAULT 0"},
	}
	if err := addColumns(db, "members", memberColumns); err != nil {
		return err
	}
	// 件数の下限は1。0以下の取引は1に直す
	if _, err := db.Exec(`UPDATE transactions SET quantity = 1 WHERE quantity < 1`); err != nil {
		return err
	}
	return nil
}

// addColumns は table に無い列を ALTER TABLE ... ADD COLUMN で足す。
func addColumns(db *sql.DB, table string, columns []struct{ name, def string }) error {
	for _, c := range columns {
		has, err := hasColumn(db, table, c.name)
		if err != nil {
			return err
		}
		if !has {
			if _, err := db.Exec(`ALTER TABLE ` + table + ` ADD COLUMN ` + c.name + ` ` + c.def); err != nil {
				return err
			}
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

// ListTransactions は取引を手動の並び順で返す。並び順の値が同じならIDの昇順。
func ListTransactions(db *sql.DB) ([]Transaction, error) {
	rows, err := db.Query(`SELECT id, date, payee, purpose, unit_price, tax_rate, quantity, note, category, payer, burden, account_month
		FROM transactions ORDER BY sort_order, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []Transaction{}
	for rows.Next() {
		var t Transaction
		var payer, burden string
		if err := rows.Scan(&t.ID, &t.Date, &t.Payee, &t.Purpose, &t.UnitPrice, &t.TaxRate, &t.Quantity, &t.Note, &t.Category, &payer, &burden, &t.AccountMonth); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(payer), &t.Payer); err != nil {
			return nil, fmt.Errorf("取引 %d の立替を読めない: %w", t.ID, err)
		}
		if err := json.Unmarshal([]byte(burden), &t.Burden); err != nil {
			return nil, fmt.Errorf("取引 %d の負担を読めない: %w", t.ID, err)
		}
		if t.Payer == nil {
			t.Payer = []Share{}
		}
		if t.Burden == nil {
			t.Burden = []Share{}
		}
		list = append(list, t)
	}
	return list, rows.Err()
}

// maxRecentPurposes は RecentPurposes が返す数の上限。LLMに渡しても文脈の長さに収まる数にする。
const maxRecentPurposes = 300

// RecentPurposes は過去に買ったものの用途を、重複を除いて新しい順に返す。割引と消費税は除く。
func RecentPurposes(db *sql.DB) ([]string, error) {
	rows, err := db.Query(`SELECT purpose FROM transactions
		WHERE purpose NOT IN ('', '消費税') AND unit_price > 0
		GROUP BY purpose ORDER BY MAX(date) DESC, MAX(id) DESC LIMIT ?`, maxRecentPurposes)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		list = append(list, p)
	}
	return list, rows.Err()
}

// nextSortOrder は既存の最大値より1つ後ろの並び順を求める式。追加した取引を末尾に置くのに使う。
const nextSortOrder = `(SELECT COALESCE(MAX(sort_order), 0) + 1 FROM transactions)`

// AddTransaction は取引を追加し、採番したIDを入れて返す。t.ID は無視する。並びは末尾になる。
// 計上月と立替・負担は ValidateTransaction と同じく検証し、省略なら既定値にする。
// 計上月がロック中なら ErrMonthLocked を返し、何も追加しない。
func AddTransaction(db *sql.DB, t Transaction) (Transaction, error) {
	if err := ValidateTransaction(&t); err != nil {
		return Transaction{}, err
	}
	payer, burden, err := marshalShares(t)
	if err != nil {
		return Transaction{}, err
	}
	tx, err := db.Begin()
	if err != nil {
		return Transaction{}, err
	}
	defer tx.Rollback()
	if err := checkUnlocked(tx, t.AccountMonth); err != nil {
		return Transaction{}, err
	}
	res, err := tx.Exec(`INSERT INTO transactions (date, payee, purpose, unit_price, tax_rate, quantity, note, category, payer, burden, account_month, sort_order)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, `+nextSortOrder+`)`, t.Date, t.Payee, t.Purpose, t.UnitPrice, t.TaxRate, t.Quantity, t.Note, t.Category, payer, burden, t.AccountMonth)
	if err != nil {
		return Transaction{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Transaction{}, err
	}
	if err := tx.Commit(); err != nil {
		return Transaction{}, err
	}
	t.ID = id
	return t, nil
}

// AddTransactions は取引をまとめて追加し、採番したIDを入れた取引を list と同じ順で返す。
// 並びは末尾に list の順で置く。
// 各要素は AddTransaction と同じく検証する。1件でも不正か計上月がロック中なら何も追加しない。
// 全体を1つのDBトランザクションで行う。
func AddTransactions(db *sql.DB, list []Transaction) ([]Transaction, error) {
	out := make([]Transaction, len(list))
	copy(out, list)
	payers := make([]string, len(out))
	burdens := make([]string, len(out))
	for i := range out {
		if err := ValidateTransaction(&out[i]); err != nil {
			return nil, err
		}
		var err error
		payers[i], burdens[i], err = marshalShares(out[i])
		if err != nil {
			return nil, err
		}
	}
	tx, err := db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	for i := range out {
		if err := checkUnlocked(tx, out[i].AccountMonth); err != nil {
			return nil, err
		}
	}
	for i := range out {
		t := &out[i]
		res, err := tx.Exec(`INSERT INTO transactions (date, payee, purpose, unit_price, tax_rate, quantity, note, category, payer, burden, account_month, sort_order)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, `+nextSortOrder+`)`, t.Date, t.Payee, t.Purpose, t.UnitPrice, t.TaxRate, t.Quantity, t.Note, t.Category, payers[i], burdens[i], t.AccountMonth)
		if err != nil {
			return nil, err
		}
		if t.ID, err = res.LastInsertId(); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return out, nil
}

// UpdateTransaction は t.ID の取引の全項目を t の内容で置き換える。並び順は変えない。
// 計上月と立替・負担は ValidateTransaction と同じく検証し、省略なら既定値にする。
// 変更前か変更後の計上月がロック中で、計上月か集計に効く項目(分類・単価・件数・立替・負担)が
// 変わるなら ErrMonthLocked を返し、何も変えない。読み出しから書き込みまで1つのDBトランザクションで行う。
func UpdateTransaction(db *sql.DB, t Transaction) error {
	if err := ValidateTransaction(&t); err != nil {
		return err
	}
	payer, burden, err := marshalShares(t)
	if err != nil {
		return err
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	old, err := getTransaction(tx, t.ID)
	if err != nil {
		return err
	}
	if old.AccountMonth != t.AccountMonth || old.Category != t.Category || old.UnitPrice != t.UnitPrice ||
		old.Quantity != t.Quantity || !slices.Equal(old.Payer, t.Payer) || !slices.Equal(old.Burden, t.Burden) {
		if err := checkUnlocked(tx, old.AccountMonth, t.AccountMonth); err != nil {
			return err
		}
	}
	res, err := tx.Exec(`UPDATE transactions
		SET date = ?, payee = ?, purpose = ?, unit_price = ?, tax_rate = ?, quantity = ?, note = ?, category = ?, payer = ?, burden = ?, account_month = ?
		WHERE id = ?`, t.Date, t.Payee, t.Purpose, t.UnitPrice, t.TaxRate, t.Quantity, t.Note, t.Category, payer, burden, t.AccountMonth, t.ID)
	if err != nil {
		return err
	}
	if err := requireAffected(res, ErrNotFound); err != nil {
		return err
	}
	return tx.Commit()
}

// getTransaction は id の取引を返す。無ければ ErrNotFound を返す。
func getTransaction(db rowQuerier, id int64) (Transaction, error) {
	var t Transaction
	var payer, burden string
	err := db.QueryRow(`SELECT id, date, payee, purpose, unit_price, tax_rate, quantity, note, category, payer, burden, account_month
		FROM transactions WHERE id = ?`, id).Scan(&t.ID, &t.Date, &t.Payee, &t.Purpose, &t.UnitPrice, &t.TaxRate, &t.Quantity, &t.Note, &t.Category, &payer, &burden, &t.AccountMonth)
	if errors.Is(err, sql.ErrNoRows) {
		return Transaction{}, ErrNotFound
	}
	if err != nil {
		return Transaction{}, err
	}
	if t.Payer, t.Burden, err = unmarshalSharePair(payer, burden); err != nil {
		return Transaction{}, fmt.Errorf("取引 %d の立替・負担を読めない: %w", t.ID, err)
	}
	return t, nil
}

// InvalidOrderError は並べ替えの指定が不正なことを表す。
type InvalidOrderError struct {
	Reason string
}

func (e *InvalidOrderError) Error() string {
	return "並び順の指定が不正: " + e.Reason
}

// ReorderTransactions は ids の取引を ids の順に並べ替える。
// ids の取引が今持っている並び順の値を小さい順に ids の順で配り直すので、ids に無い取引の位置は変わらない。
// IDの重複や存在しないIDは InvalidOrderError を返し、何も変えない。全体を1つのDBトランザクションで行う。
func ReorderTransactions(db *sql.DB, ids []int64) error {
	return reorderRows(db, "transactions", ids)
}

// reorderRows は table の行を ids の順に並べ替える(ReorderTransactions と同じ規則)。
func reorderRows(db *sql.DB, table string, ids []int64) error {
	seen := map[int64]bool{}
	for _, id := range ids {
		if seen[id] {
			return &InvalidOrderError{Reason: fmt.Sprintf("IDが重複している: %d", id)}
		}
		seen[id] = true
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	orders := make([]int64, len(ids))
	for i, id := range ids {
		err := tx.QueryRow(`SELECT sort_order FROM `+table+` WHERE id = ?`, id).Scan(&orders[i])
		if errors.Is(err, sql.ErrNoRows) {
			return &InvalidOrderError{Reason: fmt.Sprintf("存在しないID: %d", id)}
		}
		if err != nil {
			return err
		}
	}
	slices.Sort(orders)
	for i, id := range ids {
		if _, err := tx.Exec(`UPDATE `+table+` SET sort_order = ? WHERE id = ?`, orders[i], id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// DeleteTransaction は id の取引を削除する。無ければ ErrNotFound を返す。
// 計上月がロック中なら ErrMonthLocked を返し、何も消さない。
func DeleteTransaction(db *sql.DB, id int64) error {
	return deleteUnlocked(db, "transactions", id, ErrNotFound)
}

// deleteUnlocked は table の id の行を、計上月がロック中でなければ削除する。
// 無ければ notFound、ロック中なら ErrMonthLocked を返す。1つのDBトランザクションで行う。
func deleteUnlocked(db *sql.DB, table string, id int64, notFound error) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var month string
	err = tx.QueryRow(`SELECT account_month FROM `+table+` WHERE id = ?`, id).Scan(&month)
	if errors.Is(err, sql.ErrNoRows) {
		return notFound
	}
	if err != nil {
		return err
	}
	if err := checkUnlocked(tx, month); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM `+table+` WHERE id = ?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

// ExpenseCategory は支出の分類1件。表示順は一覧の並び順で表す。
type ExpenseCategory struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Icon        string `json:"icon"`  // Tabler Iconsのアイコン名(空ならアイコンなし)
	Fixed       bool   `json:"fixed"` // 固定費・固定収入の分類か
}

// iconNameRe はアイコン名として許す形(空、または英小文字・数字・ハイフンのみ)。
var iconNameRe = regexp.MustCompile(`^[a-z0-9-]*$`)

// InvalidExpenseCategoriesError は支出の分類の一覧の内容が不正なことを表す。
type InvalidExpenseCategoriesError struct {
	Reason string
}

func (e *InvalidExpenseCategoriesError) Error() string {
	return "分類が不正: " + e.Reason
}

// ListExpenseCategories は支出の分類を表示順で返す。
func ListExpenseCategories(db *sql.DB) ([]ExpenseCategory, error) {
	rows, err := db.Query(`SELECT id, name, description, icon, fixed FROM expense_categories ORDER BY sort_order, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []ExpenseCategory{}
	for rows.Next() {
		var c ExpenseCategory
		if err := rows.Scan(&c.ID, &c.Name, &c.Description, &c.Icon, &c.Fixed); err != nil {
			return nil, err
		}
		list = append(list, c)
	}
	return list, rows.Err()
}

// ReplaceExpenseCategories は支出の分類の一覧全体を list で置き換え、置き換え後の一覧を返す。
// list の並び順が表示順になる。ID が 0 の分類は新規、既存のIDは同じ分類の更新として扱い、
// list に無い既存の分類は削除する。名前は前後の空白を除き、空や重複は
// InvalidExpenseCategoriesError を返す。存在しないIDも同じエラーにする。
// 名前を変えた分類は、旧名を使っている取引の分類を新しい名前に置き換える。
// 削除した分類を使っている取引はそのままにする。全体を1つのDBトランザクションで行う。
func ReplaceExpenseCategories(db *sql.DB, list []ExpenseCategory) ([]ExpenseCategory, error) {
	invalid := func(reason string) error { return &InvalidExpenseCategoriesError{Reason: reason} }
	if err := replaceCategories(db, "expense_categories", "transactions", list, invalid); err != nil {
		return nil, err
	}
	return ListExpenseCategories(db)
}

// replaceCategories は分類のテーブル table の一覧全体を list で置き換え、
// 名前を変えた分類は、それを使っている usedBy の行の category 列を新しい名前に置き換える。
// 規則は ReplaceExpenseCategories と同じ。不正な内容は invalid で作ったエラーを返す。
func replaceCategories(db *sql.DB, table, usedBy string, list []ExpenseCategory, invalid func(string) error) error {
	names := map[string]bool{}
	ids := map[int64]bool{}
	for i := range list {
		list[i].Name = strings.TrimSpace(list[i].Name)
		list[i].Icon = strings.TrimSpace(list[i].Icon)
		c := list[i]
		if !iconNameRe.MatchString(c.Icon) {
			return invalid("アイコン名が不正: " + c.Icon)
		}
		if c.Name == "" {
			return invalid("名前が空の分類がある")
		}
		if names[c.Name] {
			return invalid("名前が重複している: " + c.Name)
		}
		names[c.Name] = true
		if c.ID != 0 {
			if ids[c.ID] {
				return invalid(fmt.Sprintf("IDが重複している: %d", c.ID))
			}
			ids[c.ID] = true
		}
	}

	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	oldNames := map[int64]string{}
	rows, err := tx.Query(`SELECT id, name FROM ` + table)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id int64
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			rows.Close()
			return err
		}
		oldNames[id] = name
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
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
			return invalid(fmt.Sprintf("存在しないID: %d", c.ID))
		}
		if old != c.Name {
			cases = append(cases, "WHEN ? THEN ?")
			args = append(args, old, c.Name)
			olds = append(olds, old)
		}
	}
	if len(cases) > 0 {
		q := `UPDATE ` + usedBy + ` SET category = CASE category ` + strings.Join(cases, " ") +
			` END WHERE category IN (?` + strings.Repeat(", ?", len(olds)-1) + `)`
		if _, err := tx.Exec(q, append(args, olds...)...); err != nil {
			return err
		}
	}

	// 名前の一意制約に入れ替えで引っかからないよう、全部消してから入れ直す。
	if _, err := tx.Exec(`DELETE FROM ` + table); err != nil {
		return err
	}
	for i, c := range list {
		var id any
		if c.ID != 0 {
			id = c.ID
		}
		if _, err := tx.Exec(`INSERT INTO `+table+` (id, name, description, sort_order, icon, fixed) VALUES (?, ?, ?, ?, ?, ?)`,
			id, c.Name, c.Description, i, c.Icon, c.Fixed); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ErrPinNotFound は指定したIDのピン留めが無いことを表す。
var ErrPinNotFound = errors.New("ピン留めが見つからない")

// ErrEmptyPin は支出先・内容・分類がすべて空の組をピン留めしようとしたことを表す。
var ErrEmptyPin = errors.New("支出先・内容・分類がすべて空の組はピン留めできない")

// Pin はピン留めした「支出先、内容、分類」の組。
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
	// Icon はアイコン画像のURL(GET /api/members/{id}/icon?v=版)。未設定なら空。置き換えのときは無視する
	Icon string `json:"icon"`
}

// ErrMemberNotFound は指定したIDのメンバーが無いことを表す。
var ErrMemberNotFound = errors.New("メンバーが見つからない")

// ErrIconNotFound はメンバーにアイコンが設定されていないことを表す。
var ErrIconNotFound = errors.New("アイコンが設定されていない")

func iconURL(id, version int64) string {
	return fmt.Sprintf("/api/members/%d/icon?v=%d", id, version)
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
	rows, err := db.Query(`SELECT id, name, icon IS NOT NULL, icon_version FROM members ORDER BY sort_order, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []Member{}
	for rows.Next() {
		var m Member
		var hasIcon bool
		var version int64
		if err := rows.Scan(&m.ID, &m.Name, &hasIcon, &version); err != nil {
			return nil, err
		}
		if hasIcon {
			m.Icon = iconURL(m.ID, version)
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

	// list に無い既存のメンバーを消す。残るメンバーはアイコンを保つため行を消さずに更新する。
	for id := range existing {
		if !ids[id] {
			if _, err := tx.Exec(`DELETE FROM members WHERE id = ?`, id); err != nil {
				return nil, err
			}
		}
	}
	// 名前の一意制約に入れ替えで引っかからないよう、残るメンバーの名前を一旦仮の値にする。
	// 仮の名前は空白で終わるので、前後の空白を除いた正規の名前とは重ならない。
	for id := range ids {
		if _, err := tx.Exec(`UPDATE members SET name = ? WHERE id = ?`, fmt.Sprintf("\x00%d ", id), id); err != nil {
			return nil, err
		}
	}
	for i, m := range list {
		if m.ID != 0 {
			if _, err := tx.Exec(`UPDATE members SET name = ?, sort_order = ? WHERE id = ?`, m.Name, i, m.ID); err != nil {
				return nil, err
			}
			continue
		}
		if _, err := tx.Exec(`INSERT INTO members (name, sort_order) VALUES (?, ?)`, m.Name, i); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return ListMembers(db)
}

// SetMemberIcon はメンバーのアイコン画像を data(形式は contentType)で置き換え、更新後のメンバーを返す。
// 画像の版を1つ進めるので、メンバーの icon のURLが変わる。無いIDは ErrMemberNotFound を返す。
func SetMemberIcon(db *sql.DB, id int64, data []byte, contentType string) (Member, error) {
	res, err := db.Exec(`UPDATE members SET icon = ?, icon_type = ?, icon_version = icon_version + 1 WHERE id = ?`, data, contentType, id)
	if err != nil {
		return Member{}, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return Member{}, err
	}
	if n == 0 {
		return Member{}, ErrMemberNotFound
	}
	m := Member{ID: id}
	var version int64
	if err := db.QueryRow(`SELECT name, icon_version FROM members WHERE id = ?`, id).Scan(&m.Name, &version); err != nil {
		return Member{}, err
	}
	m.Icon = iconURL(id, version)
	return m, nil
}

// MemberIcon はメンバーのアイコン画像とその形式を返す。
// 無いIDは ErrMemberNotFound、アイコン未設定なら ErrIconNotFound を返す。
func MemberIcon(db *sql.DB, id int64) (data []byte, contentType string, err error) {
	var icon []byte
	err = db.QueryRow(`SELECT icon, icon_type FROM members WHERE id = ?`, id).Scan(&icon, &contentType)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", ErrMemberNotFound
	}
	if err != nil {
		return nil, "", err
	}
	if icon == nil {
		return nil, "", ErrIconNotFound
	}
	return icon, contentType, nil
}
