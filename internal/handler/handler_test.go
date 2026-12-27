package handler

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"shusendo2/internal/receipt"
	"shusendo2/internal/store"
)

func newTestHandler(t *testing.T) http.Handler {
	t.Helper()
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	h, err := New(db, nil)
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
	body := `{"date":"2026-12-20","payee":"店","purpose":"食費","unitPrice":150,"taxRate":10,"quantity":2,"note":"メモ","category":"食費"}`
	rec = do(h, "PUT", path, body)
	if rec.Code != http.StatusOK {
		t.Fatalf("更新できない: %d %s", rec.Code, rec.Body.String())
	}

	rec = do(h, "GET", "/api/transactions", "")
	var list []store.Transaction
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	want := store.Transaction{ID: added.ID, Date: "2026-12-20", Payee: "店", Purpose: "食費", UnitPrice: 150, TaxRate: 10, Quantity: 2, Note: "メモ", Category: "食費", Payer: []store.Share{}, Burden: []store.Share{{MemberID: store.HouseholdID, Weight: 1}}}
	if len(list) != 1 || !reflect.DeepEqual(list[0], want) {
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

func TestTransactionSharesAPI(t *testing.T) {
	h := newTestHandler(t)

	// 本文なしの追加は立替が空、負担が家計(memberId 0)
	rec := do(h, "POST", "/api/transactions", "")
	if rec.Code != http.StatusCreated || !strings.Contains(rec.Body.String(), `"payer":[],"burden":[{"memberId":0,"weight":1}]`) {
		t.Fatalf("既定値が違う: %d %s", rec.Code, rec.Body.String())
	}
	var added store.Transaction
	if err := json.Unmarshal(rec.Body.Bytes(), &added); err != nil {
		t.Fatal(err)
	}

	// 追加時に指定できる
	rec = do(h, "POST", "/api/transactions", `{"quantity":1,"payer":[{"memberId":1,"weight":1}],"burden":[{"memberId":1,"weight":2},{"memberId":2,"weight":1}]}`)
	if rec.Code != http.StatusCreated || !strings.Contains(rec.Body.String(), `"payer":[{"memberId":1,"weight":1}],"burden":[{"memberId":1,"weight":2},{"memberId":2,"weight":1}]`) {
		t.Fatalf("指定して追加できない: %d %s", rec.Code, rec.Body.String())
	}

	// 更新して一覧で取得できる
	path := "/api/transactions/" + jsonID(added.ID)
	rec = do(h, "PUT", path, `{"quantity":1,"payer":[{"memberId":1,"weight":2},{"memberId":2,"weight":1}],"burden":[{"memberId":0,"weight":1}]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("更新できない: %d %s", rec.Code, rec.Body.String())
	}
	rec = do(h, "GET", "/api/transactions", "")
	var list []store.Transaction
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	wantPayer := []store.Share{{MemberID: 1, Weight: 2}, {MemberID: 2, Weight: 1}}
	if len(list) != 2 || !reflect.DeepEqual(list[0].Payer, wantPayer) {
		t.Fatalf("一覧が違う: %+v", list)
	}

	// 不正な値は400
	invalid := []string{
		`{"payer":[{"memberId":1,"weight":0}]}`,
		`{"payer":[{"memberId":1,"weight":-2}]}`,
		`{"payer":[{"memberId":1,"weight":1},{"memberId":1,"weight":1}]}`,
		`{"payer":[{"memberId":0,"weight":1}]}`,
		`{"burden":[]}`,
		`{"burden":[{"memberId":0,"weight":1},{"memberId":0,"weight":3}]}`,
		`{"burden":[{"memberId":-1,"weight":1}]}`,
		`{"burden":[{"memberId":1,"weight":"1"}]}`,
	}
	for _, body := range invalid {
		if rec := do(h, "POST", "/api/transactions", body); rec.Code != http.StatusBadRequest {
			t.Fatalf("追加で400にならない: %s %d", body, rec.Code)
		}
		if rec := do(h, "PUT", path, body); rec.Code != http.StatusBadRequest {
			t.Fatalf("更新で400にならない: %s %d", body, rec.Code)
		}
	}
	rec = do(h, "GET", "/api/transactions", "")
	list = nil
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || !reflect.DeepEqual(list[0].Payer, wantPayer) {
		t.Fatalf("不正な値で内容が変わった: %+v", list)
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

func TestExpenseCategoriesAPI(t *testing.T) {
	h := newTestHandler(t)

	rec := do(h, "GET", "/api/expense-categories", "")
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Fatalf("空の一覧が違う: %d %s", rec.Code, rec.Body.String())
	}

	rec = do(h, "PUT", "/api/expense-categories", `[{"name":"食費","description":"食べ物"},{"name":"日用品"}]`)
	if rec.Code != http.StatusOK {
		t.Fatalf("置き換えできない: %d %s", rec.Code, rec.Body.String())
	}
	var list []store.ExpenseCategory
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].Name != "食費" || list[0].Description != "食べ物" || list[1].Name != "日用品" {
		t.Fatalf("置き換え後の一覧が違う: %+v", list)
	}

	rec = do(h, "PUT", "/api/expense-categories", `[{"name":"食費","icon":" shopping-cart "}]`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"icon":"shopping-cart"`) {
		t.Fatalf("アイコンを保存できない: %d %s", rec.Code, rec.Body.String())
	}
	rec = do(h, "PUT", "/api/expense-categories", `[{"name":"食費","description":"食べ物"},{"name":"日用品"}]`)
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "shopping-cart") {
		t.Fatalf("アイコン省略で空にならない: %d %s", rec.Code, rec.Body.String())
	}
	rec = do(h, "PUT", "/api/expense-categories", `[{"name":"食費","fixed":true},{"name":"日用品"}]`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"name":"食費","description":"","icon":"","fixed":true`) ||
		!strings.Contains(rec.Body.String(), `"name":"日用品","description":"","icon":"","fixed":false`) {
		t.Fatalf("固定を保存できない: %d %s", rec.Code, rec.Body.String())
	}
	if rec := do(h, "GET", "/api/expense-categories", ""); !strings.Contains(rec.Body.String(), `"name":"食費","description":"","icon":"","fixed":true`) {
		t.Fatalf("固定を読めない: %s", rec.Body.String())
	}
	rec = do(h, "PUT", "/api/expense-categories", `[{"name":"食費","description":"食べ物"},{"name":"日用品"}]`)
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), `"fixed":true`) {
		t.Fatalf("固定の省略で false にならない: %d %s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}

	// 食費を使う取引を作り、食費を改名・日用品を削除する
	rec = do(h, "POST", "/api/transactions", `{"category":"食費"}`)
	var tr store.Transaction
	if err := json.Unmarshal(rec.Body.Bytes(), &tr); err != nil {
		t.Fatal(err)
	}
	rec = do(h, "POST", "/api/transactions", `{"category":"日用品"}`)
	var tr2 store.Transaction
	if err := json.Unmarshal(rec.Body.Bytes(), &tr2); err != nil {
		t.Fatal(err)
	}
	body := `[{"id":` + jsonID(list[0].ID) + `,"name":"食料品","description":"食べ物"}]`
	rec = do(h, "PUT", "/api/expense-categories", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("改名できない: %d %s", rec.Code, rec.Body.String())
	}

	rec = do(h, "GET", "/api/expense-categories", "")
	var got []store.ExpenseCategory
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0] != (store.ExpenseCategory{ID: list[0].ID, Name: "食料品", Description: "食べ物"}) {
		t.Fatalf("改名後の一覧が違う: %+v", got)
	}
	rec = do(h, "GET", "/api/transactions", "")
	var trs []store.Transaction
	if err := json.Unmarshal(rec.Body.Bytes(), &trs); err != nil {
		t.Fatal(err)
	}
	cats := map[int64]string{}
	for _, x := range trs {
		cats[x.ID] = x.Category
	}
	if cats[tr.ID] != "食料品" || cats[tr2.ID] != "日用品" {
		t.Fatalf("取引の分類が違う: %+v", trs)
	}

	// 異常系
	for _, b := range []string{`[{"name":""}]`, `[{"name":"A","icon":"Bad Icon"}]`, `[{"name":"A"},{"name":"A"}]`, `[{"id":9999,"name":"A"}]`, `{`, `null`, `{"name":"A"}`} {
		if rec := do(h, "PUT", "/api/expense-categories", b); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: 400にならない: %d", b, rec.Code)
		}
	}
}

func TestPinsAPI(t *testing.T) {
	h := newTestHandler(t)
	rec := do(h, "GET", "/api/pins", "")
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Fatalf("空の一覧が違う: %d %s", rec.Code, rec.Body.String())
	}
	body := `{"payee":"大家","purpose":"家賃","category":"住居"}`
	rec = do(h, "POST", "/api/pins", body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("追加できない: %d %s", rec.Code, rec.Body.String())
	}
	var added store.Pin
	if err := json.Unmarshal(rec.Body.Bytes(), &added); err != nil {
		t.Fatal(err)
	}
	if added.ID == 0 || added.Payee != "大家" || added.Purpose != "家賃" || added.Category != "住居" {
		t.Fatalf("追加結果が違う: %+v", added)
	}
	// 同じ組は200で既存を返す
	rec = do(h, "POST", "/api/pins", body)
	var dup store.Pin
	if err := json.Unmarshal(rec.Body.Bytes(), &dup); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusOK || dup != added {
		t.Fatalf("同じ組の扱いが違う: %d %+v", rec.Code, dup)
	}
	if rec := do(h, "POST", "/api/pins", `{"payee":"","purpose":" "}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("空の組で400にならない: %d", rec.Code)
	}
	if rec := do(h, "POST", "/api/pins", `{`); rec.Code != http.StatusBadRequest {
		t.Fatalf("不正なJSONで400にならない: %d", rec.Code)
	}
	rec = do(h, "GET", "/api/pins", "")
	var list []store.Pin
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0] != added {
		t.Fatalf("一覧が違う: %+v", list)
	}
	path := "/api/pins/" + jsonID(added.ID)
	if rec := do(h, "DELETE", path, ""); rec.Code != http.StatusNoContent || rec.Body.Len() != 0 {
		t.Fatalf("削除できない: %d %s", rec.Code, rec.Body.String())
	}
	if rec := do(h, "DELETE", path, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("存在しないIDで404にならない: %d", rec.Code)
	}
	if rec := do(h, "DELETE", "/api/pins/abc", ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("不正なIDで400にならない: %d", rec.Code)
	}
}

func TestMembersAPI(t *testing.T) {
	h := newTestHandler(t)

	rec := do(h, "GET", "/api/members", "")
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Fatalf("空の一覧が違う: %d %s", rec.Code, rec.Body.String())
	}
	rec = do(h, "PUT", "/api/members", `[{"name":"A"},{"name":"B"}]`)
	if rec.Code != http.StatusOK {
		t.Fatalf("置き換えできない: %d %s", rec.Code, rec.Body.String())
	}
	var list []store.Member
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].Name != "A" || list[1].Name != "B" || list[0].ID == 0 {
		t.Fatalf("置き換え後の一覧が違う: %+v", list)
	}
	rec = do(h, "GET", "/api/members", "")
	if !strings.Contains(rec.Body.String(), `"name":"B"`) {
		t.Fatalf("取得結果が違う: %s", rec.Body.String())
	}
	for _, body := range []string{`null`, `{}`, `[{"name":""}]`, `[{"name":"X"},{"name":"X"}]`, `[{"id":9999,"name":"X"}]`, `x`} {
		if rec := do(h, "PUT", "/api/members", body); rec.Code != http.StatusBadRequest {
			t.Fatalf("%s が400にならない: %d", body, rec.Code)
		}
	}
}

