package store

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestOpenCreatesFile(t *testing.T) {
	dir := t.TempDir()
	db, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := os.Stat(filepath.Join(dir, DBFileName)); err != nil {
		t.Fatalf("DBファイルが無い: %v", err)
	}
}

func TestOpenTwice(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < 2; i++ {
		db, err := Open(dir)
		if err != nil {
			t.Fatalf("%d回目: %v", i+1, err)
		}
		db.Close()
	}
}

func TestTransactions(t *testing.T) {
	dir := t.TempDir()
	db, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}

	empty, err := AddTransaction(db, Transaction{})
	if err != nil {
		t.Fatal(err)
	}
	b, err := AddTransaction(db, Transaction{Date: "2026-12-02", Payee: "B"})
	if err != nil {
		t.Fatal(err)
	}
	a, err := AddTransaction(db, Transaction{Date: "2026-12-01", Payee: "A"})
	if err != nil {
		t.Fatal(err)
	}

	want := Transaction{ID: b.ID, Date: "2026-12-02", Payee: "店", Purpose: "食費", UnitPrice: 120, TaxRate: 10, Quantity: 3, Note: "メモ", Category: "食費", Payer: []Share{}, Burden: household()}
	if err := UpdateTransaction(db, want); err != nil {
		t.Fatal(err)
	}
	if err := UpdateTransaction(db, Transaction{ID: 9999}); err != ErrNotFound {
		t.Fatalf("存在しないIDで ErrNotFound にならない: %v", err)
	}
	db.Close()

	// 開き直しても内容が残る
	db, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	list, err := ListTransactions(db)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 3 {
		t.Fatalf("件数が違う: %d", len(list))
	}
	// 追加した順(手動の並び順)。更新しても並びは変わらない
	if list[0].ID != empty.ID || list[1].ID != b.ID || list[2].ID != a.ID {
		t.Fatalf("並び順が違う: %+v", list)
	}
	if !reflect.DeepEqual(list[1], want) {
		t.Fatalf("更新内容が違う: %+v", list[1])
	}
	if list[0].TaxRate != 0 || list[2].TaxRate != 0 {
		t.Fatalf("追加した行の消費税が0でない: %+v", list)
	}
}

// tax_rate 列が無い古いDBを開くと列が足され、既存の行は残って消費税は0になる。
func TestOpenAddsTaxRateColumn(t *testing.T) {
	dir := t.TempDir()
	old, err := sql.Open("sqlite", filepath.Join(dir, DBFileName))
	if err != nil {
		t.Fatal(err)
	}
	_, err = old.Exec(`CREATE TABLE transactions (
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		date       TEXT    NOT NULL DEFAULT '',
		payee      TEXT    NOT NULL DEFAULT '',
		purpose    TEXT    NOT NULL DEFAULT '',
		unit_price INTEGER NOT NULL DEFAULT 0,
		quantity   INTEGER NOT NULL DEFAULT 0,
		note       TEXT    NOT NULL DEFAULT ''
	);
	INSERT INTO transactions (date, payee, purpose, unit_price, quantity, note)
		VALUES ('2026-12-01', '店', '食費', 100, 2, 'メモ')`)
	old.Close()
	if err != nil {
		t.Fatal(err)
	}

	db, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	list, err := ListTransactions(db)
	if err != nil {
		t.Fatal(err)
	}
	want := Transaction{ID: 1, Date: "2026-12-01", Payee: "店", Purpose: "食費", UnitPrice: 100, TaxRate: 0, Quantity: 2, Note: "メモ", Payer: []Share{}, Burden: household(), AccountMonth: "2026-12"}
	if len(list) != 1 || !reflect.DeepEqual(list[0], want) {
		t.Fatalf("既存の行が違う: %+v", list)
	}

	// 足した列に保存できる
	want.TaxRate = 8
	if err := UpdateTransaction(db, want); err != nil {
		t.Fatal(err)
	}
	list, err = ListTransactions(db)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || !reflect.DeepEqual(list[0], want) {
		t.Fatalf("更新内容が違う: %+v", list)
	}
}

