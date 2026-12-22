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
	"math"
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
	client *http.Client
}

// NewReader は接続先(例: http://localhost:11434)とモデル名を指定してReaderを作る。
func NewReader(url, model string) *Reader {
	return &Reader{
		url:    strings.TrimRight(url, "/"),
		model:  model,
		client: &http.Client{Timeout: llmTimeout},
	}
}

// Read はファイルの中身を読み取り、レシートの一覧を返す。ctype は中身から判定した形式。
// 画像は1レシート、PDF(application/pdf)はページごとに1レシートとし、ページ順に返す。
func (r *Reader) Read(ctx context.Context, data []byte, ctype string) ([]Receipt, error) {
	images := [][]byte{data}
	if ctype == "application/pdf" {
		var err error
		images, err = renderPDF(ctx, data)
		if err != nil {
			return nil, err
		}
	}
	list := make([]Receipt, 0, len(images))
	for i, img := range images {
		rc, err := r.readImage(ctx, img)
		if err != nil {
			if len(images) > 1 {
				var le *LLMError
				if errors.As(err, &le) {
					return nil, &LLMError{Msg: fmt.Sprintf("%dページ目: %s", i+1, le.Msg)}
				}
			}
			return nil, err
		}
		list = append(list, rc)
	}
	return list, nil
}

// prompt はLLMへの指示。
const prompt = `この画像は日本のレシート1枚です。次の項目を読み取り、指定のJSONで返してください。
- date: 購入日を YYYY-MM-DD の形で。読めなければ空文字。
- payee: 店名。
- items: 購入した品目ごとの明細。purpose は品名、unitPrice は1個あたりの価格(円、整数)、quantity は個数(1以上の整数)。
  値引きや割引は、その名前を purpose にし、unitPrice を負の数、quantity を1にした1行にする。
  小計・合計・消費税・お預かり・お釣りは items に含めない。
- taxExcluded: 品目の価格が税抜き(外税、税別)なら true、税込み(内税)なら false。
- taxAmount: taxExcluded が true のとき、合計に加算される消費税の額(円、整数。税率ごとに分かれていれば合算)。false なら 0。`

// schema はLLMに返させるJSONの形(Ollamaの format に渡すJSON Schema)。
var schema = json.RawMessage(`{
  "type": "object",
  "properties": {
    "date": {"type": "string"},
    "payee": {"type": "string"},
    "items": {
      "type": "array",
      "items": {
        "type": "object",
        "properties": {
          "purpose": {"type": "string"},
          "unitPrice": {"type": "integer"},
          "quantity": {"type": "integer"}
        },
        "required": ["purpose", "unitPrice", "quantity"]
      }
    },
    "taxExcluded": {"type": "boolean"},
    "taxAmount": {"type": "integer"}
  },
  "required": ["date", "payee", "items", "taxExcluded", "taxAmount"]
}`)

type chatMessage struct {
	Role    string   `json:"role"`
	Content string   `json:"content"`
	Images  []string `json:"images,omitempty"`
}

type chatRequest struct {
	Model    string          `json:"model"`
	Messages []chatMessage   `json:"messages"`
	Stream   bool            `json:"stream"`
	Format   json.RawMessage `json:"format"`
	Options  map[string]any  `json:"options,omitempty"`
}

type chatResponse struct {
	Message struct {
		Content string `json:"content"`
	} `json:"message"`
	Error string `json:"error"`
}

// llmReceipt はLLMが返すJSON。数値は小数で返ることもあるので float64 で受ける。
type llmReceipt struct {
	Date  string `json:"date"`
	Payee string `json:"payee"`
	Items []struct {
		Purpose   string  `json:"purpose"`
		UnitPrice float64 `json:"unitPrice"`
		Quantity  float64 `json:"quantity"`
	} `json:"items"`
	TaxExcluded bool    `json:"taxExcluded"`
	TaxAmount   float64 `json:"taxAmount"`
}

// readImage は画像1枚をOllamaの /api/chat に送り、レシートとして読み取る。
func (r *Reader) readImage(ctx context.Context, img []byte) (Receipt, error) {
	body, err := json.Marshal(chatRequest{
		Model: r.model,
		Messages: []chatMessage{{
			Role:    "user",
			Content: prompt,
			Images:  []string{base64.StdEncoding.EncodeToString(img)},
		}},
		Stream:  false,
		Format:  schema,
		Options: map[string]any{"temperature": 0},
	})
	if err != nil {
		return Receipt{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.url+"/api/chat", bytes.NewReader(body))
	if err != nil {
		return Receipt{}, &LLMError{Msg: "LLMの接続先が不正: " + err.Error()}
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := r.client.Do(req)
	if err != nil {
		return Receipt{}, &LLMError{Msg: "LLMを呼び出せない: " + err.Error()}
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return Receipt{}, &LLMError{Msg: "LLMの応答を読めない: " + err.Error()}
	}
	var cr chatResponse
	jsonErr := json.Unmarshal(raw, &cr)
	if resp.StatusCode != http.StatusOK {
		msg := strings.TrimSpace(string(raw))
		if jsonErr == nil && cr.Error != "" {
			msg = cr.Error
		}
		return Receipt{}, &LLMError{Msg: fmt.Sprintf("LLMがエラーを返した(%d): %s", resp.StatusCode, msg)}
	}
	if jsonErr != nil {
		return Receipt{}, &LLMError{Msg: "LLMの応答を解釈できない: " + jsonErr.Error()}
	}
	var lr llmReceipt
	if err := json.Unmarshal([]byte(cr.Message.Content), &lr); err != nil {
		return Receipt{}, &LLMError{Msg: "LLMが返した内容を解釈できない: " + err.Error()}
	}
	return normalize(lr), nil
}

// normalize はLLMの応答を返す形に整える。税別なら消費税の行を末尾に足す。
func normalize(lr llmReceipt) Receipt {
	rc := Receipt{
		Date:  normalizeDate(lr.Date),
		Payee: strings.TrimSpace(lr.Payee),
		Items: []Item{},
	}
	for _, it := range lr.Items {
		purpose := strings.TrimSpace(it.Purpose)
		price := int64(math.Round(it.UnitPrice))
		if purpose == "" && price == 0 {
			continue
		}
		qty := int64(math.Round(it.Quantity))
		if qty < 1 {
			qty = 1
		}
		rc.Items = append(rc.Items, Item{Purpose: purpose, UnitPrice: price, Quantity: qty})
	}
	if tax := int64(math.Round(lr.TaxAmount)); lr.TaxExcluded && tax != 0 {
		rc.Items = append(rc.Items, Item{Purpose: "消費税", UnitPrice: tax, Quantity: 1})
	}
	return rc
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
