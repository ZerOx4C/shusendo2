package store

import (
	"database/sql"
	"errors"
	"path/filepath"
	"reflect"
	"testing"
)

func openIncomeTest(t *testing.T) *sql.DB {
	t.Helper()
	db, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func TestIncomes(t *testing.T) {
	db := openIncomeTest(t)
	if list, err := ListIncomes(db); err != nil || len(list) != 0 || list == nil {
		t.Fatalf("空の一覧が違う: %#v %v", list, err)
	}
	a, err := AddIncome(db, Income{Date: "2026-12-25", Source: "会社", Content: "給与", Category: "給与", Amount: 300000, Note: "12月分", AccountMonth: "2026-12"})
	if err != nil {
		t.Fatal(err)
	}
	if a.ID == 0 || !reflect.DeepEqual(a.Receiver, []Share{}) || !reflect.DeepEqual(a.Attribution, household()) {
		t.Fatalf("既定値が違う: %+v", a)
	}
	b, err := AddIncome(db, Income{Source: "銀行", Receiver: []Share{{MemberID: 1, Weight: 1}}, Attribution: []Share{{MemberID: 1, Weight: 2}, {MemberID: 2, Weight: 1}}})
	if err != nil {
		t.Fatal(err)
	}
	list, err := ListIncomes(db)
	if err != nil || len(list) != 2 || !reflect.DeepEqual(list[0], a) || !reflect.DeepEqual(list[1], b) {
		t.Fatalf("一覧が違う: %+v %v", list, err)
	}

	a.Amount = 310000
	a.Receiver = []Share{{MemberID: 2, Weight: 1}}
	if err := UpdateIncome(db, a); err != nil {
		t.Fatal(err)
	}
	if err := ReorderIncomes(db, []int64{b.ID, a.ID}); err != nil {
		t.Fatal(err)
	}
	list, _ = ListIncomes(db)
	if len(list) != 2 || !reflect.DeepEqual(list[0], b) || !reflect.DeepEqual(list[1], a) {
		t.Fatalf("更新・並べ替え後の一覧が違う: %+v", list)
	}
	var invalidOrder *InvalidOrderError
	if err := ReorderIncomes(db, []int64{a.ID, a.ID}); !errors.As(err, &invalidOrder) {
		t.Fatalf("重複IDでエラーにならない: %v", err)
	}
	if err := ReorderIncomes(db, []int64{9999}); !errors.As(err, &invalidOrder) {
		t.Fatalf("存在しないIDでエラーにならない: %v", err)
	}

	// 不正な値は何も変えない
	invalid := []Income{
		{AccountMonth: "2026-13"},
		{Receiver: []Share{{MemberID: HouseholdID, Weight: 1}}},
		{Receiver: []Share{{MemberID: 1, Weight: 0}}},
		{Attribution: []Share{}},
		{Attribution: []Share{{MemberID: 1, Weight: 1}, {MemberID: 1, Weight: 1}}},
		{Attribution: []Share{{MemberID: -1, Weight: 1}}},
	}
	for _, in := range invalid {
		var e *InvalidIncomeError
		if _, err := AddIncome(db, in); !errors.As(err, &e) {
			t.Errorf("追加でエラーにならない: %+v %v", in, err)
		}
		in.ID = a.ID
		if err := UpdateIncome(db, in); !errors.As(err, &e) {
			t.Errorf("更新でエラーにならない: %+v %v", in, err)
		}
	}
	if got, _ := ListIncomes(db); !reflect.DeepEqual(got, list) {
		t.Fatalf("不正な値で内容が変わった: %+v", got)
	}

	if err := UpdateIncome(db, Income{ID: 9999}); !errors.Is(err, ErrIncomeNotFound) {
		t.Fatalf("存在しないIDの更新が違う: %v", err)
	}
	if err := DeleteIncome(db, a.ID); err != nil {
		t.Fatal(err)
	}
	if err := DeleteIncome(db, a.ID); !errors.Is(err, ErrIncomeNotFound) {
		t.Fatalf("削除済みIDの削除が違う: %v", err)
	}
	if list, _ := ListIncomes(db); len(list) != 1 || list[0].ID != b.ID {
		t.Fatalf("削除後の一覧が違う: %+v", list)
	}
	// 追加した収入は末尾に並ぶ
	c, err := AddIncome(db, Income{Source: "C"})
	if err != nil {
		t.Fatal(err)
	}
	if list, _ := ListIncomes(db); len(list) != 2 || list[1].ID != c.ID {
		t.Fatalf("追加した収入が末尾に無い: %+v", list)
	}
}

func TestReplaceIncomeCategories(t *testing.T) {
	db := openIncomeTest(t)
	list, err := ReplaceIncomeCategories(db, []IncomeCategory{{Name: " 給与 ", Icon: "cash"}, {Name: "利息"}})
	if err != nil || len(list) != 2 || list[0].Name != "給与" || list[0].Icon != "cash" || list[1].Name != "利息" {
		t.Fatalf("置き換え後の一覧が違う: %+v %v", list, err)
	}
	// 支出の分類とは別
	if ex, _ := ListExpenseCategories(db); len(ex) != 0 {
		t.Fatalf("支出の分類が変わった: %+v", ex)
	}
	in1, _ := AddIncome(db, Income{Category: "給与"})
	in2, _ := AddIncome(db, Income{Category: "利息"})
	tr, _ := AddTransaction(db, Transaction{Category: "給与"})

	// 入れ替えて改名する
	list, err = ReplaceIncomeCategories(db, []IncomeCategory{{ID: list[1].ID, Name: "給与"}, {ID: list[0].ID, Name: "利息"}})
	if err != nil || len(list) != 2 {
		t.Fatalf("入れ替えできない: %+v %v", list, err)
	}
	cats := map[int64]string{}
	incomes, _ := ListIncomes(db)
	for _, x := range incomes {
		cats[x.ID] = x.Category
	}
	if cats[in1.ID] != "利息" || cats[in2.ID] != "給与" {
		t.Fatalf("収入の分類が置き換わらない: %+v", incomes)
	}
	trs, _ := ListTransactions(db)
	if len(trs) != 1 || trs[0].ID != tr.ID || trs[0].Category != "給与" {
		t.Fatalf("取引の分類が変わった: %+v", trs)
	}

	for _, bad := range [][]IncomeCategory{{{Name: ""}}, {{Name: "A"}, {Name: "A"}}, {{ID: 9999, Name: "A"}}, {{Name: "A", Icon: "Bad"}}} {
		var e *InvalidIncomeCategoriesError
		if _, err := ReplaceIncomeCategories(db, bad); !errors.As(err, &e) {
			t.Errorf("エラーにならない: %+v %v", bad, err)
		}
	}
	if got, _ := ListIncomeCategories(db); !reflect.DeepEqual(got, list) {
		t.Fatalf("不正な値で内容が変わった: %+v", got)
	}
}

func TestIncomePins(t *testing.T) {
	db := openIncomeTest(t)
	p, created, err := AddIncomePin(db, IncomePin{Source: " 会社 ", Content: "給与", Category: "給与"})
	if err != nil || !created || p.ID == 0 || p.Source != "会社" {
		t.Fatalf("追加できない: %+v %v %v", p, created, err)
	}
	dup, created, err := AddIncomePin(db, IncomePin{Source: "会社", Content: "給与", Category: "給与"})
	if err != nil || created || dup != p {
		t.Fatalf("同じ組の扱いが違う: %+v %v %v", dup, created, err)
	}
	if _, _, err := AddIncomePin(db, IncomePin{Source: " "}); !errors.Is(err, ErrEmptyIncomePin) {
		t.Fatalf("空の組でエラーにならない: %v", err)
	}
	if pins, _ := ListPins(db); len(pins) != 0 {
		t.Fatalf("支出のピン留めが変わった: %+v", pins)
	}
	if list, err := ListIncomePins(db); err != nil || !reflect.DeepEqual(list, []IncomePin{p}) {
		t.Fatalf("一覧が違う: %+v %v", list, err)
	}
	if err := DeleteIncomePin(db, p.ID); err != nil {
		t.Fatal(err)
	}
	if err := DeleteIncomePin(db, p.ID); !errors.Is(err, ErrIncomePinNotFound) {
		t.Fatalf("削除済みIDの削除が違う: %v", err)
	}
}

// 収入のテーブルが無い既存のDBを開くと、支出のデータはそのままで収入のテーブルが作られる。
func TestOpenAddsIncomeTables(t *testing.T) {
	dir := t.TempDir()
	db, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	tr, err := AddTransaction(db, Transaction{Payee: "店", Quantity: 1, Category: "食費"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ReplaceExpenseCategories(db, []ExpenseCategory{{Name: "食費"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`DROP TABLE incomes; DROP TABLE income_categories; DROP TABLE income_pins`); err != nil {
		t.Fatal(err)
	}
	db.Close()

	db, err = sql.Open("sqlite", filepath.Join(dir, DBFileName))
	if err != nil {
		t.Fatal(err)
	}
	if has, _ := hasTable(db, "incomes"); has {
		t.Fatal("収入のテーブルが消えていない")
	}
	db.Close()

	db, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, table := range []string{"incomes", "income_categories", "income_pins"} {
		if has, err := hasTable(db, table); err != nil || !has {
			t.Fatalf("%s が作られない: %v", table, err)
		}
	}
	trs, err := ListTransactions(db)
	if err != nil || len(trs) != 1 || !reflect.DeepEqual(trs[0], tr) {
		t.Fatalf("取引が変わった: %+v %v", trs, err)
	}
	if cats, _ := ListExpenseCategories(db); len(cats) != 1 || cats[0].Name != "食費" {
		t.Fatalf("支出の分類が変わった: %+v", cats)
	}
}

func TestIncomeNoteTrimmed(t *testing.T) {
	db, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	added, err := AddIncome(db, Income{Date: "2026-12-01", Note: "\n a\nb \n"})
	if err != nil || added.Note != "a\nb" {
		t.Fatalf("追加時にトリムされない: %q %v", added.Note, err)
	}
	added.Note = " c\nd\n"
	if err := UpdateIncome(db, added); err != nil {
		t.Fatal(err)
	}
	list, err := ListIncomes(db)
	if err != nil || len(list) != 1 || list[0].Note != "c\nd" {
		t.Fatalf("更新時にトリムされない: %+v %v", list, err)
	}
}
