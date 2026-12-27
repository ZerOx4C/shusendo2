package receipt

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
)

// testPDF はページごとに文字列を1つ描いた、指定ページ数のPDFを作る。
func testPDF(pages int) []byte {
	var objs []string
	kids := make([]string, pages)
	for i := range pages {
		kids[i] = fmt.Sprintf("%d 0 R", 4+i*2)
	}
	objs = append(objs,
		"<< /Type /Catalog /Pages 2 0 R >>",
		fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), pages),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
	)
	for i := range pages {
		content := fmt.Sprintf("BT /F1 24 Tf 20 100 Td (Page %d) Tj ET", i+1)
		objs = append(objs,
			fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Resources << /Font << /F1 3 0 R >> >> /Contents %d 0 R >>", 5+i*2),
			fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(content), content),
		)
	}
	var b bytes.Buffer
	b.WriteString("%PDF-1.4\n")
	offsets := make([]int, len(objs))
	for i, o := range objs {
		offsets[i] = b.Len()
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(objs)+1)
	for _, off := range offsets {
		fmt.Fprintf(&b, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, xref)
	return b.Bytes()
}

// mockOllama は /api/chat を受けて、呼ばれた順に contents の内容を返すモックサーバー。
// 受け取った要求は reqs に貯める。
type mockOllama struct {
	mu       sync.Mutex
	contents []string
	reqs     []chatRequest
}

func (m *mockOllama) start(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/chat" {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		var req chatRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		m.mu.Lock()
		n := len(m.reqs)
		m.reqs = append(m.reqs, req)
		content := m.contents[n%len(m.contents)]
		m.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model":   req.Model,
			"message": map[string]any{"role": "assistant", "content": content},
			"done":    true,
		})
	}))
	t.Cleanup(srv.Close)
	return srv
}

// noNames は過去の品名が無いことを表す。
func noNames() ([]string, error) { return nil, nil }

// 書き写し・行の分類・店と日付・品名の補完の順に尋ね、明細を組み立てる。
func TestReadImage(t *testing.T) {
	m := &mockOllama{contents: []string{
		"スーパーA\n東店 TEL:00-0000\n\n 牛乳 & \"卵\" ¥198 \n合計 ¥198\n",
		`{"1: スーパーA":"other","2: 東店 TEL:00-0000":"other","3: 牛乳 & \"卵\" ¥198":"item","4: 合計 ¥198":"total"}`,
		`{"chain":" スーパーA ","branch":"東店","date":"2026/12/20"}`,
		`{"1: 牛乳 & \"卵\"":" 牛乳 & \"卵焼き\" "}`,
	}}
	srv := m.start(t)
	img := []byte("\x89PNG\r\n\x1a\nimage")
	got, err := NewReader(srv.URL+"/", "vision", func() ([]string, error) { return []string{"卵焼き"}, nil }).Read(context.Background(), img)
	if err != nil {
		t.Fatal(err)
	}
	total := int64(198)
	want := Receipt{Date: "2026-12-20", Payee: "スーパーA 東店", Items: []Item{{Purpose: `牛乳 & "卵焼き"`, UnitPrice: 198, Quantity: 1}}, Total: &total}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("結果が違う: %+v", got)
	}
	if len(m.reqs) != 4 {
		t.Fatalf("呼び出し回数が違う: %d", len(m.reqs))
	}
	for i, req := range m.reqs {
		if req.Model != "vision" || req.Stream || len(req.Messages) != 1 || (len(req.Format) == 0) != (i == 0) || (len(req.Messages[0].Images) == 1) != (i == 0) {
			t.Fatalf("%d回目の要求が違う: %+v", i+1, req)
		}
	}
	if m.reqs[0].Messages[0].Images[0] != base64.StdEncoding.EncodeToString(img) {
		t.Fatal("画像が送られていない")
	}
	if p := m.reqs[2].Messages[0].Content; !strings.Contains(p, "東店 TEL") || strings.Contains(p, "牛乳") {
		t.Fatalf("店を尋ねる文章に明細が混ざっているか、店の行が無い: %s", p)
	}
}

// 割引と消費税は補完を頼まない。補完できないときや答えが空のときは、読み取ったままにする。
func TestComplete(t *testing.T) {
	items := func() []Item {
		return []Item{{"ベビーチ", 98, 1}, {"割引 5%", -5, 1}, {"舞茸", 100, 1}, {taxPurpose, 15, 1}}
	}
	m := &mockOllama{contents: []string{`{"1: ベビーチ":"ベビーチーズ","2: 舞茸":""}`}}
	got := items()
	if err := NewReader(m.start(t).URL, "m", noNames).complete(context.Background(), got); err != nil {
		t.Fatal(err)
	}
	want := items()
	want[0].Purpose = "ベビーチーズ"
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("結果が違う: %+v", got)
	}
	if f := string(m.reqs[0].Format); strings.Contains(f, "割引") || strings.Contains(f, taxPurpose) {
		t.Fatalf("割引か消費税の補完を頼んでいる: %s", f)
	}

	got = items()
	bad := &mockOllama{contents: []string{"読めない"}}
	if err := NewReader(bad.start(t).URL, "m", noNames).complete(context.Background(), got); err == nil || !reflect.DeepEqual(got, items()) {
		t.Fatalf("失敗したのに書き換わったか、エラーにならない: %+v %v", got, err)
	}
}

// 分類のキーは、10行以上あっても行の順に並ぶ。
func TestClassifySchemaOrder(t *testing.T) {
	keys := make([]string, 12)
	for i := range keys {
		keys[i] = fmt.Sprintf("%d: 行", i+1)
	}
	schema, err := classifySchema(keys)
	if err != nil || !json.Valid(schema) {
		t.Fatalf("JSONにならない: %s %v", schema, err)
	}
	pos := -1
	for _, k := range keys {
		p := strings.Index(string(schema), `"`+k+`":`)
		if p <= pos {
			t.Fatalf("%q の順番が違う: %s", k, schema)
		}
		pos = p
	}
}

func TestJoinPayee(t *testing.T) {
	for _, c := range [][3]string{{"店A", "東店", "店A 東店"}, {"店A 東店", "東店", "店A 東店"}, {"店A", "", "店A"}, {"", "東店", "東店"}} {
		if got := joinPayee(c[0], c[1]); got != c[2] {
			t.Errorf("%q になった(想定 %q)", got, c[2])
		}
	}
}

func TestReadLLMErrors(t *testing.T) {
	errSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":"model \"m\" not found"}`))
	}))
	defer errSrv.Close()
	badSrv := (&mockOllama{contents: []string{"読めない"}}).start(t)
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()

	for name, url := range map[string]string{
		"エラー応答":  errSrv.URL,
		"解釈できない": badSrv.URL,
		"接続できない": closed.URL,
	} {
		_, err := NewReader(url, "m", noNames).Read(context.Background(), []byte("x"))
		var le *LLMError
		if !errors.As(err, &le) {
			t.Fatalf("%s: LLMError にならない: %v", name, err)
		}
	}
}

func TestNormalizeDate(t *testing.T) {
	for in, want := range map[string]string{
		"2026-12-20":     "2026-12-20",
		"2026/1/5":       "2026-01-05",
		"2026年12月20日(日)": "2026-12-20",
		"2026-02-30":     "",
		"12/20":          "",
		"":               "",
	} {
		if got := normalizeDate(in); got != want {
			t.Errorf("%q: %q になった(想定 %q)", in, got, want)
		}
	}
}
