// Package handler はルーティング、静的ファイル配信、JSON APIを担う。
package handler

import (
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log"
	"mime"
	"net/http"
	"strconv"

	"shusendo2/internal/receipt"
	"shusendo2/internal/store"
	"shusendo2/web"
)

func init() {
	// 最小構成のDockerイメージにはMIME表がなく .woff2 が判別できないため明示する。
	_ = mime.AddExtensionType(".woff2", "font/woff2")
}

// New はルーティング済みのハンドラーを返す。rd はレシートの読み取りに使い、nil なら読み取りは 503 を返す。
func New(db *sql.DB, rd *receipt.Reader) (http.Handler, error) {
	sub, err := fs.Sub(web.Static, "static")
	if err != nil {
		return nil, err
	}
	a := &api{db: db, receipts: rd}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/transactions", a.listTransactions)
	mux.HandleFunc("POST /api/transactions", a.addTransaction)
	mux.HandleFunc("POST /api/transactions/import", a.importTransactions)
	mux.HandleFunc("PUT /api/transactions/{id}", a.updateTransaction)
	mux.HandleFunc("DELETE /api/transactions/{id}", a.deleteTransaction)
	mux.HandleFunc("GET /api/categories", a.listCategories)
	mux.HandleFunc("PUT /api/categories", a.replaceCategories)
	mux.HandleFunc("GET /api/members", a.listMembers)
	mux.HandleFunc("PUT /api/members", a.replaceMembers)
	mux.HandleFunc("GET /api/members/{id}/icon", a.getMemberIcon)
	mux.HandleFunc("PUT /api/members/{id}/icon", a.putMemberIcon)
	mux.HandleFunc("GET /api/pins", a.listPins)
	mux.HandleFunc("POST /api/pins", a.addPin)
	mux.HandleFunc("DELETE /api/pins/{id}", a.deletePin)
	mux.HandleFunc("POST /api/receipts/read", a.readReceipts)
	mux.Handle("/", http.FileServerFS(sub))
	return mux, nil
}

type api struct {
	db       *sql.DB
	receipts *receipt.Reader
}

func (a *api) listTransactions(w http.ResponseWriter, r *http.Request) {
	list, err := store.ListTransactions(a.db)
	if err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// addTransaction は取引を追加する。本文が空なら空の行を追加する。
func (a *api) addTransaction(w http.ResponseWriter, r *http.Request) {
	var t store.Transaction
	if err := json.NewDecoder(r.Body).Decode(&t); err != nil && !errors.Is(err, io.EOF) {
		http.Error(w, "JSONが不正: "+err.Error(), http.StatusBadRequest)
		return
	}
	if err := store.ValidateTransaction(&t); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	t, err := store.AddTransaction(a.db, t)
	if err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, t)
}

// importTransactions は取引の配列をまとめて追加し、採番済みの取引を送った順で返す。
// 1件でも不正なら何も追加せず 400 にする。
func (a *api) importTransactions(w http.ResponseWriter, r *http.Request) {
	var list []store.Transaction
	if err := json.NewDecoder(r.Body).Decode(&list); err != nil {
		http.Error(w, "JSONが不正: "+err.Error(), http.StatusBadRequest)
		return
	}
	if list == nil {
		http.Error(w, "取引の配列が無い", http.StatusBadRequest)
		return
	}
	list, err := store.AddTransactions(a.db, list)
	if err != nil {
		var invalid *store.InvalidTransactionError
		if errors.As(err, &invalid) {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		serverError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, list)
}

// updateTransaction は取引の全項目を本文の内容で置き換える。
func (a *api) updateTransaction(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "IDが不正", http.StatusBadRequest)
		return
	}
	var t store.Transaction
	if err := json.NewDecoder(r.Body).Decode(&t); err != nil {
		http.Error(w, "JSONが不正: "+err.Error(), http.StatusBadRequest)
		return
	}
	t.ID = id
	if err := store.ValidateTransaction(&t); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := store.UpdateTransaction(a.db, t); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			http.Error(w, err.Error(), http.StatusNotFound)
			return
		}
		serverError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, t)
}

