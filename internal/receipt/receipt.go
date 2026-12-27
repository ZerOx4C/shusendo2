// Package receipt はレシートの画像やPDFをローカルLLM(Ollama)で読み取り、取引の行の候補にする。
package receipt

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Item はレシートの明細1行。
type Item struct {
	Purpose   string `json:"purpose"`
	UnitPrice int64  `json:"unitPrice"`
	Quantity  int64  `json:"quantity"`
}

// Receipt は読み取ったレシート1枚。
type Receipt struct {
	// Date は YYYY-MM-DD。読めなければ空文字。
	Date  string `json:"date"`
	Payee string `json:"payee"`
	Items []Item `json:"items"`
	// Total はレシートに印字された合計。明細の合計と照らすのに使う。読めなければ nil。
	Total *int64 `json:"total,omitempty"`
}

// LLMError はLLMの呼び出しの失敗や、解釈できない応答を表す。
type LLMError struct {
	Msg string
}

func (e *LLMError) Error() string { return e.Msg }

// ErrInvalidPDF はPDFを開けない、またはページが無いことを表す。
var ErrInvalidPDF = errors.New("PDFを読めない")

// llmTimeout はLLMの1回の呼び出しの上限。画像の読み取りは時間がかかるので長めにする。
const llmTimeout = 10 * time.Minute

// Reader はOllamaでレシートを読み取る。
type Reader struct {
	url    string
	model  string
	names  func() ([]string, error)
	client *http.Client
}

// NewReader は接続先(例: http://localhost:11434)とモデル名を指定してReaderを作る。
// names は過去に買った品名を返す関数で、品名の補完の手がかりにする。
func NewReader(url, model string, names func() ([]string, error)) *Reader {
	return &Reader{
		url:    strings.TrimRight(url, "/"),
		model:  model,
		names:  names,
		client: &http.Client{Timeout: llmTimeout},
	}
}

// 1回の指示で読み取りと整理を両方させると、符号の誤りや行の抜けが起きやすいので、
// 書き写し・行の分類・店と日付・品名の補完の4回に分けて尋ね、金額の計算はプログラムで行う。
const (
	transcribePrompt = `この画像のレシートに印字された文字を、上から順に1行ずつ、そのまま書き写してください。`

	storePrompt = `次は日本のレシートを書き写した文章です。買い物をした店と日付を答えてください。
- chain: 店やチェーンの名前。書かれているとおりに、省略せず全体を答える。
- branch: 支店名(「○○店」など)。chain とは別の行に書かれていることが多い。無ければ空文字。
- date: 購入日を YYYY-MM-DD の形で。無ければ空文字。
電話番号や記号は含めないでください。

`

	classifyPrompt = `次は日本のレシートを書き写し、行に番号を付けたものです。その行の種類を答えてください。
- item: 買った品目の行(品名がある)
- detail: 直前の品目の個数・単価の行
- discount: 実際に引かれた割引・値引き・クーポンの行(金額が負)
- subtotal: 小計
- tax: 税額
- total: 合計
- other: それ以外すべて(店の情報、商品コード、対象額、支払い、お釣り、点数など)

`

	completePrompt = `次は日本のレシートから読み取った商品名です。末尾が切れた名前の続きを補い、読み間違いの文字を直してください。
- 桁数の制限で語の途中で切れている名前だけ、その語の続きを補う。
- 似た形の文字の読み間違いを直す。
- それ以外の名前は、一字も変えずにそのまま答える。語を足したり、削ったり、別の商品に置き換えたりしない。
- 続きが分からなければ、そのまま答える。
`
)

// llmOptions はOllamaに渡す設定。値を変えるとモデルが読み込み直されるので、どの呼び出しも同じにする。
// num_predict は、同じ行を書き続けて止まらなくなったときの歯止め。
var llmOptions = map[string]any{"temperature": 0, "num_ctx": 8192, "num_predict": 4000}

// storeSchema は店と日付を返させるJSONの形(Ollamaの format に渡すJSON Schema)。
var storeSchema = json.RawMessage(`{
  "type": "object",
  "properties": {
    "chain": {"type": "string"},
    "branch": {"type": "string"},
    "date": {"type": "string"}
  },
  "required": ["chain", "branch", "date"]
}`)

