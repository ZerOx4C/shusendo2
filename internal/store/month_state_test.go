package store

import (
	"errors"
	"reflect"
	"testing"
)

func TestMonthStates(t *testing.T) {
	db := openIncomeTest(t)
	if l, err := ListMonthStates(db); err != nil || l == nil || len(l) != 0 {
		t.Fatalf("空の一覧が違う: %#v %v", l, err)
	}
	if locked, _ := IsMonthLocked(db, "2026-12"); locked {
		t.Fatal("未設定はロックされない")
	}
	if _, err := SetMonthState(db, "2026-12", MonthAgreed); err != nil {
		t.Fatal(err)
	}
	SetMonthState(db, "2026-11", MonthSettled)
	SetMonthState(db, "2026-12", MonthSettled)
	l, _ := ListMonthStates(db)
	want := []MonthState{{"2026-11", "settled"}, {"2026-12", "settled"}}
	if !reflect.DeepEqual(l, want) {
		t.Fatalf("一覧が違う: %v", l)
	}
	if locked, _ := IsMonthLocked(db, "2026-12"); !locked {
		t.Fatal("ロックされるはず")
	}
	SetMonthState(db, "2026-12", MonthOpen)
	if s, _ := GetMonthState(db, "2026-12"); s != MonthOpen {
		t.Fatalf("open に戻らない: %s", s)
	}
	for _, c := range [][2]string{{"2026-13", "agreed"}, {"2026-1", "agreed"}, {"x", "agreed"}, {"2026-10", "bad"}} {
		if _, err := SetMonthState(db, c[0], c[1]); !errors.Is(err, ErrInvalidMonthState) {
			t.Fatalf("%v は不正のはず: %v", c, err)
		}
	}
	if l, _ := ListMonthStates(db); len(l) != 1 {
		t.Fatalf("不正入力で変わった: %v", l)
	}
}
