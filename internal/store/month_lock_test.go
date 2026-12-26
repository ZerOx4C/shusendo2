package store

import (
	"errors"
	"reflect"
	"testing"
)

func TestTransactionMonthLock(t *testing.T) {
	db := openIncomeTest(t)
	open, _ := AddTransaction(db, Transaction{AccountMonth: "2026-11", UnitPrice: 100, Quantity: 1})
	locked, _ := AddTransaction(db, Transaction{AccountMonth: "2026-12", UnitPrice: 200, Quantity: 1, Category: "食費"})
	empty, _ := AddTransaction(db, Transaction{UnitPrice: 300, Quantity: 1})
	if _, err := SetMonthState(db, "2026-12", MonthAgreed); err != nil {
		t.Fatal(err)
	}
	before, _ := ListTransactions(db)

	isLocked := func(name string, err error) {
		t.Helper()
		if !errors.Is(err, ErrMonthLocked) {
			t.Fatalf("%s は ErrMonthLocked のはず: %v", name, err)
		}
	}
	_, err := AddTransaction(db, Transaction{AccountMonth: "2026-12"})
	isLocked("追加", err)
	_, err = AddTransactions(db, []Transaction{{AccountMonth: "2026-11"}, {AccountMonth: "2026-12"}})
	isLocked("一括追加", err)
	isLocked("削除", DeleteTransaction(db, locked.ID))
	for name, mod := range map[string]func(*Transaction){
		"分類":       func(x *Transaction) { x.Category = "日用品" },
		"単価":       func(x *Transaction) { x.UnitPrice = 201 },
		"件数":       func(x *Transaction) { x.Quantity = 2 },
		"立替":       func(x *Transaction) { x.Payer = []Share{{MemberID: 1, Weight: 1}} },
		"負担":       func(x *Transaction) { x.Burden = []Share{{MemberID: 1, Weight: 1}} },
		"計上月を外す":   func(x *Transaction) { x.AccountMonth = "2026-11" },
		"計上月を空にする": func(x *Transaction) { x.AccountMonth = "" },
	} {
		x := locked
		mod(&x)
		isLocked("更新("+name+")", UpdateTransaction(db, x))
	}
	x := open
	x.AccountMonth = "2026-12"
	isLocked("ロック中の月へ移す", UpdateTransaction(db, x))
	x = empty
	x.AccountMonth = "2026-12"
	isLocked("空からロック中の月へ移す", UpdateTransaction(db, x))
	if after, _ := ListTransactions(db); !reflect.DeepEqual(after, before) {
		t.Fatalf("拒否したのに変わった: %v", after)
	}

	// 集計に影響しない項目だけの変更は通る
	x = locked
	x.Date, x.Payee, x.Purpose, x.TaxRate, x.Note = "2026-12-01", "店", "内容", 10, "備考"
	if err := UpdateTransaction(db, x); err != nil {
		t.Fatalf("集計に影響しない更新が拒否された: %v", err)
	}
	if err := ReorderTransactions(db, []int64{empty.ID, locked.ID, open.ID}); err != nil {
		t.Fatalf("並べ替えが拒否された: %v", err)
	}
	// 未確定の月と計上月が空の行は従来どおり
	x = open
	x.UnitPrice = 999
	if err := UpdateTransaction(db, x); err != nil {
		t.Fatal(err)
	}
	x = empty
	x.Quantity = 5
	if err := UpdateTransaction(db, x); err != nil {
		t.Fatal(err)
	}
	if _, err := AddTransactions(db, []Transaction{{AccountMonth: "2026-11"}, {}}); err != nil {
		t.Fatal(err)
	}
	if err := DeleteTransaction(db, open.ID); err != nil {
		t.Fatal(err)
	}
	if err := DeleteTransaction(db, empty.ID); err != nil {
		t.Fatal(err)
	}
	if err := DeleteTransaction(db, 9999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("無いIDは ErrNotFound のはず: %v", err)
	}
	// 未確定に戻せば編集できる
	SetMonthState(db, "2026-12", MonthOpen)
	if err := DeleteTransaction(db, locked.ID); err != nil {
		t.Fatal(err)
	}
}

func TestIncomeMonthLock(t *testing.T) {
	db := openIncomeTest(t)
	open, _ := AddIncome(db, Income{AccountMonth: "2026-11", Amount: 100})
	locked, _ := AddIncome(db, Income{AccountMonth: "2026-12", Amount: 200, Category: "給与"})
	empty, _ := AddIncome(db, Income{Amount: 300})
	SetMonthState(db, "2026-12", MonthSettled)
	before, _ := ListIncomes(db)

	isLocked := func(name string, err error) {
		t.Helper()
		if !errors.Is(err, ErrMonthLocked) {
			t.Fatalf("%s は ErrMonthLocked のはず: %v", name, err)
		}
	}
	_, err := AddIncome(db, Income{AccountMonth: "2026-12"})
	isLocked("追加", err)
	isLocked("削除", DeleteIncome(db, locked.ID))
	for name, mod := range map[string]func(*Income){
		"分類":     func(x *Income) { x.Category = "賞与" },
		"金額":     func(x *Income) { x.Amount = 201 },
		"受領":     func(x *Income) { x.Receiver = []Share{{MemberID: 1, Weight: 1}} },
		"帰属":     func(x *Income) { x.Attribution = []Share{{MemberID: 1, Weight: 1}} },
		"計上月を外す": func(x *Income) { x.AccountMonth = "2026-11" },
	} {
		x := locked
		mod(&x)
		isLocked("更新("+name+")", UpdateIncome(db, x))
	}
	x := open
	x.AccountMonth = "2026-12"
	isLocked("ロック中の月へ移す", UpdateIncome(db, x))
	if after, _ := ListIncomes(db); !reflect.DeepEqual(after, before) {
		t.Fatalf("拒否したのに変わった: %v", after)
	}

	x = locked
	x.Date, x.Source, x.Content, x.Note = "2026-12-25", "会社", "12月分", "備考"
	if err := UpdateIncome(db, x); err != nil {
		t.Fatalf("集計に影響しない更新が拒否された: %v", err)
	}
	if err := ReorderIncomes(db, []int64{locked.ID, open.ID}); err != nil {
		t.Fatalf("並べ替えが拒否された: %v", err)
	}
	x = open
	x.Amount = 999
	if err := UpdateIncome(db, x); err != nil {
		t.Fatal(err)
	}
	if err := DeleteIncome(db, open.ID); err != nil {
		t.Fatal(err)
	}
	if err := DeleteIncome(db, empty.ID); err != nil {
		t.Fatal(err)
	}
	if err := DeleteIncome(db, 9999); !errors.Is(err, ErrIncomeNotFound) {
		t.Fatalf("無いIDは ErrIncomeNotFound のはず: %v", err)
	}
}
