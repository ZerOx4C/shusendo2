package store

import (
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// incomeSchema は収入・収入の分類・収入のピン留めのテーブル。schema の後に作る。
// メンバーは支出と共通の members を使う。
const incomeSchema = `
CREATE TABLE IF NOT EXISTS incomes (
	id            INTEGER PRIMARY KEY AUTOINCREMENT,
	date          TEXT    NOT NULL DEFAULT '',
	source        TEXT    NOT NULL DEFAULT '',
	content       TEXT    NOT NULL DEFAULT '',
	category      TEXT    NOT NULL DEFAULT '',
	amount        INTEGER NOT NULL DEFAULT 0,
	receiver      TEXT    NOT NULL DEFAULT '` + defaultPayerJSON + `',
	attribution   TEXT    NOT NULL DEFAULT '` + defaultBurdenJSON + `',
	note          TEXT    NOT NULL DEFAULT '',
	account_month TEXT    NOT NULL DEFAULT '',
	sort_order    INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS income_categories (
	id          INTEGER PRIMARY KEY AUTOINCREMENT,
	name        TEXT    NOT NULL UNIQUE,
	description TEXT    NOT NULL DEFAULT '',
	sort_order  INTEGER NOT NULL DEFAULT 0,
	icon        TEXT    NOT NULL DEFAULT '',
	fixed       INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS income_pins (
	id       INTEGER PRIMARY KEY AUTOINCREMENT,
	source   TEXT    NOT NULL DEFAULT '',
	content  TEXT    NOT NULL DEFAULT '',
	category TEXT    NOT NULL DEFAULT '',
	UNIQUE (source, content, category)
)`

// Income は収入1件。日付は "YYYY-MM-DD" 形式の文字列(未入力なら空)。
type Income struct {
	ID       int64  `json:"id"`
	Date     string `json:"date"`
	Source   string `json:"source"`   // 収入元
	Content  string `json:"content"`  // 内容
	Category string `json:"category"` // 収入の分類の名前(未設定なら空)
	Amount   int64  `json:"amount"`   // 金額(円)
	// Receiver は受領。取引の立替と同じ形で、未設定は空の配列(家計は使えない)
	Receiver []Share `json:"receiver"`
	// Attribution は帰属。取引の負担と同じ形で、既定は家計のみ(空は不可)
	Attribution []Share `json:"attribution"`
	Note        string  `json:"note"`
	// AccountMonth は計上月("YYYY-MM"、未設定なら空)
	AccountMonth string `json:"accountMonth"`
}

// ErrIncomeNotFound は指定したIDの収入が無いことを表す。
var ErrIncomeNotFound = errors.New("収入が見つからない")

// InvalidIncomeError は収入の内容が不正なことを表す。
type InvalidIncomeError struct {
	Reason string
}

func (e *InvalidIncomeError) Error() string {
	return "収入が不正: " + e.Reason
}

// ValidateIncome は in の計上月と受領・帰属を検証し、省略された値を既定値で埋める。
// 規則は ValidateTransaction と同じ(受領は立替、帰属は負担に当たる)。不正なら InvalidIncomeError を返す。
func ValidateIncome(in *Income) error {
	in.Note = strings.TrimSpace(in.Note)
	if r := checkAccountMonth(in.AccountMonth); r != "" {
		return &InvalidIncomeError{Reason: r}
	}
	if r := normalizeShares(&in.Receiver, &in.Attribution, "受領", "帰属"); r != "" {
		return &InvalidIncomeError{Reason: r}
	}
	return nil
}

// ListIncomes は収入を手動の並び順で返す。並び順の値が同じならIDの昇順。
func ListIncomes(db *sql.DB) ([]Income, error) {
	rows, err := db.Query(`SELECT id, date, source, content, category, amount, receiver, attribution, note, account_month
		FROM incomes ORDER BY sort_order, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []Income{}
	for rows.Next() {
		var in Income
		var receiver, attribution string
		if err := rows.Scan(&in.ID, &in.Date, &in.Source, &in.Content, &in.Category, &in.Amount, &receiver, &attribution, &in.Note, &in.AccountMonth); err != nil {
			return nil, err
		}
		if in.Receiver, in.Attribution, err = unmarshalSharePair(receiver, attribution); err != nil {
			return nil, fmt.Errorf("収入 %d の受領・帰属を読めない: %w", in.ID, err)
		}
		list = append(list, in)
	}
	return list, rows.Err()
}

// AddIncome は収入を追加し、採番したIDを入れて返す。in.ID は無視する。並びは末尾になる。
// 計上月と受領・帰属は ValidateIncome と同じく検証し、省略なら既定値にする。
// 計上月がロック中なら ErrMonthLocked を返し、何も追加しない。
func AddIncome(db *sql.DB, in Income) (Income, error) {
	if err := ValidateIncome(&in); err != nil {
		return Income{}, err
	}
	receiver, attribution, err := marshalSharePair(in.Receiver, in.Attribution)
	if err != nil {
		return Income{}, err
	}
	tx, err := db.Begin()
	if err != nil {
		return Income{}, err
	}
	defer tx.Rollback()
	if err := checkUnlocked(tx, in.AccountMonth); err != nil {
		return Income{}, err
	}
	res, err := tx.Exec(`INSERT INTO incomes (date, source, content, category, amount, receiver, attribution, note, account_month, sort_order)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, (SELECT COALESCE(MAX(sort_order), 0) + 1 FROM incomes))`,
		in.Date, in.Source, in.Content, in.Category, in.Amount, receiver, attribution, in.Note, in.AccountMonth)
	if err != nil {
		return Income{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Income{}, err
	}
	if err := tx.Commit(); err != nil {
		return Income{}, err
	}
	in.ID = id
	return in, nil
}

// UpdateIncome は in.ID の収入の全項目を in の内容で置き換える。並び順は変えない。
// 計上月と受領・帰属は ValidateIncome と同じく検証する。無ければ ErrIncomeNotFound を返す。
// 変更前か変更後の計上月がロック中で、計上月か集計に効く項目(分類・金額・受領・帰属)が
// 変わるなら ErrMonthLocked を返し、何も変えない。読み出しから書き込みまで1つのDBトランザクションで行う。
func UpdateIncome(db *sql.DB, in Income) error {
	if err := ValidateIncome(&in); err != nil {
		return err
	}
	receiver, attribution, err := marshalSharePair(in.Receiver, in.Attribution)
	if err != nil {
		return err
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	old, err := getIncome(tx, in.ID)
	if err != nil {
		return err
	}
	if old.AccountMonth != in.AccountMonth || old.Category != in.Category || old.Amount != in.Amount ||
		!slices.Equal(old.Receiver, in.Receiver) || !slices.Equal(old.Attribution, in.Attribution) {
		if err := checkUnlocked(tx, old.AccountMonth, in.AccountMonth); err != nil {
			return err
		}
	}
	res, err := tx.Exec(`UPDATE incomes
		SET date = ?, source = ?, content = ?, category = ?, amount = ?, receiver = ?, attribution = ?, note = ?, account_month = ?
		WHERE id = ?`, in.Date, in.Source, in.Content, in.Category, in.Amount, receiver, attribution, in.Note, in.AccountMonth, in.ID)
	if err != nil {
		return err
	}
	if err := requireAffected(res, ErrIncomeNotFound); err != nil {
		return err
	}
	return tx.Commit()
}

// getIncome は id の収入を返す。無ければ ErrIncomeNotFound を返す。
func getIncome(db rowQuerier, id int64) (Income, error) {
	var in Income
	var receiver, attribution string
	err := db.QueryRow(`SELECT id, date, source, content, category, amount, receiver, attribution, note, account_month
		FROM incomes WHERE id = ?`, id).Scan(&in.ID, &in.Date, &in.Source, &in.Content, &in.Category, &in.Amount, &receiver, &attribution, &in.Note, &in.AccountMonth)
	if errors.Is(err, sql.ErrNoRows) {
		return Income{}, ErrIncomeNotFound
	}
	if err != nil {
		return Income{}, err
	}
	if in.Receiver, in.Attribution, err = unmarshalSharePair(receiver, attribution); err != nil {
		return Income{}, fmt.Errorf("収入 %d の受領・帰属を読めない: %w", in.ID, err)
	}
	return in, nil
}

// ReorderIncomes は ids の収入を ids の順に並べ替える。規則は ReorderTransactions と同じ。
func ReorderIncomes(db *sql.DB, ids []int64) error {
	return reorderRows(db, "incomes", ids)
}

// DeleteIncome は id の収入を削除する。無ければ ErrIncomeNotFound を返す。
// 計上月がロック中なら ErrMonthLocked を返し、何も消さない。
func DeleteIncome(db *sql.DB, id int64) error {
	return deleteUnlocked(db, "incomes", id, ErrIncomeNotFound)
}

// requireAffected は変わった行が無ければ notFound を返す。
func requireAffected(res sql.Result, notFound error) error {
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return notFound
	}
	return nil
}

// IncomeCategory は収入の分類1件。支出の分類と同じ形。
type IncomeCategory = ExpenseCategory

// InvalidIncomeCategoriesError は収入の分類の一覧の内容が不正なことを表す。
type InvalidIncomeCategoriesError struct {
	Reason string
}

func (e *InvalidIncomeCategoriesError) Error() string {
	return "収入の分類が不正: " + e.Reason
}

// ListIncomeCategories は収入の分類を表示順で返す。
func ListIncomeCategories(db *sql.DB) ([]IncomeCategory, error) {
	rows, err := db.Query(`SELECT id, name, description, icon, fixed FROM income_categories ORDER BY sort_order, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []IncomeCategory{}
	for rows.Next() {
		var c IncomeCategory
		if err := rows.Scan(&c.ID, &c.Name, &c.Description, &c.Icon, &c.Fixed); err != nil {
			return nil, err
		}
		list = append(list, c)
	}
	return list, rows.Err()
}

// ReplaceIncomeCategories は収入の分類の一覧全体を list で置き換え、置き換え後の一覧を返す。
// 規則は ReplaceExpenseCategories と同じで、名前を変えた分類は収入の分類の値を新しい名前に置き換える。
// 不正な内容は InvalidIncomeCategoriesError を返す。
func ReplaceIncomeCategories(db *sql.DB, list []IncomeCategory) ([]IncomeCategory, error) {
	invalid := func(reason string) error { return &InvalidIncomeCategoriesError{Reason: reason} }
	if err := replaceCategories(db, "income_categories", "incomes", list, invalid); err != nil {
		return nil, err
	}
	return ListIncomeCategories(db)
}

// ErrIncomePinNotFound は指定したIDの収入のピン留めが無いことを表す。
var ErrIncomePinNotFound = errors.New("収入のピン留めが見つからない")

// ErrEmptyIncomePin は収入元・内容・分類がすべて空の組をピン留めしようとしたことを表す。
var ErrEmptyIncomePin = errors.New("収入元・内容・分類がすべて空の組はピン留めできない")

// IncomePin はピン留めした収入の「収入元、内容、分類」の組。
type IncomePin struct {
	ID       int64  `json:"id"`
	Source   string `json:"source"`
	Content  string `json:"content"`
	Category string `json:"category"`
}

// ListIncomePins は収入のピン留めをIDの昇順で返す。
func ListIncomePins(db *sql.DB) ([]IncomePin, error) {
	rows, err := db.Query(`SELECT id, source, content, category FROM income_pins ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []IncomePin{}
	for rows.Next() {
		var p IncomePin
		if err := rows.Scan(&p.ID, &p.Source, &p.Content, &p.Category); err != nil {
			return nil, err
		}
		list = append(list, p)
	}
	return list, rows.Err()
}

// AddIncomePin は組をピン留めし、IDを入れて返す。規則は AddPin と同じ。
// すべて空なら ErrEmptyIncomePin を返す。
func AddIncomePin(db *sql.DB, p IncomePin) (pin IncomePin, created bool, err error) {
	p.Source = strings.TrimSpace(p.Source)
	p.Content = strings.TrimSpace(p.Content)
	p.Category = strings.TrimSpace(p.Category)
	if p.Source == "" && p.Content == "" && p.Category == "" {
		return IncomePin{}, false, ErrEmptyIncomePin
	}
	res, err := db.Exec(`INSERT OR IGNORE INTO income_pins (source, content, category) VALUES (?, ?, ?)`,
		p.Source, p.Content, p.Category)
	if err != nil {
		return IncomePin{}, false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return IncomePin{}, false, err
	}
	err = db.QueryRow(`SELECT id FROM income_pins WHERE source = ? AND content = ? AND category = ?`,
		p.Source, p.Content, p.Category).Scan(&p.ID)
	if err != nil {
		return IncomePin{}, false, err
	}
	return p, n > 0, nil
}

// DeleteIncomePin は id の収入のピン留めを削除する。無ければ ErrIncomePinNotFound を返す。
func DeleteIncomePin(db *sql.DB, id int64) error {
	res, err := db.Exec(`DELETE FROM income_pins WHERE id = ?`, id)
	if err != nil {
		return err
	}
	return requireAffected(res, ErrIncomePinNotFound)
}