func TestMemberIconAPI(t *testing.T) {
	h := newTestHandler(t)
	rec := do(h, "PUT", "/api/members", `[{"name":"A"}]`)
	var list []store.Member
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	id := jsonID(list[0].ID)
	if list[0].Icon != "" {
		t.Fatalf("未設定のアイコンが空でない: %+v", list[0])
	}
	if rec := do(h, "GET", "/api/members/"+id+"/icon", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("未設定のアイコンが404にならない: %d", rec.Code)
	}

	png := "\x89PNG\r\n\x1a\n" + strings.Repeat("\x00", 16)
	rec = do(h, "PUT", "/api/members/"+id+"/icon", png)
	if rec.Code != http.StatusOK {
		t.Fatalf("アイコンを設定できない: %d %s", rec.Code, rec.Body.String())
	}
	var m store.Member
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatal(err)
	}
	if m.ID != list[0].ID || !strings.HasPrefix(m.Icon, "/api/members/"+id+"/icon") {
		t.Fatalf("設定後のメンバーが違う: %+v", m)
	}
	rec = do(h, "GET", m.Icon, "")
	if rec.Code != http.StatusOK || rec.Body.String() != png || rec.Header().Get("Content-Type") != "image/png" {
		t.Fatalf("アイコンの取得結果が違う: %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	rec = do(h, "GET", "/api/members", "")
	if !strings.Contains(rec.Body.String(), `"icon":"`+m.Icon+`"`) {
		t.Fatalf("一覧にアイコンのURLが無い: %s", rec.Body.String())
	}

	for _, c := range []struct {
		path, body string
		code       int
	}{
		{"/api/members/9999/icon", png, http.StatusNotFound},
		{"/api/members/x/icon", png, http.StatusBadRequest},
		{"/api/members/" + id + "/icon", "", http.StatusBadRequest},
		{"/api/members/" + id + "/icon", "text", http.StatusUnsupportedMediaType},
		{"/api/members/" + id + "/icon", png + strings.Repeat("\x00", 1<<20), http.StatusRequestEntityTooLarge},
	} {
		if rec := do(h, "PUT", c.path, c.body); rec.Code != c.code {
			t.Fatalf("%s (%dバイト) が %d にならない: %d", c.path, len(c.body), c.code, rec.Code)
		}
	}
	// 失敗した設定でアイコンは変わらない
	if rec := do(h, "GET", m.Icon, ""); rec.Body.String() != png {
		t.Fatal("失敗した設定でアイコンが変わった")
	}
}

// 計上月は追加・更新で保存され一覧で返る。形式が不正なら400で、何も変わらない。
func TestTransactionAccountMonthAPI(t *testing.T) {
	h := newTestHandler(t)

	rec := do(h, "POST", "/api/transactions", `{"accountMonth":"2026-02"}`)
	if rec.Code != http.StatusCreated || !strings.Contains(rec.Body.String(), `"accountMonth":"2026-02"`) {
		t.Fatalf("計上月を指定して追加できない: %d %s", rec.Code, rec.Body.String())
	}
	var added store.Transaction
	if err := json.Unmarshal(rec.Body.Bytes(), &added); err != nil {
		t.Fatal(err)
	}
	path := "/api/transactions/" + jsonID(added.ID)
	if rec := do(h, "PUT", path, `{"date":"2026-01-20","quantity":1,"accountMonth":"2026-03"}`); rec.Code != http.StatusOK {
		t.Fatalf("更新できない: %d %s", rec.Code, rec.Body.String())
	}

	for _, m := range []string{"2026-1", "2026-13", "202603", "2026/03", "x"} {
		body := `{"quantity":1,"accountMonth":"` + m + `"}`
		if rec := do(h, "POST", "/api/transactions", body); rec.Code != http.StatusBadRequest {
			t.Fatalf("%s の追加で400にならない: %d", m, rec.Code)
		}
		if rec := do(h, "PUT", path, body); rec.Code != http.StatusBadRequest {
			t.Fatalf("%s の更新で400にならない: %d", m, rec.Code)
		}
	}

	rec = do(h, "GET", "/api/transactions", "")
	var list []store.Transaction
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Date != "2026-01-20" || list[0].AccountMonth != "2026-03" {
		t.Fatalf("一覧が違う: %+v", list)
	}
}

func TestImportTransactionsAPI(t *testing.T) {
	h := newTestHandler(t)
	rec := do(h, "POST", "/api/transactions/import", `[{"date":"2026-12-02","payee":"B"},{"date":"2026-12-01","payee":"A","accountMonth":"2027-01"}]`)
	if rec.Code != 201 {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	var got []store.Transaction
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Payee != "B" || got[1].Payee != "A" || got[0].ID == 0 || got[1].ID == 0 {
		t.Fatalf("返り値が違う: %+v", got)
	}

	rec = do(h, "POST", "/api/transactions/import", `[]`)
	if rec.Code != 201 || strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Fatalf("空配列: %d %s", rec.Code, rec.Body)
	}

	for _, body := range []string{`null`, `{}`, `x`, `[{"payee":"C"},{"accountMonth":"bad"}]`, `[{"payee":"C"},{"payer":[{"memberId":1,"weight":0}]}]`} {
		if rec := do(h, "POST", "/api/transactions/import", body); rec.Code != 400 {
			t.Fatalf("%s: status = %d", body, rec.Code)
		}
	}

	rec = do(h, "GET", "/api/transactions", "")
	var list []store.Transaction
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || len(list) != 2 {
		t.Fatalf("保存件数が違う: %s %v", rec.Body, err)
	}
}

// waitReceipts は読み取りが全部終わるまで待ち、一覧を返す。
func waitReceipts(t *testing.T, h http.Handler) []receipt.Job {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		rec := do(h, "GET", "/api/receipts", "")
		var list []receipt.Job
		if err := json.Unmarshal(rec.Body.Bytes(), &list); rec.Code != http.StatusOK || err != nil {
			t.Fatalf("一覧を取得できない: %d %s", rec.Code, rec.Body)
		}
		busy := false
		for _, j := range list {
			busy = busy || j.Status == receipt.StatusWaiting || j.Status == receipt.StatusReading
		}
		if !busy {
			return list
		}
		if time.Now().After(deadline) {
			t.Fatalf("読み取りが終わらない: %+v", list)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// レシート: 設定が無ければ503。取り込むと202を返して裏で読み取り、画像の取得・再試行・削除ができる。
func TestReceiptsAPI(t *testing.T) {
	unset := newTestHandler(t)
	for _, method := range []string{"GET", "POST"} {
		if rec := do(unset, method, "/api/receipts", ""); rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("未設定の %s が503にならない: %d", method, rec.Code)
		}
	}

	// 書き写し・行の分類・店と日付・品名の補完の順に呼ばれる
	var broken atomic.Bool
	broken.Store(true)
	var calls atomic.Int64
	replies := []string{
		"店\n牛乳 ¥198\n小計 ¥198\n税 ¥15\n合計 ¥213",
		`{"1: 店":"other","2: 牛乳 ¥198":"item","3: 小計 ¥198":"subtotal","4: 税 ¥15":"tax","5: 合計 ¥213":"total"}`,
		`{"chain":"店","branch":"","date":"2026-12-20"}`,
		`{"1: 牛乳":"牛乳"}`,
	}
	ollama := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		content := "JSONでない"
		if !broken.Load() {
			content = replies[(calls.Add(1)-1)%4]
		}
		writeJSON(w, http.StatusOK, map[string]any{"message": map[string]any{"role": "assistant", "content": content}, "done": true})
	}))
	defer ollama.Close()
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	rq := receipt.NewQueue(receipt.NewReader(ollama.URL, "m", func() ([]string, error) { return nil, nil }))
	defer rq.Close()
	h, err := New(db, rq)
	if err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewGray(image.Rect(0, 0, 20, 40))); err != nil {
		t.Fatal(err)
	}
	img := buf.String()
	for _, c := range []struct {
		name, body string
		code       int
	}{
		{"空", "", http.StatusBadRequest},
		{"対応外", "text", http.StatusUnsupportedMediaType},
		{"GIF", "GIF89a" + strings.Repeat("\x00", 16), http.StatusUnsupportedMediaType},
		{"壊れた画像", "\x89PNG\r\n\x1a\nbroken", http.StatusBadRequest},
		{"壊れたPDF", "%PDF-1.4\nbroken", http.StatusBadRequest},
		{"大きすぎる", img + strings.Repeat("\x00", 20<<20), http.StatusRequestEntityTooLarge},
	} {
		if rec := do(h, "POST", "/api/receipts", c.body); rec.Code != c.code {
			t.Fatalf("%s が %d にならない: %d %s", c.name, c.code, rec.Code, rec.Body)
		}
	}

	rec := do(h, "POST", "/api/receipts", img)
	var added []receipt.Job
	if err := json.Unmarshal(rec.Body.Bytes(), &added); rec.Code != http.StatusAccepted || err != nil || len(added) != 1 {
		t.Fatalf("取り込めない: %d %s", rec.Code, rec.Body)
	}
	path := fmt.Sprintf("/api/receipts/%d", added[0].ID)
	if list := waitReceipts(t, h); len(list) != 1 || list[0].Status != receipt.StatusFailed || list[0].Error == "" {
		t.Fatalf("解釈できない応答が失敗にならない: %+v", list)
	}

	broken.Store(false)
	if rec := do(h, "POST", path+"/retry", ""); rec.Code != http.StatusNoContent {
		t.Fatalf("再試行できない: %d %s", rec.Code, rec.Body)
	}
	waitReceipts(t, h)
	want := fmt.Sprintf(`[{"id":%d,"status":"done","receipt":{"date":"2026-12-20","payee":"店","items":[{"purpose":"牛乳","unitPrice":198,"quantity":1},{"purpose":"消費税","unitPrice":15,"quantity":1}],"total":213}}]`, added[0].ID)
	if rec := do(h, "GET", "/api/receipts", ""); strings.TrimSpace(rec.Body.String()) != want {
		t.Fatalf("読み取り結果が違う: %s", rec.Body)
	}
	if rec := do(h, "POST", path+"/retry", ""); rec.Code != http.StatusConflict {
		t.Fatalf("成功したものの再試行が409にならない: %d", rec.Code)
	}
	if rec := do(h, "GET", path+"/image", ""); rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/jpeg" || rec.Body.Len() == 0 {
		t.Fatalf("画像を取得できない: %d %v", rec.Code, rec.Header())
	}
	if rec := do(h, "DELETE", path, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("削除できない: %d", rec.Code)
	}
	for _, c := range [][2]string{{"GET", path + "/image"}, {"POST", path + "/retry"}, {"DELETE", path}} {
		if rec := do(h, c[0], c[1], ""); rec.Code != http.StatusNotFound {
			t.Fatalf("消した後の %s %s が404にならない: %d", c[0], c[1], rec.Code)
		}
	}
	if rec := do(h, "DELETE", "/api/receipts/x", ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("不正なIDが400にならない: %d", rec.Code)
	}
}

