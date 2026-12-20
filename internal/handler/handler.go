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

	"shusendo2/internal/store"
	"shusendo2/web"
)

func init() {
	// 最小構成のDockerイメージにはMIME表がなく .woff2 が判別できないため明示する。
	_ = mime.AddExtensionType(".woff2", "font/woff2")
}

// New はルーティング済みのハンドラーを返す。
func New(db *sql.DB) (http.Handler, error) {
	sub, err := fs.Sub(web.Static, "static")
	if err != nil {
		return nil, err
	}
	a := &api{db: db}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/transactions", a.listTransactions)
	mux.HandleFunc("POST /api/transactions", a.addTransaction)
	mux.HandleFunc("PUT /api/transactions/{id}", a.updateTransaction)
	mux.HandleFunc("DELETE /api/transactions/{id}", a.deleteTransaction)
	mux.Handle("/", http.FileServerFS(sub))
	return mux, nil
}

type api struct {
	db *sql.DB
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
	t, err := store.AddTransaction(a.db, t)
	if err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, t)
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