// classifySchema は、keys のすべてに行の種類を答えさせるJSONの形を作る。
func classifySchema(keys []string) (json.RawMessage, error) {
	kinds, err := json.Marshal([]string{kindItem, kindDetail, kindDiscount, kindSubtotal, kindTax, kindTotal, kindOther})
	if err != nil {
		return nil, err
	}
	return keysSchema(keys, fmt.Sprintf(`{"type":"string","enum":%s}`, kinds))
}

// keysSchema は、keys のすべてに value の形で答えさせるJSONの形を作る。
// keys の順に答えさせるため、キーが並べ替えられる map は使わない。
func keysSchema(keys []string, value string) (json.RawMessage, error) {
	required, err := json.Marshal(keys)
	if err != nil {
		return nil, err
	}
	var b bytes.Buffer
	b.WriteString(`{"type":"object","properties":{`)
	for i, k := range keys {
		name, err := json.Marshal(k)
		if err != nil {
			return nil, err
		}
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, `%s:%s`, name, value)
	}
	fmt.Fprintf(&b, `},"required":%s}`, required)
	return b.Bytes(), nil
}

type chatMessage struct {
	Role    string   `json:"role"`
	Content string   `json:"content"`
	Images  []string `json:"images,omitempty"`
}

type chatRequest struct {
	Model    string          `json:"model"`
	Messages []chatMessage   `json:"messages"`
	Stream   bool            `json:"stream"`
	Format   json.RawMessage `json:"format,omitempty"`
	Options  map[string]any  `json:"options,omitempty"`
}

type chatResponse struct {
	Message struct {
		Content string `json:"content"`
	} `json:"message"`
	DoneReason string `json:"done_reason"`
	Error      string `json:"error"`
}

// Read は画像1枚をレシートとして読み取る。
func (r *Reader) Read(ctx context.Context, img []byte) (Receipt, error) {
	text, err := r.chat(ctx, chatMessage{
		Role:    "user",
		Content: transcribePrompt,
		Images:  []string{base64.StdEncoding.EncodeToString(img)},
	}, nil)
	if err != nil {
		return Receipt{}, err
	}
	var lines []line
	for s := range strings.Lines(text) {
		if s = strings.TrimSpace(s); s != "" {
			lines = append(lines, line{text: s})
		}
	}
	if len(lines) == 0 {
		return Receipt{}, &LLMError{Msg: "画像から文字を読み取れない"}
	}

	if err := r.classify(ctx, lines); err != nil {
		return Receipt{}, err
	}

	// 「○○本店」のような品名を支店名と取り違えるので、明細の行は除いて尋ねる
	var rest strings.Builder
	for _, l := range lines {
		if l.kind != kindItem && l.kind != kindDetail && l.kind != kindDiscount {
			rest.WriteString(l.text + "\n")
		}
	}
	var store struct {
		Chain  string `json:"chain"`
		Branch string `json:"branch"`
		Date   string `json:"date"`
	}
	if err := r.ask(ctx, storePrompt+rest.String(), storeSchema, &store); err != nil {
		return Receipt{}, err
	}
	rc := Receipt{Date: normalizeDate(store.Date), Payee: joinPayee(store.Chain, store.Branch)}
	rc.Items, rc.Total = assemble(lines)
	// 補完できなくても読み取った内容は使えるので、失敗にはしない
	if err := r.complete(ctx, rc.Items); err != nil {
		log.Printf("品名を補完できない: %v", err)
	}
	return rc, nil
}

// classify は各行の種類をLLMに答えさせ、lines に入れる。
func (r *Reader) classify(ctx context.Context, lines []line) error {
	texts := make([]string, len(lines))
	for i, l := range lines {
		texts[i] = l.text
	}
	keys := numbered(texts)
	schema, err := classifySchema(keys)
	if err != nil {
		return err
	}
	var kinds map[string]string
	if err := r.ask(ctx, classifyPrompt+strings.Join(keys, "\n"), schema, &kinds); err != nil {
		return err
	}
	for i, k := range keys {
		lines[i].kind = kinds[k]
	}
	return nil
}

// numbered は文章に番号を付け、LLMに1つずつ答えさせるときのキーにする。
// 番号だけだと行を取り違えるので、文章も含める。
func numbered(texts []string) []string {
	keys := make([]string, len(texts))
	for i, t := range texts {
		keys[i] = fmt.Sprintf("%d: %s", i+1, t)
	}
	return keys
}

