package handler

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"shusendo2/internal/store"
)

func listIncomes(t *testing.T, h http.Handler) []store.Income {
	t.Helper()
	rec := do(h, "GET", "/api/incomes", "")
	var list []store.Income
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	return list
}

func TestIncomesAPI(t *testing.T) {
	h := newTestHandler(t)
	rec := do(h, "GET", "/api/incomes", "")
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Fatalf("空の一覧が違う: %d %s", rec.Code, rec.Body.String())
	}

	// 本文なしは空の行で、受領は空、帰属は家計
	rec = do(h, "POST", "/api/incomes", "")
	if rec.Code != http.StatusCreated || !strings.Contains(rec.Body.String(), `"receiver":[],"attribution":[{"memberId":0,"weight":1}]`) {
		t.Fatalf("既定値が違う: %d %s", rec.Code, rec.Body.String())
	}
	var a store.Income
	if err := json.Unmarshal(rec.Body.Bytes(), &a); err != nil {
		t.Fatal(err)
	}
	rec = do(h, "POST", "/api/incomes", `{"date":"2026-12-25","source":"会社","content":"給与","category":"給与","amount":300000,"receiver":[{"memberId":1,"weight":1}],"attribution":[{"memberId":1,"weight":1}],"note":"賞与","accountMonth":"2026-12"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("追加できない: %d %s", rec.Code, rec.Body.String())
	}
	var b store.Income
	if err := json.Unmarshal(rec.Body.Bytes(), &b); err != nil {
		t.Fatal(err)
	}
	want := store.Income{ID: b.ID, Date: "2026-12-25", Source: "会社", Content: "給与", Category: "給与", Amount: 300000,
		Receiver: []store.Share{{MemberID: 1, Weight: 1}}, Attribution: []store.Share{{MemberID: 1, Weight: 1}}, Note: "賞与", AccountMonth: "2026-12"}
	if !reflect.DeepEqual(b, want) {
		t.Fatalf("追加結果が違う: %+v", b)
	}

	// 更新
	path := "/api/incomes/" + jsonID(a.ID)
	rec = do(h, "PUT", path, `{"source":"銀行","amount":12}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("更新できない: %d %s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &a); err != nil {
		t.Fatal(err)
	}
	if list := listIncomes(t, h); len(list) != 2 || !reflect.DeepEqual(list[0], a) || a.Source != "銀行" || a.Amount != 12 {
		t.Fatalf("更新後の一覧が違う: %+v", list)
	}

	// 不正な値は400で何も変えない
	invalid := []string{
		`{"accountMonth":"2026-1"}`,
		`{"receiver":[{"memberId":0,"weight":1}]}`,
		`{"receiver":[{"memberId":1,"weight":0}]}`,
		`{"receiver":[{"memberId":1,"weight":1},{"memberId":1,"weight":1}]}`,
		`{"attribution":[]}`,
		`{"attribution":[{"memberId":-1,"weight":1}]}`,
		`{"amount":"1"}`,
		`{`,
	}
	before := listIncomes(t, h)
	for _, body := range invalid {
		if rec := do(h, "POST", "/api/incomes", body); rec.Code != http.StatusBadRequest {
			t.Errorf("追加で400にならない: %s %d", body, rec.Code)
		}
		if rec := do(h, "PUT", path, body); rec.Code != http.StatusBadRequest {
			t.Errorf("更新で400にならない: %s %d", body, rec.Code)
		}
	}
	if got := listIncomes(t, h); !reflect.DeepEqual(got, before) {
		t.Fatalf("不正な値で内容が変わった: %+v", got)
	}
	if rec := do(h, "PUT", "/api/incomes/9999", `{}`); rec.Code != http.StatusNotFound {
		t.Fatalf("存在しないIDの更新で404にならない: %d", rec.Code)
	}

	// 並べ替え
	if rec := do(h, "PUT", "/api/incomes/order", "["+jsonID(b.ID)+","+jsonID(a.ID)+"]"); rec.Code != http.StatusNoContent {
		t.Fatalf("並べ替えできない: %d %s", rec.Code, rec.Body.String())
	}
	if list := listIncomes(t, h); len(list) != 2 || list[0].ID != b.ID || list[1].ID != a.ID {
		t.Fatalf("並べ替え後の一覧が違う: %+v", list)
	}
	for _, body := range []string{"[" + jsonID(a.ID) + "," + jsonID(a.ID) + "]", "[9999]", "null", "{"} {
		if rec := do(h, "PUT", "/api/incomes/order", body); rec.Code != http.StatusBadRequest {
			t.Errorf("並べ替えで400にならない: %s %d", body, rec.Code)
		}
	}

	// 削除
	if rec := do(h, "DELETE", path, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("削除できない: %d", rec.Code)
	}
	if rec := do(h, "DELETE", path, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("削除済みIDで404にならない: %d", rec.Code)
	}
	if rec := do(h, "DELETE", "/api/incomes/abc", ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("不正なIDで400にならない: %d", rec.Code)
	}
	if list := listIncomes(t, h); len(list) != 1 || list[0].ID != b.ID {
		t.Fatalf("削除後の一覧が違う: %+v", list)
	}
	// 取引には影響しない
	if rec := do(h, "GET", "/api/transactions", ""); strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Fatalf("取引が変わった: %s", rec.Body.String())
	}
}

