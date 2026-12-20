package store

import (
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

	want := Transaction{ID: b.ID, Date: "2026-12-02", Payee: "店", Purpose: "食費", UnitPrice: 120, Quantity: 3, Note: "メモ"}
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
}
