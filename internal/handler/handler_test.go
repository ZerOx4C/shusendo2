package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"shusendo2/internal/store"
)

func newTestHandler(t *testing.T) http.Handler {
	t.Helper()
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	h, err := New(db)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func do(h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, path, strings.NewReader(body)))
	return rec
}

func TestIndex(t *testing.T) {
	h := newTestHandler(t)
	rec := do(h, "GET", "/", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "<html") {
		t.Fatalf("index.html が返らない: %d", rec.Code)
	}
}

func TestTransactionsAPI(t *testing.T) {
	h := newTestHandler(t)

	// 一覧は空でも配列で返る
	rec := do(h, "GET", "/api/transactions", "")
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Fatalf("空の一覧が違う: %d %s", rec.Code, rec.Body.String())
	}

	// 本文なしで空の行を追加
	rec = do(h, "POST", "/api/transactions", "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("追加できない: %d %s", rec.Code, rec.Body.String())
	}
	var added store.Transaction
	if err := json.Unmarshal(rec.Body.Bytes(), &added); err != nil {
		t.Fatal(err)
	}
	if added.ID == 0 {
		t.Fatal("IDが採番されていない")
	}
	if added.TaxRate != 0 {
		t.Fatalf("追加した行の消費税が0でない: %d", added.TaxRate)
	}

	// 全項目を更新
	path := "/api/transactions/" + jsonID(added.ID)
	body := `{"date":"2026-12-20","payee":"店","purpose":"食費","unitPrice":150,"taxRate":10,"quantity":2,"note":"メモ"}`
	rec = do(h, "PUT", path, body)
	if rec.Code != http.StatusOK {
		t.Fatalf("更新できない: %d %s", rec.Code, rec.Body.String())
	}

	rec = do(h, "GET", "/api/transactions", "")
	var list []store.Transaction
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	want := store.Transaction{ID: added.ID, Date: "2026-12-20", Payee: "店", Purpose: "食費", UnitPrice: 150, TaxRate: 10, Quantity: 2, Note: "メモ"}
	if len(list) != 1 || list[0] != want {
		t.Fatalf("一覧が違う: %+v", list)
	}

	// 異常系
	if rec := do(h, "PUT", "/api/transactions/9999", body); rec.Code != http.StatusNotFound {
		t.Fatalf("存在しないIDで404にならない: %d", rec.Code)
	}
	if rec := do(h, "PUT", "/api/transactions/abc", body); rec.Code != http.StatusBadRequest {
		t.Fatalf("不正なIDで400にならない: %d", rec.Code)
	}
	if rec := do(h, "PUT", path, "{"); rec.Code != http.StatusBadRequest {
		t.Fatalf("不正なJSONで400にならない: %d", rec.Code)
	}
}

func TestDeleteTransactionAPI(t *testing.T) {
	h := newTestHandler(t)
	rec := do(h, "POST", "/api/transactions", "")
	var added store.Transaction
	if err := json.Unmarshal(rec.Body.Bytes(), &added); err != nil {
		t.Fatal(err)
	}
	path := "/api/transactions/" + jsonID(added.ID)
	rec = do(h, "DELETE", path, "")
	if rec.Code != http.StatusNoContent || rec.Body.Len() != 0 {
		t.Fatalf("削除できない: %d %s", rec.Code, rec.Body.String())
	}
	rec = do(h, "GET", "/api/transactions", "")
	if strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Fatalf("削除後の一覧が違う: %s", rec.Body.String())
	}
	if rec := do(h, "DELETE", path, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("存在しないIDで404にならない: %d", rec.Code)
	}
	if rec := do(h, "DELETE", "/api/transactions/abc", ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("不正なIDで400にならない: %d", rec.Code)
	}
}

func jsonID(id int64) string {
	b, _ := json.Marshal(id)
	return string(b)
}

func TestTablerIconsAssets(t *testing.T) {
	h := newTestHandler(t)
	cases := map[string]string{
		"/vendor/tabler-icons/tabler-icons.min.css":          "text/css",
		"/vendor/tabler-icons/fonts/tabler-icons.core.woff2": "font/woff2",
	}
	for path, want := range cases {
		rec := do(h, "GET", path, "")
		if rec.Code != 200 {
			t.Fatalf("%s: status %d", path, rec.Code)
		}
		if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, want) {
			t.Errorf("%s: Content-Type %q, want %q", path, ct, want)
		}
	}
}
