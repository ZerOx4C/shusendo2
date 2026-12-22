package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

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

func TestCategoriesAPI(t *testing.T) {
	h := newTestHandler(t)

	rec := do(h, "GET", "/api/categories", "")
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Fatalf("空の一覧が違う: %d %s", rec.Code, rec.Body.String())
	}

	rec = do(h, "PUT", "/api/categories", `[{"name":"食費","description":"食べ物"},{"name":"日用品"}]`)
	if rec.Code != http.StatusOK {
		t.Fatalf("置き換えできない: %d %s", rec.Code, rec.Body.String())
	}
	var list []store.Category
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].Name != "食費" || list[0].Description != "食べ物" || list[1].Name != "日用品" {
		t.Fatalf("置き換え後の一覧が違う: %+v", list)
	}

	rec = do(h, "PUT", "/api/categories", `[{"name":"食費","icon":" shopping-cart "}]`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"icon":"shopping-cart"`) {
		t.Fatalf("アイコンを保存できない: %d %s", rec.Code, rec.Body.String())
	}
	rec = do(h, "PUT", "/api/categories", `[{"name":"食費","description":"食べ物"},{"name":"日用品"}]`)
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "shopping-cart") {
		t.Fatalf("アイコン省略で空にならない: %d %s", rec.Code, rec.Body.String())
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
	rec = do(h, "PUT", "/api/categories", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("改名できない: %d %s", rec.Code, rec.Body.String())
	}

	rec = do(h, "GET", "/api/categories", "")
	var got []store.Category
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0] != (store.Category{ID: list[0].ID, Name: "食料品", Description: "食べ物"}) {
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
		if rec := do(h, "PUT", "/api/categories", b); rec.Code != http.StatusBadRequest {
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

// レシート読み取り: 設定が無ければ503、本文の検査で400/413/415、LLMの失敗は502。
func TestReadReceiptsAPI(t *testing.T) {
	if rec := do(newTestHandler(t), "POST", "/api/receipts/read", "\x89PNG\r\n\x1a\n"); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("未設定が503にならない: %d", rec.Code)
	}

	var content atomic.Value
	content.Store(`{"date":"2026-12-20","payee":"店","items":[{"purpose":"牛乳","unitPrice":198,"quantity":1}],"taxExcluded":true,"taxAmount":15}`)
	ollama := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/chat" {
			http.NotFound(w, r)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"message": map[string]any{"role": "assistant", "content": content.Load()}, "done": true})
	}))
	defer ollama.Close()
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	h, err := New(db, receipt.NewReader(ollama.URL, "m"))
	if err != nil {
		t.Fatal(err)
	}

	png := "\x89PNG\r\n\x1a\n" + strings.Repeat("\x00", 16)
	rec := do(h, "POST", "/api/receipts/read", png)
	want := `{"receipts":[{"date":"2026-12-20","payee":"店","items":[{"purpose":"牛乳","unitPrice":198,"quantity":1},{"purpose":"消費税","unitPrice":15,"quantity":1}]}]}`
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != want {
		t.Fatalf("読み取り結果が違う: %d %s", rec.Code, rec.Body.String())
	}

	for _, c := range []struct {
		name, body string
		code       int
	}{
		{"空", "", http.StatusBadRequest},
		{"対応外", "text", http.StatusUnsupportedMediaType},
		{"GIF", "GIF89a" + strings.Repeat("\x00", 16), http.StatusUnsupportedMediaType},
		{"壊れたPDF", "%PDF-1.4\nbroken", http.StatusBadRequest},
		{"大きすぎる", png + strings.Repeat("\x00", 20<<20), http.StatusRequestEntityTooLarge},
	} {
		if rec := do(h, "POST", "/api/receipts/read", c.body); rec.Code != c.code {
			t.Fatalf("%s が %d にならない: %d %s", c.name, c.code, rec.Code, rec.Body.String())
		}
	}

	content.Store("JSONでない")
	if rec := do(h, "POST", "/api/receipts/read", png); rec.Code != http.StatusBadGateway || rec.Body.Len() == 0 {
		t.Fatalf("解釈できない応答が502にならない: %d", rec.Code)
	}
	ollama.Close()
	if rec := do(h, "POST", "/api/receipts/read", png); rec.Code != http.StatusBadGateway {
		t.Fatalf("接続できないLLMが502にならない: %d", rec.Code)
	}
}