// deleteTransaction は取引を削除する。
func (a *api) deleteTransaction(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "IDが不正", http.StatusBadRequest)
		return
	}
	if err := store.DeleteTransaction(a.db, id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			http.Error(w, err.Error(), http.StatusNotFound)
			return
		}
		serverError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *api) listCategories(w http.ResponseWriter, r *http.Request) {
	list, err := store.ListCategories(a.db)
	if err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// replaceCategories は分類の一覧全体を本文の配列で置き換え、置き換え後の一覧を返す。
func (a *api) replaceCategories(w http.ResponseWriter, r *http.Request) {
	var list []store.Category
	if err := json.NewDecoder(r.Body).Decode(&list); err != nil {
		http.Error(w, "JSONが不正: "+err.Error(), http.StatusBadRequest)
		return
	}
	if list == nil {
		http.Error(w, "分類の配列が無い", http.StatusBadRequest)
		return
	}
	list, err := store.ReplaceCategories(a.db, list)
	if err != nil {
		var invalid *store.InvalidCategoriesError
		if errors.As(err, &invalid) {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		serverError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (a *api) listPins(w http.ResponseWriter, r *http.Request) {
	list, err := store.ListPins(a.db)
	if err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// addPin は組をピン留めする。新規なら 201、同じ組が既にあれば 200 でそれを返す。
func (a *api) addPin(w http.ResponseWriter, r *http.Request) {
	var p store.Pin
	if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
		http.Error(w, "JSONが不正: "+err.Error(), http.StatusBadRequest)
		return
	}
	p, created, err := store.AddPin(a.db, p)
	if err != nil {
		if errors.Is(err, store.ErrEmptyPin) {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		serverError(w, err)
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	writeJSON(w, status, p)
}

// deletePin はピン留めを解除する。
func (a *api) deletePin(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "IDが不正", http.StatusBadRequest)
		return
	}
	if err := store.DeletePin(a.db, id); err != nil {
		if errors.Is(err, store.ErrPinNotFound) {
			http.Error(w, err.Error(), http.StatusNotFound)
			return
		}
		serverError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Printf("JSONを書けない: %v", err)
	}
}

func serverError(w http.ResponseWriter, err error) {
	log.Printf("内部エラー: %v", err)
	http.Error(w, "内部エラー", http.StatusInternalServerError)
}

func (a *api) listMembers(w http.ResponseWriter, r *http.Request) {
	list, err := store.ListMembers(a.db)
	if err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// replaceMembers はメンバーの一覧全体を本文の配列で置き換え、置き換え後の一覧を返す。
func (a *api) replaceMembers(w http.ResponseWriter, r *http.Request) {
	var list []store.Member
	if err := json.NewDecoder(r.Body).Decode(&list); err != nil {
		http.Error(w, "JSONが不正: "+err.Error(), http.StatusBadRequest)
		return
	}
	if list == nil {
		http.Error(w, "メンバーの配列が無い", http.StatusBadRequest)
		return
	}
	list, err := store.ReplaceMembers(a.db, list)
	if err != nil {
		var invalid *store.InvalidMembersError
		if errors.As(err, &invalid) {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		serverError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// maxIconSize はアイコン画像の上限(バイト)。画面側で縮小してから送る前提。
const maxIconSize = 1 << 20

// iconTypes は受け付けるアイコン画像の形式(中身から判定する)。
var iconTypes = map[string]bool{
	"image/png":  true,
	"image/jpeg": true,
	"image/gif":  true,
	"image/webp": true,
}

// putMemberIcon は本文の画像(PNG/JPEG/GIF/WebP、1MiBまで)をメンバーのアイコンにし、更新後のメンバーを返す。
func (a *api) putMemberIcon(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "IDが不正", http.StatusBadRequest)
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxIconSize))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			http.Error(w, "画像が大きすぎる", http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, "本文を読めない: "+err.Error(), http.StatusBadRequest)
		return
	}
	if len(data) == 0 {
		http.Error(w, "画像が空", http.StatusBadRequest)
		return
	}
	ctype := http.DetectContentType(data)
	if !iconTypes[ctype] {
		http.Error(w, "対応していない画像の形式: "+ctype, http.StatusUnsupportedMediaType)
		return
	}
	m, err := store.SetMemberIcon(a.db, id, data, ctype)
	if err != nil {
		if errors.Is(err, store.ErrMemberNotFound) {
			http.Error(w, err.Error(), http.StatusNotFound)
			return
		}
		serverError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, m)
}

// getMemberIcon はメンバーのアイコン画像を返す。メンバーが無い、またはアイコン未設定なら 404。
func (a *api) getMemberIcon(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "IDが不正", http.StatusBadRequest)
		return
	}
	data, ctype, err := store.MemberIcon(a.db, id)
	if err != nil {
		if errors.Is(err, store.ErrMemberNotFound) || errors.Is(err, store.ErrIconNotFound) {
			http.Error(w, err.Error(), http.StatusNotFound)
			return
		}
		serverError(w, err)
		return
	}
	w.Header().Set("Content-Type", ctype)
	// URLに版(?v=)が付き、画像を変えるとURLが変わるので、長くキャッシュしてよい
	w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Write(data)
}

// maxReceiptSize はレシートのファイル(画像またはPDF)の上限(バイト)。
const maxReceiptSize = 20 << 20

// receiptTypes は受け付けるレシートのファイルの形式(中身から判定する)。
var receiptTypes = map[string]bool{
	"image/png":       true,
	"image/jpeg":      true,
	"image/webp":      true,
	"application/pdf": true,
}

// readReceipts は本文のファイル(画像は1レシート、PDFはページごとに1レシート)をLLMで読み取り、
// {"receipts":[...]} の形でページ順に返す。
func (a *api) readReceipts(w http.ResponseWriter, r *http.Request) {
	if a.receipts == nil {
		http.Error(w, "レシートの読み取りが設定されていない(SHUSENDO_OLLAMA_URL と SHUSENDO_OLLAMA_MODEL が必要)", http.StatusServiceUnavailable)
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxReceiptSize))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			http.Error(w, "ファイルが大きすぎる", http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, "本文を読めない: "+err.Error(), http.StatusBadRequest)
		return
	}
	if len(data) == 0 {
		http.Error(w, "ファイルが空", http.StatusBadRequest)
		return
	}
	ctype := http.DetectContentType(data)
	if !receiptTypes[ctype] {
		http.Error(w, "対応していないファイルの形式: "+ctype, http.StatusUnsupportedMediaType)
		return
	}
	list, err := a.receipts.Read(r.Context(), data, ctype)
	if err != nil {
		var llmErr *receipt.LLMError
		switch {
		case errors.Is(err, receipt.ErrInvalidPDF):
			http.Error(w, err.Error(), http.StatusBadRequest)
		case errors.As(err, &llmErr):
			log.Printf("レシートを読み取れない: %v", err)
			http.Error(w, err.Error(), http.StatusBadGateway)
		default:
			serverError(w, err)
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"receipts": list})
}
