package handler

import (
	"net/http"
	"strings"
	"testing"
)

func TestMonthStatesAPI(t *testing.T) {
	h := newTestHandler(t)
	rec := do(h, "GET", "/api/month-states", "")
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Fatalf("空の一覧が違う: %d %s", rec.Code, rec.Body.String())
	}
	rec = do(h, "PUT", "/api/month-states/2026-12", `{"state":"agreed"}`)
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"month":"2026-12","state":"agreed"}` {
		t.Fatalf("設定が違う: %d %s", rec.Code, rec.Body.String())
	}
	rec = do(h, "GET", "/api/month-states", "")
	if strings.TrimSpace(rec.Body.String()) != `[{"month":"2026-12","state":"agreed"}]` {
		t.Fatalf("一覧が違う: %s", rec.Body.String())
	}
	for _, c := range [][2]string{{"2026-13", `{"state":"agreed"}`}, {"abc", `{"state":"agreed"}`}, {"2026-12", `{"state":"x"}`}, {"2026-12", `{`}, {"2026-12", ``}} {
		if rec := do(h, "PUT", "/api/month-states/"+c[0], c[1]); rec.Code != http.StatusBadRequest {
			t.Fatalf("%v は400のはず: %d", c, rec.Code)
		}
	}
	if rec := do(h, "GET", "/api/month-states", ""); !strings.Contains(rec.Body.String(), "agreed") {
		t.Fatalf("不正入力で変わった: %s", rec.Body.String())
	}
	do(h, "PUT", "/api/month-states/2026-12", `{"state":"open"}`)
	if rec := do(h, "GET", "/api/month-states", ""); strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Fatalf("open で消えない: %s", rec.Body.String())
	}
}
