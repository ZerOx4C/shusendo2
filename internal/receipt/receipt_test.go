package receipt

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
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

func TestReadImage(t *testing.T) {
	m := &mockOllama{contents: []string{`{"date":"2026/12/20","payee":" スーパーA ","items":[{"purpose":"牛乳","unitPrice":198,"quantity":2},{"purpose":"値引","unitPrice":-20.0,"quantity":0}],"taxExcluded":false,"taxAmount":0}`}}
	srv := m.start(t)
	img := []byte("\x89PNG\r\n\x1a\nimage")
	list, err := NewReader(srv.URL+"/", "vision").Read(context.Background(), img, "image/png")
	if err != nil {
		t.Fatal(err)
	}
	want := []Receipt{{Date: "2026-12-20", Payee: "スーパーA", Items: []Item{
		{Purpose: "牛乳", UnitPrice: 198, Quantity: 2},
		{Purpose: "値引", UnitPrice: -20, Quantity: 1},
	}}}
	if !reflect.DeepEqual(list, want) {
		t.Fatalf("結果が違う: %+v", list)
	}
	if len(m.reqs) != 1 {
		t.Fatalf("呼び出し回数が違う: %d", len(m.reqs))
	}
	req := m.reqs[0]
	if req.Model != "vision" || req.Stream || len(req.Format) == 0 || len(req.Messages) != 1 {
		t.Fatalf("要求が違う: %+v", req)
	}
	if imgs := req.Messages[0].Images; len(imgs) != 1 || imgs[0] != base64.StdEncoding.EncodeToString(img) {
		t.Fatalf("画像が送られていない: %v", imgs)
	}
}

// 税別のレシートは消費税の行が明細の末尾に付く。
func TestReadTaxExcluded(t *testing.T) {
	m := &mockOllama{contents: []string{`{"date":"","payee":"店","items":[{"purpose":"パン","unitPrice":100,"quantity":1}],"taxExcluded":true,"taxAmount":8}`}}
	srv := m.start(t)
	list, err := NewReader(srv.URL, "m").Read(context.Background(), []byte("x"), "image/jpeg")
	if err != nil {
		t.Fatal(err)
	}
	want := []Item{{Purpose: "パン", UnitPrice: 100, Quantity: 1}, {Purpose: "消費税", UnitPrice: 8, Quantity: 1}}
	if len(list) != 1 || !reflect.DeepEqual(list[0].Items, want) || list[0].Date != "" {
		t.Fatalf("結果が違う: %+v", list)
	}
}

// PDFはページごとに画像にして送り、ページ順にレシートを返す。
func TestReadPDF(t *testing.T) {
	m := &mockOllama{contents: []string{
		`{"date":"2026-12-01","payee":"1枚目","items":[],"taxExcluded":false,"taxAmount":0}`,
		`{"date":"2026-12-02","payee":"2枚目","items":[],"taxExcluded":false,"taxAmount":0}`,
		`{"date":"2026-12-03","payee":"3枚目","items":[],"taxExcluded":false,"taxAmount":0}`,
	}}
	srv := m.start(t)
	list, err := NewReader(srv.URL, "m").Read(context.Background(), testPDF(3), "application/pdf")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 3 {
		t.Fatalf("ページ数分のレシートが返らない: %+v", list)
	}
	for i, rc := range list {
		if rc.Payee != fmt.Sprintf("%d枚目", i+1) || rc.Items == nil {
			t.Fatalf("%d件目が違う: %+v", i, rc)
		}
	}
	for i, req := range m.reqs {
		data, err := base64.StdEncoding.DecodeString(req.Messages[0].Images[0])
		if err != nil {
			t.Fatal(err)
		}
		img, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			t.Fatalf("%dページ目がPNGでない: %v", i+1, err)
		}
		// 200ptの正方形を200DPIで描くと約556px
		if w := img.Bounds().Dx(); w < 500 || w > 600 {
			t.Fatalf("%dページ目の幅が想定と違う: %d", i+1, w)
		}
	}
}

func TestReadInvalidPDF(t *testing.T) {
	m := &mockOllama{contents: []string{`{}`}}
	srv := m.start(t)
	_, err := NewReader(srv.URL, "m").Read(context.Background(), []byte("%PDF-1.4\nbroken"), "application/pdf")
	if !errors.Is(err, ErrInvalidPDF) {
		t.Fatalf("壊れたPDFが ErrInvalidPDF にならない: %v", err)
	}
	if len(m.reqs) != 0 {
		t.Fatal("壊れたPDFでLLMが呼ばれた")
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
		_, err := NewReader(url, "m").Read(context.Background(), []byte("x"), "image/png")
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
