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

// New はルーティング済みのハンドラーを返す。rq はレシートの読み取りに使い、nil ならレシートのAPIは 503 を返す。
func New(db *sql.DB, rq *receipt.Queue) (http.Handler, error) {
	sub, err := fs.Sub(web.Static, "static")
	if err != nil {
		return nil, err
	}
	a := &api{db: db, receipts: rq}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/transactions", a.listTransactions)
	mux.HandleFunc("POST /api/transactions", a.addTransaction)
	mux.HandleFunc("POST /api/transactions/import", a.importTransactions)
	mux.HandleFunc("PUT /api/transactions/order", a.reorderTransactions)
	mux.HandleFunc("PUT /api/transactions/{id}", a.updateTransaction)
	mux.HandleFunc("DELETE /api/transactions/{id}", a.deleteTransaction)
	mux.HandleFunc("GET /api/expense-categories", a.listExpenseCategories)
	mux.HandleFunc("PUT /api/expense-categories", a.replaceExpenseCategories)
	mux.HandleFunc("GET /api/members", a.listMembers)
	mux.HandleFunc("PUT /api/members", a.replaceMembers)
	mux.HandleFunc("GET /api/members/{id}/icon", a.getMemberIcon)
	mux.HandleFunc("PUT /api/members/{id}/icon", a.putMemberIcon)
	mux.HandleFunc("GET /api/pins", a.listPins)
	mux.HandleFunc("POST /api/pins", a.addPin)
	mux.HandleFunc("DELETE /api/pins/{id}", a.deletePin)
	mux.HandleFunc("GET /api/month-states", a.listMonthStates)
	mux.HandleFunc("PUT /api/month-states/{month}", a.putMonthState)
	mux.HandleFunc("GET /api/incomes", a.listIncomes)
	mux.HandleFunc("POST /api/incomes", a.addIncome)
	mux.HandleFunc("PUT /api/incomes/order", a.reorderIncomes)
	mux.HandleFunc("PUT /api/incomes/{id}", a.updateIncome)
	mux.HandleFunc("DELETE /api/incomes/{id}", a.deleteIncome)
	mux.HandleFunc("GET /api/income-categories", a.listIncomeCategories)
	mux.HandleFunc("PUT /api/income-categories", a.replaceIncomeCategories)
	mux.HandleFunc("GET /api/income-pins", a.listIncomePins)
	mux.HandleFunc("POST /api/income-pins", a.addIncomePin)
	mux.HandleFunc("DELETE /api/income-pins/{id}", a.deleteIncomePin)
	mux.HandleFunc("GET /api/receipts", a.withReceipts(a.listReceipts))
	mux.HandleFunc("POST /api/receipts", a.withReceipts(a.addReceipts))
	mux.HandleFunc("GET /api/receipts/{id}/image", a.withReceipts(a.getReceiptImage))
	mux.HandleFunc("POST /api/receipts/{id}/retry", a.withReceipts(a.retryReceipt))
	mux.HandleFunc("DELETE /api/receipts/{id}", a.withReceipts(a.deleteReceipt))
	mux.Handle("/", http.FileServerFS(sub))
	return mux, nil
}

type api struct {
	db       *sql.DB
	receipts *receipt.Queue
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
		if errors.Is(err, store.ErrMonthLocked) {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		serverError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, t)
}

// importTransactions は取引の配列をまとめて追加し、採番済みの取引を送った順で返す。
// 1件でも不正なら何も追加せず 400、計上月がロック中の取引があれば何も追加せず 409 にする。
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
		if errors.Is(err, store.ErrMonthLocked) {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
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
		if errors.Is(err, store.ErrMonthLocked) {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		serverError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, t)
}