func TestReorderTransactionsAPI(t *testing.T) {
	h := newTestHandler(t)
	rec := do(h, "POST", "/api/transactions/import", `[{"payee":"A"},{"payee":"B"},{"payee":"C"},{"payee":"D"}]`)
	if rec.Code != 201 {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	var added []store.Transaction
	if err := json.Unmarshal(rec.Body.Bytes(), &added); err != nil {
		t.Fatal(err)
	}
	a, b, c, d := added[0].ID, added[1].ID, added[2].ID, added[3].ID
	order := func() string {
		t.Helper()
		rec := do(h, "GET", "/api/transactions", "")
		var list []store.Transaction
		if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
			t.Fatal(err)
		}
		s := ""
		for _, tr := range list {
			s += tr.Payee
		}
		return s
	}

	// D と B だけを送る。A と C の位置は変わらない
	rec = do(h, "PUT", "/api/transactions/order", fmt.Sprintf("[%d,%d]", d, b))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	if got := order(); got != "ADCB" {
		t.Fatalf("並べ替え後の並びが違う: %s", got)
	}

	// PUTで更新しても並びは変わらない
	if rec := do(h, "PUT", fmt.Sprintf("/api/transactions/%d", a), `{"payee":"A","date":"2030-01-01"}`); rec.Code != 200 {
		t.Fatalf("更新: %d %s", rec.Code, rec.Body)
	}
	if got := order(); got != "ADCB" {
		t.Fatalf("更新で並びが変わった: %s", got)
	}

	for _, body := range []string{`null`, `{}`, `x`, `[1.5]`, fmt.Sprintf("[%d,%d,%d]", c, a, c), fmt.Sprintf("[%d,%d,9999]", c, a)} {
		if rec := do(h, "PUT", "/api/transactions/order", body); rec.Code != 400 {
			t.Fatalf("%s: status = %d", body, rec.Code)
		}
		if got := order(); got != "ADCB" {
			t.Fatalf("%s で並びが変わった: %s", body, got)
		}
	}
}