func TestIncomeCategoriesAPI(t *testing.T) {
	h := newTestHandler(t)
	rec := do(h, "GET", "/api/income-categories", "")
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Fatalf("空の一覧が違う: %d %s", rec.Code, rec.Body.String())
	}
	rec = do(h, "PUT", "/api/income-categories", `[{"name":"給与","description":"会社から","icon":"cash"},{"name":"利息"}]`)
	if rec.Code != http.StatusOK {
		t.Fatalf("置き換えできない: %d %s", rec.Code, rec.Body.String())
	}
	var list []store.IncomeCategory
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].Name != "給与" || list[0].Icon != "cash" || list[1].Name != "利息" {
		t.Fatalf("置き換え後の一覧が違う: %+v", list)
	}
	if rec := do(h, "GET", "/api/expense-categories", ""); strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Fatalf("支出の分類が変わった: %s", rec.Body.String())
	}
	rec = do(h, "PUT", "/api/income-categories", `[{"id":`+jsonID(list[0].ID)+`,"name":"給与","description":"会社から","icon":"cash","fixed":true},{"id":`+jsonID(list[1].ID)+`,"name":"利息"}]`)
	if rec.Code != http.StatusOK {
		t.Fatalf("固定を保存できない: %d %s", rec.Code, rec.Body.String())
	}
	rec = do(h, "GET", "/api/income-categories", "")
	var fixed []store.IncomeCategory
	if err := json.Unmarshal(rec.Body.Bytes(), &fixed); err != nil {
		t.Fatal(err)
	}
	if len(fixed) != 2 || !fixed[0].Fixed || fixed[1].Fixed {
		t.Fatalf("固定の値が違う: %+v", fixed)
	}
	if rec := do(h, "GET", "/api/expense-categories", ""); strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Fatalf("支出の分類が変わった: %s", rec.Body.String())
	}

	rec = do(h, "POST", "/api/incomes", `{"category":"給与"}`)
	var in store.Income
	if err := json.Unmarshal(rec.Body.Bytes(), &in); err != nil {
		t.Fatal(err)
	}
	rec = do(h, "PUT", "/api/income-categories", `[{"id":`+jsonID(list[0].ID)+`,"name":"給料"}]`)
	if rec.Code != http.StatusOK {
		t.Fatalf("改名できない: %d %s", rec.Code, rec.Body.String())
	}
	if got := listIncomes(t, h); len(got) != 1 || got[0].Category != "給料" {
		t.Fatalf("収入の分類が置き換わらない: %+v", got)
	}

	for _, b := range []string{`[{"name":""}]`, `[{"name":"A","icon":"Bad Icon"}]`, `[{"name":"A"},{"name":"A"}]`, `[{"id":9999,"name":"A"}]`, `{`, `null`, `{"name":"A"}`} {
		if rec := do(h, "PUT", "/api/income-categories", b); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: 400にならない: %d", b, rec.Code)
		}
	}
}

func TestIncomePinsAPI(t *testing.T) {
	h := newTestHandler(t)
	rec := do(h, "GET", "/api/income-pins", "")
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Fatalf("空の一覧が違う: %d %s", rec.Code, rec.Body.String())
	}
	body := `{"source":"会社","content":"給与","category":"給与"}`
	rec = do(h, "POST", "/api/income-pins", body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("追加できない: %d %s", rec.Code, rec.Body.String())
	}
	var added store.IncomePin
	if err := json.Unmarshal(rec.Body.Bytes(), &added); err != nil {
		t.Fatal(err)
	}
	if added.ID == 0 || added.Source != "会社" || added.Content != "給与" || added.Category != "給与" {
		t.Fatalf("追加結果が違う: %+v", added)
	}
	rec = do(h, "POST", "/api/income-pins", body)
	var dup store.IncomePin
	if err := json.Unmarshal(rec.Body.Bytes(), &dup); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusOK || dup != added {
		t.Fatalf("同じ組の扱いが違う: %d %+v", rec.Code, dup)
	}
	if rec := do(h, "POST", "/api/income-pins", `{"source":" "}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("空の組で400にならない: %d", rec.Code)
	}
	if rec := do(h, "POST", "/api/income-pins", `{`); rec.Code != http.StatusBadRequest {
		t.Fatalf("不正なJSONで400にならない: %d", rec.Code)
	}
	if rec := do(h, "GET", "/api/pins", ""); strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Fatalf("支出のピン留めが変わった: %s", rec.Body.String())
	}
	path := "/api/income-pins/" + jsonID(added.ID)
	if rec := do(h, "DELETE", path, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("削除できない: %d", rec.Code)
	}
	if rec := do(h, "DELETE", path, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("存在しないIDで404にならない: %d", rec.Code)
	}
	if rec := do(h, "DELETE", "/api/income-pins/abc", ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("不正なIDで400にならない: %d", rec.Code)
	}
}