// complete は、途中で切れた品名や読み間違えた品名をLLMに直させ、items を書き換える。
// 割引と消費税の行は対象にしない。
func (r *Reader) complete(ctx context.Context, items []Item) error {
	var targets []*Item
	var names []string
	for i := range items {
		if it := &items[i]; it.UnitPrice > 0 && it.Purpose != taxPurpose {
			targets = append(targets, it)
			names = append(names, it.Purpose)
		}
	}
	if len(targets) == 0 {
		return nil
	}
	past, err := r.names()
	if err != nil {
		return err
	}
	keys := numbered(names)
	schema, err := keysSchema(keys, `{"type":"string"}`)
	if err != nil {
		return err
	}
	prompt := completePrompt
	if len(past) > 0 {
		prompt += "\n過去に買った商品名(続きや正しい文字を考える手がかり。同じ商品とは限らない):\n" + strings.Join(past, "\n") + "\n"
	}
	prompt += "\n商品名:\n" + strings.Join(keys, "\n")
	var completed map[string]string
	if err := r.ask(ctx, prompt, schema, &completed); err != nil {
		return err
	}
	for i, k := range keys {
		if name := strings.TrimSpace(completed[k]); name != "" {
			targets[i].Purpose = name
		}
	}
	return nil
}

// joinPayee は店名と支店名をつなぐ。店名に支店名が含まれていれば重ねない。
func joinPayee(chain, branch string) string {
	chain, branch = strings.TrimSpace(chain), strings.TrimSpace(branch)
	if strings.Contains(chain, branch) {
		return chain
	}
	return strings.TrimSpace(chain + " " + branch)
}

// ask は文章だけの指示を送り、schema の形のJSONを out に読み込む。
func (r *Reader) ask(ctx context.Context, prompt string, schema json.RawMessage, out any) error {
	content, err := r.chat(ctx, chatMessage{Role: "user", Content: prompt}, schema)
	if err != nil {
		return err
	}
	if err := json.Unmarshal([]byte(content), out); err != nil {
		return &LLMError{Msg: "LLMが返した内容を解釈できない: " + err.Error()}
	}
	return nil
}

// chat はOllamaの /api/chat に指示を1つ送り、返された文章を返す。
func (r *Reader) chat(ctx context.Context, msg chatMessage, format json.RawMessage) (string, error) {
	body, err := json.Marshal(chatRequest{
		Model:    r.model,
		Messages: []chatMessage{msg},
		Stream:   false,
		Format:   format,
		Options:  llmOptions,
	})
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.url+"/api/chat", bytes.NewReader(body))
	if err != nil {
		return "", &LLMError{Msg: "LLMの接続先が不正: " + err.Error()}
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := r.client.Do(req)
	if err != nil {
		return "", &LLMError{Msg: "LLMを呼び出せない: " + err.Error()}
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", &LLMError{Msg: "LLMの応答を読めない: " + err.Error()}
	}
	var cr chatResponse
	jsonErr := json.Unmarshal(raw, &cr)
	if resp.StatusCode != http.StatusOK {
		msg := strings.TrimSpace(string(raw))
		if jsonErr == nil && cr.Error != "" {
			msg = cr.Error
		}
		return "", &LLMError{Msg: fmt.Sprintf("LLMがエラーを返した(%d): %s", resp.StatusCode, msg)}
	}
	if jsonErr != nil {
		return "", &LLMError{Msg: "LLMの応答を解釈できない: " + jsonErr.Error()}
	}
	if cr.DoneReason == "length" {
		return "", &LLMError{Msg: "LLMの応答が長すぎて途中で切れた"}
	}
	return cr.Message.Content, nil
}

// dateRe は年・月・日の並び(2026-12-20、2026/12/20、2026年12月20日など)。
var dateRe = regexp.MustCompile(`(\d{4})\D{1,3}(\d{1,2})\D{1,3}(\d{1,2})`)

// normalizeDate は日付を YYYY-MM-DD に整える。読めなければ空文字。
func normalizeDate(s string) string {
	m := dateRe.FindStringSubmatch(s)
	if m == nil {
		return ""
	}
	y, _ := strconv.Atoi(m[1])
	mo, _ := strconv.Atoi(m[2])
	d, _ := strconv.Atoi(m[3])
	t := time.Date(y, time.Month(mo), d, 0, 0, 0, 0, time.UTC)
	if t.Year() != y || int(t.Month()) != mo || t.Day() != d {
		return ""
	}
	return t.Format("2006-01-02")
}
