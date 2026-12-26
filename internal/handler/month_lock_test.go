package handler

import (
	"net/http"
	"testing"
)

func TestMonthLockAPI(t *testing.T) {
	h := newTestHandler(t)
	if rec := do(h, "POST", "/api/transactions", `{"accountMonth":"2026-12","unitPrice":100,"quantity":1}`); rec.Code != http.StatusCreated {
		t.Fatalf("追加できない: %d", rec.Code)
	}
	if rec := do(h, "POST", "/api/incomes", `{"accountMonth":"2026-12","amount":100}`); rec.Code != http.StatusCreated {
		t.Fatalf("収入を追加できない: %d", rec.Code)
	}
	do(h, "PUT", "/api/month-states/2026-12", `{"state":"agreed"}`)
	txBefore := do(h, "GET", "/api/transactions", "").Body.String()
	inBefore := do(h, "GET", "/api/incomes", "").Body.String()

	for _, c := range [][3]string{
		{"POST", "/api/transactions", `{"accountMonth":"2026-12"}`},
		{"POST", "/api/transactions/import", `[{"accountMonth":"2026-11"},{"accountMonth":"2026-12"}]`},
		{"PUT", "/api/transactions/1", `{"accountMonth":"2026-12","unitPrice":200,"quantity":1}`},
		{"PUT", "/api/transactions/1", `{"accountMonth":"2026-11","unitPrice":100,"quantity":1}`},
		{"DELETE", "/api/transactions/1", ""},
		{"POST", "/api/incomes", `{"accountMonth":"2026-12"}`},
		{"PUT", "/api/incomes/1", `{"accountMonth":"2026-12","amount":200}`},
		{"DELETE", "/api/incomes/1", ""},
	} {
		if rec := do(h, c[0], c[1], c[2]); rec.Code != http.StatusConflict {
			t.Fatalf("%v は409のはず: %d %s", c, rec.Code, rec.Body.String())
		}
	}
	if s := do(h, "GET", "/api/transactions", "").Body.String(); s != txBefore {
		t.Fatalf("取引が変わった: %s", s)
	}
	if s := do(h, "GET", "/api/incomes", "").Body.String(); s != inBefore {
		t.Fatalf("収入が変わった: %s", s)
	}

	// 集計に影響しない項目だけの更新と並べ替えは通る
	for _, c := range [][3]string{
		{"PUT", "/api/transactions/1", `{"accountMonth":"2026-12","unitPrice":100,"quantity":1,"payee":"店","note":"備考","taxRate":8}`},
		{"PUT", "/api/transactions/order", `[1]`},
		{"PUT", "/api/incomes/1", `{"accountMonth":"2026-12","amount":100,"source":"会社"}`},
		{"PUT", "/api/incomes/order", `[1]`},
	} {
		if rec := do(h, c[0], c[1], c[2]); rec.Code/100 != 2 {
			t.Fatalf("%v は通るはず: %d %s", c, rec.Code, rec.Body.String())
		}
	}

	// 未確定に戻せば編集できる
	do(h, "PUT", "/api/month-states/2026-12", `{"state":"open"}`)
	for _, p := range []string{"/api/transactions/1", "/api/incomes/1"} {
		if rec := do(h, "DELETE", p, ""); rec.Code != http.StatusNoContent {
			t.Fatalf("%s を削除できない: %d", p, rec.Code)
		}
	}
}