// reorderTransactions は本文の取引IDの配列の順に、その取引たちを並べ替える。
// 送っていない取引の位置は変わらない。不正な入力は何も変えず 400 にする。
func (a *api) reorderTransactions(w http.ResponseWriter, r *http.Request) {
	var ids []int64
	if err := json.NewDecoder(r.Body).Decode(&ids); err != nil {
		http.Error(w, "JSONが不正: "+err.Error(), http.StatusBadRequest)
		return
	}
	if ids == nil {
		http.Error(w, "取引IDの配列が無い", http.StatusBadRequest)
		return
	}
	if err := store.ReorderTransactions(a.db, ids); err != nil {
		var invalid *store.InvalidOrderError
		if errors.As(err, &invalid) {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		serverError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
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
		if errors.Is(err, store.ErrMonthLocked) {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		serverError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *api) listExpenseCategories(w http.ResponseWriter, r *http.Request) {
	list, err := store.ListExpenseCategories(a.db)
	if err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// replaceExpenseCategories は支出の分類の一覧全体を本文の配列で置き換え、置き換え後の一覧を返す。
func (a *api) replaceExpenseCategories(w http.ResponseWriter, r *http.Request) {
	var list []store.ExpenseCategory
	if err := json.NewDecoder(r.Body).Decode(&list); err != nil {
		http.Error(w, "JSONが不正: "+err.Error(), http.StatusBadRequest)
		return
	}
	if list == nil {
		http.Error(w, "分類の配列が無い", http.StatusBadRequest)
		return
	}
	list, err := store.ReplaceExpenseCategories(a.db, list)
	if err != nil {
		var invalid *store.InvalidExpenseCategoriesError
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

func (a *api) listIncomes(w http.ResponseWriter, r *http.Request) {
	list, err := store.ListIncomes(a.db)
	if err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// addIncome は収入を追加する。本文が空なら空の行を追加する。
func (a *api) addIncome(w http.ResponseWriter, r *http.Request) {
	var in store.Income
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil && !errors.Is(err, io.EOF) {
		http.Error(w, "JSONが不正: "+err.Error(), http.StatusBadRequest)
		return
	}
	if err := store.ValidateIncome(&in); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	in, err := store.AddIncome(a.db, in)
	if err != nil {
		if errors.Is(err, store.ErrMonthLocked) {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		serverError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, in)
}

// updateIncome は収入の全項目を本文の内容で置き換える。
func (a *api) updateIncome(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "IDが不正", http.StatusBadRequest)
		return
	}
	var in store.Income
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		http.Error(w, "JSONが不正: "+err.Error(), http.StatusBadRequest)
		return
	}
	in.ID = id
	if err := store.ValidateIncome(&in); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := store.UpdateIncome(a.db, in); err != nil {
		if errors.Is(err, store.ErrIncomeNotFound) {
			http.Error(w, err.Error(), http.StatusNotFound)
			return
		}
		if errors.Is(err, store.ErrMonthLocked) {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		serverError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, in)
}

// reorderIncomes は本文の収入IDの配列の順に、その収入たちを並べ替える。
// 送っていない収入の位置は変わらない。不正な入力は何も変えず 400 にする。
func (a *api) reorderIncomes(w http.ResponseWriter, r *http.Request) {
	var ids []int64
	if err := json.NewDecoder(r.Body).Decode(&ids); err != nil {
		http.Error(w, "JSONが不正: "+err.Error(), http.StatusBadRequest)
		return
	}
	if ids == nil {
		http.Error(w, "収入IDの配列が無い", http.StatusBadRequest)
		return
	}
	if err := store.ReorderIncomes(a.db, ids); err != nil {
		var invalid *store.InvalidOrderError
		if errors.As(err, &invalid) {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		serverError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// deleteIncome は収入を削除する。
func (a *api) deleteIncome(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "IDが不正", http.StatusBadRequest)
		return
	}
	if err := store.DeleteIncome(a.db, id); err != nil {
		if errors.Is(err, store.ErrIncomeNotFound) {
			http.Error(w, err.Error(), http.StatusNotFound)
			return
		}
		if errors.Is(err, store.ErrMonthLocked) {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		serverError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *api) listIncomeCategories(w http.ResponseWriter, r *http.Request) {
	list, err := store.ListIncomeCategories(a.db)
	if err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// replaceIncomeCategories は収入の分類の一覧全体を本文の配列で置き換え、置き換え後の一覧を返す。
func (a *api) replaceIncomeCategories(w http.ResponseWriter, r *http.Request) {
	var list []store.IncomeCategory
	if err := json.NewDecoder(r.Body).Decode(&list); err != nil {
		http.Error(w, "JSONが不正: "+err.Error(), http.StatusBadRequest)
		return
	}
	if list == nil {
		http.Error(w, "分類の配列が無い", http.StatusBadRequest)
		return
	}
	list, err := store.ReplaceIncomeCategories(a.db, list)
	if err != nil {
		var invalid *store.InvalidIncomeCategoriesError
		if errors.As(err, &invalid) {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		serverError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (a *api) listIncomePins(w http.ResponseWriter, r *http.Request) {
	list, err := store.ListIncomePins(a.db)
	if err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// addIncomePin は収入の組をピン留めする。新規なら 201、同じ組が既にあれば 200 でそれを返す。
func (a *api) addIncomePin(w http.ResponseWriter, r *http.Request) {
	var p store.IncomePin
	if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
		http.Error(w, "JSONが不正: "+err.Error(), http.StatusBadRequest)
		return
	}
	p, created, err := store.AddIncomePin(a.db, p)
	if err != nil {
		if errors.Is(err, store.ErrEmptyIncomePin) {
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

// deleteIncomePin は収入のピン留めを解除する。
func (a *api) deleteIncomePin(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "IDが不正", http.StatusBadRequest)
		return
	}
	if err := store.DeleteIncomePin(a.db, id); err != nil {
		if errors.Is(err, store.ErrIncomePinNotFound) {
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

// withReceipts は読み取りの設定が無ければ 503 を返し、あれば h を呼ぶ。
func (a *api) withReceipts(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if a.receipts == nil {
			http.Error(w, "レシートの読み取りが設定されていない(SHUSENDO_OLLAMA_URL と SHUSENDO_OLLAMA_MODEL が必要)", http.StatusServiceUnavailable)
			return
		}
		h(w, r)
	}
}

func (a *api) listReceipts(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, a.receipts.List())
}

// addReceipts は本文のファイル(画像は1枚、PDFはページごとに1枚)を取り込み、読み取りを待たずに返す。
func (a *api) addReceipts(w http.ResponseWriter, r *http.Request) {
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
	jobs, err := a.receipts.Add(r.Context(), data, ctype)
	if err != nil {
		receiptError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, jobs)
}

func (a *api) getReceiptImage(w http.ResponseWriter, r *http.Request) {
	id, ok := receiptID(w, r)
	if !ok {
		return
	}
	img, err := a.receipts.Image(id)
	if err != nil {
		receiptError(w, err)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	// 同じIDの画像は変わらない
	w.Header().Set("Cache-Control", "private, max-age=86400, immutable")
	_, _ = w.Write(img)
}

func (a *api) retryReceipt(w http.ResponseWriter, r *http.Request) {
	id, ok := receiptID(w, r)
	if !ok {
		return
	}
	if err := a.receipts.Retry(id); err != nil {
		receiptError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *api) deleteReceipt(w http.ResponseWriter, r *http.Request) {
	id, ok := receiptID(w, r)
	if !ok {
		return
	}
	if err := a.receipts.Delete(id); err != nil {
		receiptError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// receiptID はパスのIDを返す。不正なら 400 を書いて false を返す。
func receiptID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "IDが不正", http.StatusBadRequest)
		return 0, false
	}
	return id, true
}

// receiptError はレシートの操作の失敗を、対応するステータスで返す。
func receiptError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, receipt.ErrInvalidPDF), errors.Is(err, receipt.ErrInvalidImage):
		http.Error(w, err.Error(), http.StatusBadRequest)
	case errors.Is(err, receipt.ErrNotFound):
		http.Error(w, err.Error(), http.StatusNotFound)
	case errors.Is(err, receipt.ErrNotFailed):
		http.Error(w, err.Error(), http.StatusConflict)
	case errors.Is(err, receipt.ErrQueueFull):
		http.Error(w, err.Error(), http.StatusInsufficientStorage)
	default:
		serverError(w, err)
	}
}

// listMonthStates は未確定以外の状態を持つ月の一覧を返す。
func (a *api) listMonthStates(w http.ResponseWriter, r *http.Request) {
	list, err := store.ListMonthStates(a.db)
	if err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// putMonthState は月の状態を設定し、設定後の値を返す。
func (a *api) putMonthState(w http.ResponseWriter, r *http.Request) {
	var body struct {
		State string `json:"state"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "不正なJSON", http.StatusBadRequest)
		return
	}
	ms, err := store.SetMonthState(a.db, r.PathValue("month"), body.State)
	if err != nil {
		if errors.Is(err, store.ErrInvalidMonthState) {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		serverError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, ms)
}
