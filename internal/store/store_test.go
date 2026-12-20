package store

import (
	"database/sql"
	"os"
	"path/filepath"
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

	want := Transaction{ID: b.ID, Date: "2026-12-02", Payee: "店", Purpose: "食費", UnitPrice: 120, TaxRate: 10, Quantity: 3, Note: "メモ"}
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
	// 日付順、日付が空の行は末尾
	if list[0].ID != a.ID || list[1].ID != b.ID || list[2].ID != empty.ID {
		t.Fatalf("並び順が違う: %+v", list)
	}
	if list[1] != want {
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
	want := Transaction{ID: 1, Date: "2026-12-01", Payee: "店", Purpose: "食費", UnitPrice: 100, TaxRate: 0, Quantity: 2, Note: "メモ"}
	if len(list) != 1 || list[0] != want {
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
	if len(list) != 1 || list[0] != want {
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