func TestDeleteTransaction(t *testing.T) {
	db, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	a, err := AddTransaction(db, Transaction{Payee: "A"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := AddTransaction(db, Transaction{Payee: "B"})
	if err != nil {
		t.Fatal(err)
	}
	if err := DeleteTransaction(db, a.ID); err != nil {
		t.Fatal(err)
	}
	if err := DeleteTransaction(db, a.ID); err != ErrNotFound {
		t.Fatalf("削除済みIDで ErrNotFound にならない: %v", err)
	}
	list, err := ListTransactions(db)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].ID != b.ID {
		t.Fatalf("一覧が違う: %+v", list)
	}
}

// category 列が無い古いDBを開くと列が足され、既存の行の分類は空になる。
func TestOpenAddsCategoryColumn(t *testing.T) {
	dir := t.TempDir()
	old, err := sql.Open("sqlite", filepath.Join(dir, DBFileName))
	if err != nil {
		t.Fatal(err)
	}
	_, err = old.Exec(`CREATE TABLE transactions (
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		date       TEXT    NOT NULL DEFAULT '',
		payee      TEXT    NOT NULL DEFAULT '',
		purpose    TEXT    NOT NULL DEFAULT '',
		unit_price INTEGER NOT NULL DEFAULT 0,
		tax_rate   INTEGER NOT NULL DEFAULT 0,
		quantity   INTEGER NOT NULL DEFAULT 0,
		note       TEXT    NOT NULL DEFAULT ''
	);
	INSERT INTO transactions (date, payee, purpose, unit_price, tax_rate, quantity, note)
		VALUES ('2026-12-01', '店', '食費', 100, 8, 2, 'メモ')`)
	old.Close()
	if err != nil {
		t.Fatal(err)
	}

	db, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	list, err := ListTransactions(db)
	if err != nil {
		t.Fatal(err)
	}
	want := Transaction{ID: 1, Date: "2026-12-01", Payee: "店", Purpose: "食費", UnitPrice: 100, TaxRate: 8, Quantity: 2, Note: "メモ", Payer: []Share{}, Burden: household(), AccountMonth: "2026-12"}
	if len(list) != 1 || !reflect.DeepEqual(list[0], want) {
		t.Fatalf("既存の行が違う: %+v", list)
	}

	want.Category = "食費"
	if err := UpdateTransaction(db, want); err != nil {
		t.Fatal(err)
	}
	list, err = ListTransactions(db)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || !reflect.DeepEqual(list[0], want) {
		t.Fatalf("更新内容が違う: %+v", list)
	}
	if _, err := ListExpenseCategories(db); err != nil {
		t.Fatalf("分類のテーブルが無い: %v", err)
	}
}

func expenseCategoryNames(list []ExpenseCategory) []string {
	names := []string{}
	for _, c := range list {
		names = append(names, c.Name)
	}
	return names
}

func TestReplaceExpenseCategories(t *testing.T) {
	db, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	list, err := ListExpenseCategories(db)
	if err != nil || len(list) != 0 {
		t.Fatalf("空の一覧が違う: %+v %v", list, err)
	}

	list, err = ReplaceExpenseCategories(db, []ExpenseCategory{
		{Name: " 食費 ", Description: "食べ物"},
		{Name: "日用品", Icon: " shopping-cart "},
		{Name: "交通費"},
		{Name: "娯楽"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(expenseCategoryNames(list), ","); got != "食費,日用品,交通費,娯楽" {
		t.Fatalf("追加後の一覧が違う: %s", got)
	}
	if list[0].ID == 0 || list[0].Description != "食べ物" {
		t.Fatalf("追加した分類が違う: %+v", list[0])
	}
	if list[1].Icon != "shopping-cart" || list[0].Icon != "" {
		t.Fatalf("アイコン名が違う: %+v", list)
	}
	food, daily, transport, fun := list[0], list[1], list[2], list[3]

	add := func(category string) int64 {
		tr, err := AddTransaction(db, Transaction{Category: category})
		if err != nil {
			t.Fatal(err)
		}
		return tr.ID
	}
	tFood := add("食費")
	tDaily := add("日用品")
	tTransport := add("交通費")
	tFun := add("娯楽")
	tNone := add("")

	// 食費と日用品の名前を入れ替え、交通費を改名、娯楽を削除、新規を追加、並びも変える
	food.Name, daily.Name = "日用品", "食費"
	transport.Name = "交通"
	list, err = ReplaceExpenseCategories(db, []ExpenseCategory{transport, {Name: "医療"}, food, daily})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(expenseCategoryNames(list), ","); got != "交通,医療,日用品,食費" {
		t.Fatalf("置き換え後の一覧が違う: %s", got)
	}
	if list[0].ID != transport.ID || list[2].ID != food.ID || list[3].ID != daily.ID {
		t.Fatalf("IDが保たれていない: %+v", list)
	}
	if list[1].ID == fun.ID || list[1].ID == 0 {
		t.Fatalf("新規の分類のIDが不正: %+v", list[1])
	}

	trs, err := ListTransactions(db)
	if err != nil {
		t.Fatal(err)
	}
	want := map[int64]string{tFood: "日用品", tDaily: "食費", tTransport: "交通", tFun: "娯楽", tNone: ""}
	for _, tr := range trs {
		if tr.Category != want[tr.ID] {
			t.Errorf("取引 %d の分類が違う: %q, want %q", tr.ID, tr.Category, want[tr.ID])
		}
	}

	// 不正な一覧はエラーで、内容は変わらない
	bad := [][]ExpenseCategory{
		{{Name: "  "}},
		{{Name: "A", Icon: "Shopping Cart"}},
		{{Name: "A", Icon: "a_b"}},
		{{Name: "A"}, {Name: "A"}},
		{{Name: "A"}, {Name: " A"}},
		{{ID: 9999, Name: "A"}},
		{{ID: food.ID, Name: "A"}, {ID: food.ID, Name: "B"}},
	}
	for _, b := range bad {
		var invalid *InvalidExpenseCategoriesError
		if _, err := ReplaceExpenseCategories(db, b); !errors.As(err, &invalid) {
			t.Errorf("%+v: InvalidExpenseCategoriesError にならない: %v", b, err)
		}
	}
	after, err := ListExpenseCategories(db)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(expenseCategoryNames(after), ","); got != "交通,医療,日用品,食費" {
		t.Fatalf("エラー後に一覧が変わった: %s", got)
	}

	// 空の一覧で全部消せる
	list, err = ReplaceExpenseCategories(db, []ExpenseCategory{})
	if err != nil || len(list) != 0 {
		t.Fatalf("全削除できない: %+v %v", list, err)
	}
}

func TestOpenFixesZeroQuantity(t *testing.T) {
	dir := t.TempDir()
	old, err := sql.Open("sqlite", filepath.Join(dir, DBFileName))
	if err != nil {
		t.Fatal(err)
	}
	_, err = old.Exec(`CREATE TABLE transactions (
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		date       TEXT    NOT NULL DEFAULT '',
		payee      TEXT    NOT NULL DEFAULT '',
		purpose    TEXT    NOT NULL DEFAULT '',
		unit_price INTEGER NOT NULL DEFAULT 0,
		tax_rate   INTEGER NOT NULL DEFAULT 0,
		quantity   INTEGER NOT NULL DEFAULT 0,
		note       TEXT    NOT NULL DEFAULT '',
		category   TEXT    NOT NULL DEFAULT ''
	);
	INSERT INTO transactions (date, unit_price, quantity) VALUES ('2026-12-01', -100, 0), ('2026-12-02', 200, 3)`)
	old.Close()
	if err != nil {
		t.Fatal(err)
	}
	db, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	list, err := ListTransactions(db)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].Quantity != 1 || list[1].Quantity != 3 || list[0].UnitPrice != -100 {
		t.Fatalf("件数の移行が違う: %+v", list)
	}
}

func TestPins(t *testing.T) {
	db, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	list, err := ListPins(db)
	if err != nil || list == nil || len(list) != 0 {
		t.Fatalf("空の一覧が違う: %v %v", list, err)
	}
	a, created, err := AddPin(db, Pin{Payee: " 大家 ", Purpose: "家賃", Category: "住居"})
	if err != nil || !created || a.ID == 0 {
		t.Fatalf("追加できない: %+v %v %v", a, created, err)
	}
	if a.Payee != "大家" {
		t.Fatalf("前後の空白が除かれていない: %q", a.Payee)
	}
	// 同じ組は追加せず既存を返す
	dup, created, err := AddPin(db, Pin{Payee: "大家", Purpose: "家賃", Category: "住居"})
	if err != nil || created || dup.ID != a.ID {
		t.Fatalf("同じ組の扱いが違う: %+v %v %v", dup, created, err)
	}
	// 一部だけ違えば別の組
	b, created, err := AddPin(db, Pin{Purpose: "家賃"})
	if err != nil || !created || b.ID == a.ID {
		t.Fatalf("別の組を追加できない: %+v %v %v", b, created, err)
	}
	if _, _, err := AddPin(db, Pin{Payee: " "}); !errors.Is(err, ErrEmptyPin) {
		t.Fatalf("空の組で ErrEmptyPin にならない: %v", err)
	}
	list, err = ListPins(db)
	if err != nil || len(list) != 2 || list[0] != a || list[1] != b {
		t.Fatalf("一覧が違う: %+v %v", list, err)
	}
	if err := DeletePin(db, a.ID); err != nil {
		t.Fatal(err)
	}
	if err := DeletePin(db, a.ID); !errors.Is(err, ErrPinNotFound) {
		t.Fatalf("削除済みIDで ErrPinNotFound にならない: %v", err)
	}
	list, err = ListPins(db)
	if err != nil || len(list) != 1 || list[0] != b {
		t.Fatalf("削除後の一覧が違う: %+v %v", list, err)
	}
}

func TestReplaceMembers(t *testing.T) {
	db, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	list, err := ListMembers(db)
	if err != nil || len(list) != 0 {
		t.Fatalf("空の一覧が違う: %+v %v", list, err)
	}
	list, err = ReplaceMembers(db, []Member{{Name: " A "}, {Name: "B"}, {Name: "C"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 3 || list[0].Name != "A" || list[0].ID == 0 {
		t.Fatalf("追加後の一覧が違う: %+v", list)
	}
	a, b, c := list[0], list[1], list[2]

	// 並べ替え・改名(入れ替え)・削除(B)・新規(D)
	list, err = ReplaceMembers(db, []Member{{ID: c.ID, Name: "A"}, {Name: "D"}, {ID: a.ID, Name: "C"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 3 || list[0] != (Member{ID: c.ID, Name: "A"}) || list[1].Name != "D" || list[2] != (Member{ID: a.ID, Name: "C"}) {
		t.Fatalf("置き換え後の一覧が違う: %+v", list)
	}
	_ = b

	for name, bad := range map[string][]Member{
		"空":       {{Name: "  "}},
		"重複":      {{Name: "X"}, {Name: " X"}},
		"ID重複":    {{ID: a.ID, Name: "X"}, {ID: a.ID, Name: "Y"}},
		"存在しないID": {{ID: 9999, Name: "X"}},
	} {
		if _, err := ReplaceMembers(db, bad); err == nil {
			t.Fatalf("%s がエラーにならない", name)
		} else if _, ok := err.(*InvalidMembersError); !ok {
			t.Fatalf("%s のエラー型が違う: %v", name, err)
		}
	}
	after, _ := ListMembers(db)
	if len(after) != 3 {
		t.Fatalf("不正な置き換えで変わった: %+v", after)
	}

	list, err = ReplaceMembers(db, []Member{})
	if err != nil || len(list) != 0 {
		t.Fatalf("全削除できない: %+v %v", list, err)
	}
}

// household は負担の既定値(家計のみ)を返す。
func household() []Share {
	return []Share{{MemberID: HouseholdID, Weight: 1}}
}

// 立替・負担を保存・取得でき、不正な値は InvalidTransactionError になる。
func TestTransactionShares(t *testing.T) {
	db, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	// 省略すれば立替は空、負担は家計のみ
	added, err := AddTransaction(db, Transaction{Quantity: 1})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(added.Payer, []Share{}) || !reflect.DeepEqual(added.Burden, household()) {
		t.Fatalf("既定値が違う: %+v", added)
	}

	// 存在しないメンバー(削除済みを想定)のIDでも保存・読み込みできる
	added.Payer = []Share{{MemberID: 1, Weight: 2}, {MemberID: 99, Weight: 1}}
	added.Burden = []Share{{MemberID: HouseholdID, Weight: 1}, {MemberID: 2, Weight: 3}}
	if err := UpdateTransaction(db, added); err != nil {
		t.Fatal(err)
	}
	list, err := ListTransactions(db)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || !reflect.DeepEqual(list[0], added) {
		t.Fatalf("保存内容が違う: %+v", list)
	}

	invalid := []Transaction{
		{Payer: []Share{{MemberID: 1, Weight: 0}}},
		{Payer: []Share{{MemberID: 1, Weight: -1}}},
		{Payer: []Share{{MemberID: 1, Weight: 1}, {MemberID: 1, Weight: 2}}},
		{Payer: []Share{{MemberID: HouseholdID, Weight: 1}}},
		{Payer: []Share{{MemberID: -1, Weight: 1}}},
		{Burden: []Share{}},
		{Burden: []Share{{MemberID: HouseholdID, Weight: 1}, {MemberID: HouseholdID, Weight: 1}}},
		{Burden: []Share{{MemberID: 2, Weight: 0}}},
	}
	for _, tr := range invalid {
		var e *InvalidTransactionError
		if _, err := AddTransaction(db, tr); !errors.As(err, &e) {
			t.Fatalf("追加で InvalidTransactionError にならない: %+v %v", tr, err)
		}
		tr.ID = added.ID
		if err := UpdateTransaction(db, tr); !errors.As(err, &e) {
			t.Fatalf("更新で InvalidTransactionError にならない: %+v %v", tr, err)
		}
	}
	list, err = ListTransactions(db)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || !reflect.DeepEqual(list[0], added) {
		t.Fatalf("不正な値で内容が変わった: %+v", list)
	}
}

func TestOpenAddsMemberIconColumns(t *testing.T) {
	dir := t.TempDir()
	old, err := sql.Open("sqlite", filepath.Join(dir, DBFileName))
	if err != nil {
		t.Fatal(err)
	}
	_, err = old.Exec(`CREATE TABLE members (
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		name       TEXT    NOT NULL UNIQUE,
		sort_order INTEGER NOT NULL DEFAULT 0
	);
	INSERT INTO members (name, sort_order) VALUES ('A', 0), ('B', 1)`)
	old.Close()
	if err != nil {
		t.Fatal(err)
	}
	db, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	list, err := ListMembers(db)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].Name != "A" || list[1].Name != "B" || list[0].Icon != "" || list[1].Icon != "" {
		t.Fatalf("メンバーの移行が違う: %+v", list)
	}
	if _, _, err := MemberIcon(db, list[0].ID); !errors.Is(err, ErrIconNotFound) {
		t.Fatalf("未設定のアイコンのエラーが違う: %v", err)
	}
	if _, err := SetMemberIcon(db, list[0].ID, []byte("png"), "image/png"); err != nil {
		t.Fatal(err)
	}
}

func TestMemberIcon(t *testing.T) {
	db, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	list, err := ReplaceMembers(db, []Member{{Name: "A"}, {Name: "B"}})
	if err != nil {
		t.Fatal(err)
	}
	a, b := list[0], list[1]

	m, err := SetMemberIcon(db, a.ID, []byte("one"), "image/png")
	if err != nil {
		t.Fatal(err)
	}
	if m.ID != a.ID || m.Name != "A" || m.Icon == "" {
		t.Fatalf("設定後のメンバーが違う: %+v", m)
	}
	m2, err := SetMemberIcon(db, a.ID, []byte("two"), "image/jpeg")
	if err != nil {
		t.Fatal(err)
	}
	if m2.Icon == m.Icon {
		t.Fatalf("変更してもURLが変わらない: %s", m2.Icon)
	}
	data, ctype, err := MemberIcon(db, a.ID)
	if err != nil || string(data) != "two" || ctype != "image/jpeg" {
		t.Fatalf("取得したアイコンが違う: %q %q %v", data, ctype, err)
	}
	if _, err := SetMemberIcon(db, 9999, []byte("x"), "image/png"); !errors.Is(err, ErrMemberNotFound) {
		t.Fatalf("無いIDのエラーが違う: %v", err)
	}
	if _, _, err := MemberIcon(db, 9999); !errors.Is(err, ErrMemberNotFound) {
		t.Fatalf("無いIDの取得のエラーが違う: %v", err)
	}

	// 名前の入れ替え・並べ替え・追加をしてもアイコンは残る
	list, err = ReplaceMembers(db, []Member{{ID: b.ID, Name: "A"}, {Name: "C"}, {ID: a.ID, Name: "B"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 3 || list[0].ID != b.ID || list[0].Icon != "" || list[2].ID != a.ID || list[2].Name != "B" || list[2].Icon != m2.Icon {
		t.Fatalf("置き換え後のアイコンが違う: %+v", list)
	}
	if data, _, _ := MemberIcon(db, a.ID); string(data) != "two" {
		t.Fatalf("置き換え後にアイコンが消えた: %q", data)
	}
	// 削除したメンバーのアイコンは消える
	if _, err := ReplaceMembers(db, []Member{{ID: b.ID, Name: "A"}}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := MemberIcon(db, a.ID); !errors.Is(err, ErrMemberNotFound) {
		t.Fatalf("削除したメンバーのアイコンが残っている: %v", err)
	}
}

// 計上月は追加・更新で保存され、一覧で返る。空か YYYY-MM 以外は InvalidTransactionError になり何も変わらない。
func TestTransactionAccountMonth(t *testing.T) {
	db, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	added, err := AddTransaction(db, Transaction{Date: "2026-01-31", AccountMonth: "2026-02"})
	if err != nil {
		t.Fatal(err)
	}
	if added.AccountMonth != "2026-02" {
		t.Fatalf("追加した計上月が違う: %+v", added)
	}
	empty, err := AddTransaction(db, Transaction{})
	if err != nil {
		t.Fatal(err)
	}
	list, err := ListTransactions(db)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].AccountMonth != "2026-02" || list[1].ID != empty.ID || list[1].AccountMonth != "" {
		t.Fatalf("一覧の計上月が違う: %+v", list)
	}

	// 日付を変えても計上月はそのまま(全項目置き換えで送った値が入る)
	added.Date = "2026-03-01"
	if err := UpdateTransaction(db, added); err != nil {
		t.Fatal(err)
	}
	empty.AccountMonth = "2025-12"
	if err := UpdateTransaction(db, empty); err != nil {
		t.Fatal(err)
	}

	var invalid *InvalidTransactionError
	for _, m := range []string{"2026-2", "2026-13", "2026-00", "202602", "2026-02-01", "abcd-ef", " 2026-02"} {
		if _, err := AddTransaction(db, Transaction{AccountMonth: m}); !errors.As(err, &invalid) {
			t.Fatalf("%q の追加で InvalidTransactionError にならない: %v", m, err)
		}
		bad := added
		bad.AccountMonth = m
		if err := UpdateTransaction(db, bad); !errors.As(err, &invalid) {
			t.Fatalf("%q の更新で InvalidTransactionError にならない: %v", m, err)
		}
	}

	list, err = ListTransactions(db)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Fatalf("件数が違う: %+v", list)
	}
	got := map[int64]Transaction{list[0].ID: list[0], list[1].ID: list[1]}
	if got[added.ID].Date != "2026-03-01" || got[added.ID].AccountMonth != "2026-02" || got[empty.ID].AccountMonth != "2025-12" {
		t.Fatalf("更新内容が違う: %+v", list)
	}
}

// account_month 列が無い古いDBを開くと列が足され、既存の行には日付の年月が入る(日付が空なら空)。
// 開き直しても既存の値は上書きしない。
func TestOpenAddsAccountMonthColumn(t *testing.T) {
	dir := t.TempDir()
	old, err := sql.Open("sqlite", filepath.Join(dir, DBFileName))
	if err != nil {
		t.Fatal(err)
	}
	_, err = old.Exec(`CREATE TABLE transactions (
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		date       TEXT    NOT NULL DEFAULT '',
		payee      TEXT    NOT NULL DEFAULT '',
		purpose    TEXT    NOT NULL DEFAULT '',
		unit_price INTEGER NOT NULL DEFAULT 0,
		tax_rate   INTEGER NOT NULL DEFAULT 0,
		quantity   INTEGER NOT NULL DEFAULT 1,
		note       TEXT    NOT NULL DEFAULT '',
		category   TEXT    NOT NULL DEFAULT '',
		payer      TEXT    NOT NULL DEFAULT '[]',
		burden     TEXT    NOT NULL DEFAULT '[{"memberId":0,"weight":1}]'
	);
	INSERT INTO transactions (date, payee) VALUES ('2026-01-15', 'A'), ('', 'B'), ('2025-12-31', 'C')`)
	old.Close()
	if err != nil {
		t.Fatal(err)
	}

	db, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	list, err := ListTransactions(db)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, tr := range list {
		got[tr.Payee] = tr.AccountMonth
	}
	want := map[string]string{"A": "2026-01", "B": "", "C": "2025-12"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("既存の行の計上月が違う: %v", got)
	}

	// 計上月を日付と違う月に変えて開き直しても、日付の年月で上書きされない
	for _, tr := range list {
		if tr.Payee == "A" {
			tr.AccountMonth = "2026-02"
			if err := UpdateTransaction(db, tr); err != nil {
				t.Fatal(err)
			}
		}
	}
	db.Close()
	db, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	list, err = ListTransactions(db)
	if err != nil {
		t.Fatal(err)
	}
	for _, tr := range list {
		if tr.Payee == "A" && tr.AccountMonth != "2026-02" {
			t.Fatalf("開き直して計上月が変わった: %+v", tr)
		}
	}
}

func TestAddTransactions(t *testing.T) {
	db, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	got, err := AddTransactions(db, []Transaction{
		{Date: "2026-12-02", Payee: "B"},
		{Date: "2026-12-01", Payee: "A", AccountMonth: "2027-01"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Payee != "B" || got[1].Payee != "A" || got[0].ID == 0 || got[1].ID <= got[0].ID {
		t.Fatalf("返り値が違う: %+v", got)
	}
	if got[0].Burden == nil || got[0].Payer == nil {
		t.Fatalf("既定値が入っていない: %+v", got[0])
	}
	list, err := ListTransactions(db)
	if err != nil || len(list) != 2 {
		t.Fatalf("保存件数が違う: %+v %v", list, err)
	}

	empty, err := AddTransactions(db, []Transaction{})
	if err != nil || len(empty) != 0 {
		t.Fatalf("空配列: %+v %v", empty, err)
	}

	var invalid *InvalidTransactionError
	_, err = AddTransactions(db, []Transaction{{Payee: "C"}, {AccountMonth: "bad"}})
	if !errors.As(err, &invalid) {
		t.Fatalf("InvalidTransactionError にならない: %v", err)
	}
	list, err = ListTransactions(db)
	if err != nil || len(list) != 2 {
		t.Fatalf("不正な要素があるのに追加された: %+v %v", list, err)
	}
}

// 古い名前の categories テーブルを開くと expense_categories に改名され、既存の分類がそのまま残る。
func TestOpenRenamesCategoriesTable(t *testing.T) {
	dir := t.TempDir()
	old, err := sql.Open("sqlite", filepath.Join(dir, DBFileName))
	if err != nil {
		t.Fatal(err)
	}
	_, err = old.Exec(`CREATE TABLE categories (
		id          INTEGER PRIMARY KEY AUTOINCREMENT,
		name        TEXT    NOT NULL UNIQUE,
		description TEXT    NOT NULL DEFAULT '',
		sort_order  INTEGER NOT NULL DEFAULT 0,
		icon        TEXT    NOT NULL DEFAULT ''
	);
	INSERT INTO categories (id, name, description, sort_order, icon) VALUES
		(3, '日用品', '', 1, 'basket'), (5, '食費', '食べ物', 0, 'tools-kitchen-2')`)
	old.Close()
	if err != nil {
		t.Fatal(err)
	}
	db, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	list, err := ListExpenseCategories(db)
	want := []ExpenseCategory{
		{ID: 5, Name: "食費", Description: "食べ物", Icon: "tools-kitchen-2"},
		{ID: 3, Name: "日用品", Icon: "basket"},
	}
	if err != nil || !reflect.DeepEqual(list, want) {
		t.Fatalf("既存の分類が違う: %+v %v", list, err)
	}
	if has, err := hasTable(db, "categories"); err != nil || has {
		t.Fatalf("古いテーブルが残っている: %v %v", has, err)
	}
	// 開き直しても改名済みのテーブルがそのまま使われる
	db.Close()
	db, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if list, err := ListExpenseCategories(db); err != nil || !reflect.DeepEqual(list, want) {
		t.Fatalf("開き直した後の分類が違う: %+v %v", list, err)
	}
}

// icon 列が無い古い categories テーブルを開くと列が足され、既存の分類はアイコンなしになる。
func TestOpenAddsCategoryIconColumn(t *testing.T) {
	dir := t.TempDir()
	old, err := sql.Open("sqlite", filepath.Join(dir, DBFileName))
	if err != nil {
		t.Fatal(err)
	}
	_, err = old.Exec(`CREATE TABLE categories (
		id          INTEGER PRIMARY KEY AUTOINCREMENT,
		name        TEXT    NOT NULL UNIQUE,
		description TEXT    NOT NULL DEFAULT '',
		sort_order  INTEGER NOT NULL DEFAULT 0
	);
	INSERT INTO categories (name) VALUES ('食費')`)
	old.Close()
	if err != nil {
		t.Fatal(err)
	}
	db, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	list, err := ListExpenseCategories(db)
	if err != nil || len(list) != 1 || list[0].Name != "食費" || list[0].Icon != "" {
		t.Fatalf("既存の分類が違う: %+v %v", list, err)
	}
}

// fixed 列が無い古いDBを開くと、支出・収入の分類に列が足され、既存の分類は固定でないものになる。
func TestOpenAddsCategoryFixedColumn(t *testing.T) {
	dir := t.TempDir()
	old, err := sql.Open("sqlite", filepath.Join(dir, DBFileName))
	if err != nil {
		t.Fatal(err)
	}
	_, err = old.Exec(`CREATE TABLE expense_categories (
		id          INTEGER PRIMARY KEY AUTOINCREMENT,
		name        TEXT    NOT NULL UNIQUE,
		description TEXT    NOT NULL DEFAULT '',
		sort_order  INTEGER NOT NULL DEFAULT 0,
		icon        TEXT    NOT NULL DEFAULT ''
	);
	CREATE TABLE income_categories (
		id          INTEGER PRIMARY KEY AUTOINCREMENT,
		name        TEXT    NOT NULL UNIQUE,
		description TEXT    NOT NULL DEFAULT '',
		sort_order  INTEGER NOT NULL DEFAULT 0,
		icon        TEXT    NOT NULL DEFAULT ''
	);
	INSERT INTO expense_categories (name) VALUES ('家賃');
	INSERT INTO income_categories (name) VALUES ('給与')`)
	old.Close()
	if err != nil {
		t.Fatal(err)
	}
	db, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	exp, err := ListExpenseCategories(db)
	if err != nil || len(exp) != 1 || exp[0].Name != "家賃" || exp[0].Fixed {
		t.Fatalf("既存の支出の分類が違う: %+v %v", exp, err)
	}
	inc, err := ListIncomeCategories(db)
	if err != nil || len(inc) != 1 || inc[0].Name != "給与" || inc[0].Fixed {
		t.Fatalf("既存の収入の分類が違う: %+v %v", inc, err)
	}
	exp[0].Fixed = true
	if exp, err = ReplaceExpenseCategories(db, exp); err != nil || !exp[0].Fixed {
		t.Fatalf("支出の分類を固定にできない: %+v %v", exp, err)
	}
	inc[0].Fixed = true
	if inc, err = ReplaceIncomeCategories(db, inc); err != nil || !inc[0].Fixed {
		t.Fatalf("収入の分類を固定にできない: %+v %v", inc, err)
	}
}

// sort_order 列が無い古いDBを開くと列が足され、既存の行は以前の表示順(日付順、空は末尾、同じならID順)になる。
func TestOpenAddsSortOrderColumn(t *testing.T) {
	dir := t.TempDir()
	old, err := sql.Open("sqlite", filepath.Join(dir, DBFileName))
	if err != nil {
		t.Fatal(err)
	}
	_, err = old.Exec(`CREATE TABLE transactions (
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		date       TEXT    NOT NULL DEFAULT '',
		payee      TEXT    NOT NULL DEFAULT '',
		purpose    TEXT    NOT NULL DEFAULT '',
		unit_price INTEGER NOT NULL DEFAULT 0,
		tax_rate   INTEGER NOT NULL DEFAULT 0,
		quantity   INTEGER NOT NULL DEFAULT 1,
		note       TEXT    NOT NULL DEFAULT '',
		category   TEXT    NOT NULL DEFAULT '',
		payer      TEXT    NOT NULL DEFAULT '[]',
		burden     TEXT    NOT NULL DEFAULT '[{"memberId":0,"weight":1}]',
		account_month TEXT NOT NULL DEFAULT ''
	);
	INSERT INTO transactions (date, payee) VALUES
		('2026-01-15', 'D'), ('', 'E'), ('2025-12-31', 'A'), ('2026-01-15', 'F'), ('2026-01-01', 'B'), ('', 'G')`)
	old.Close()
	if err != nil {
		t.Fatal(err)
	}

	db, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if got, want := payees(t, db), "ABDFEG"; got != want {
		t.Fatalf("移行後の並びが違う: %s (期待 %s)", got, want)
	}
	// 追加した取引は日付に関係なく末尾に並ぶ
	if _, err := AddTransaction(db, Transaction{Date: "2000-01-01", Payee: "H"}); err != nil {
		t.Fatal(err)
	}
	if got, want := payees(t, db), "ABDFEGH"; got != want {
		t.Fatalf("追加後の並びが違う: %s (期待 %s)", got, want)
	}
}

// payees は取引の支出先を表示順につないで返す。
func payees(t *testing.T, db *sql.DB) string {
	t.Helper()
	list, err := ListTransactions(db)
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for _, tr := range list {
		b.WriteString(tr.Payee)
	}
	return b.String()
}

func TestReorderTransactions(t *testing.T) {
	db, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	ids := map[string]int64{}
	for _, p := range []string{"A", "B"} {
		tr, err := AddTransaction(db, Transaction{Payee: p})
		if err != nil {
			t.Fatal(err)
		}
		ids[p] = tr.ID
	}
	added, err := AddTransactions(db, []Transaction{{Payee: "D", Date: "2026-12-31"}, {Payee: "C", Date: "2026-01-01"}, {Payee: "E"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, tr := range added {
		ids[tr.Payee] = tr.ID
	}
	// まとめて追加した取引は末尾に送った順で並ぶ
	if got := payees(t, db); got != "ABDCE" {
		t.Fatalf("まとめて追加した後の並びが違う: %s", got)
	}

	// B, C, E だけを E, B, C の順にする。A と D の位置は変わらない
	if err := ReorderTransactions(db, []int64{ids["E"], ids["B"], ids["C"]}); err != nil {
		t.Fatal(err)
	}
	if got := payees(t, db); got != "AEDBC" {
		t.Fatalf("並べ替え後の並びが違う: %s", got)
	}

	// 更新しても並びは変わらない
	if err := UpdateTransaction(db, Transaction{ID: ids["E"], Payee: "E", Date: "1999-01-01"}); err != nil {
		t.Fatal(err)
	}
	if got := payees(t, db); got != "AEDBC" {
		t.Fatalf("更新で並びが変わった: %s", got)
	}

	// 空の配列は何もしない
	if err := ReorderTransactions(db, []int64{}); err != nil {
		t.Fatal(err)
	}

	var invalid *InvalidOrderError
	for _, bad := range [][]int64{
		{ids["C"], ids["A"], ids["C"]},
		{ids["C"], ids["A"], 9999},
	} {
		if err := ReorderTransactions(db, bad); !errors.As(err, &invalid) {
			t.Fatalf("%v で InvalidOrderError にならない: %v", bad, err)
		}
		if got := payees(t, db); got != "AEDBC" {
			t.Fatalf("%v で並びが変わった: %s", bad, got)
		}
	}
}

func TestTransactionNoteTrimmed(t *testing.T) {
	db, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	added, err := AddTransaction(db, Transaction{Date: "2026-12-01", Note: "\n a\nb \n"})
	if err != nil || added.Note != "a\nb" {
		t.Fatalf("追加時にトリムされない: %q %v", added.Note, err)
	}
	bulk, err := AddTransactions(db, []Transaction{{Date: "2026-12-01", Note: "  x\n"}})
	if err != nil || bulk[0].Note != "x" {
		t.Fatalf("一括追加時にトリムされない: %+v %v", bulk, err)
	}
	added.Note = "\t c\nd\n\n"
	if err := UpdateTransaction(db, added); err != nil {
		t.Fatal(err)
	}
	list, err := ListTransactions(db)
	if err != nil {
		t.Fatal(err)
	}
	for _, tr := range list {
		if tr.ID == added.ID && tr.Note != "c\nd" {
			t.Fatalf("更新時にトリムされない: %q", tr.Note)
		}
		if tr.ID == bulk[0].ID && tr.Note != "x" {
			t.Fatalf("保存値が違う: %q", tr.Note)
		}
	}
}

// 割引・消費税・空を除き、重複をまとめて新しい順に返す。
func TestRecentPurposes(t *testing.T) {
	db, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, tr := range []Transaction{
		{Date: "2026-12-03", Purpose: "牛乳", UnitPrice: 198},
		{Date: "2026-12-01", Purpose: "牛乳", UnitPrice: 198},
		{Date: "2026-12-02", Purpose: "卵", UnitPrice: 308},
		{Date: "2026-12-04", Purpose: "割引", UnitPrice: -30},
		{Date: "2026-12-04", Purpose: "消費税", UnitPrice: 40},
		{Date: "2026-12-04", UnitPrice: 100},
	} {
		if _, err := AddTransaction(db, tr); err != nil {
			t.Fatal(err)
		}
	}
	got, err := RecentPurposes(db)
	if want := []string{"牛乳", "卵"}; err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("結果が違う: %v %v", got, err)
	}
}
