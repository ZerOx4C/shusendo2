package store

import (
	"database/sql"
	"errors"
	"fmt"
	"regexp"
)

// 月の状態の値。
const (
	MonthOpen    = "open"    // 未確定
	MonthAgreed  = "agreed"  // 合意済み
	MonthSettled = "settled" // 精算済み
)

// ErrInvalidMonthState は月の形式または状態の値が不正なことを表す。
var ErrInvalidMonthState = errors.New("月または状態が不正")

var monthRe = regexp.MustCompile(`^\d{4}-(0[1-9]|1[0-2])$`)

// MonthState は月ごとの状態。
type MonthState struct {
	Month string `json:"month"`
	State string `json:"state"`
}

// ListMonthStates は未確定以外の状態を持つ月を月の昇順で返す。
func ListMonthStates(db *sql.DB) ([]MonthState, error) {
	rows, err := db.Query(`SELECT month, state FROM month_states WHERE state <> 'open' ORDER BY month`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []MonthState{}
	for rows.Next() {
		var m MonthState
		if err := rows.Scan(&m.Month, &m.State); err != nil {
			return nil, err
		}
		list = append(list, m)
	}
	return list, rows.Err()
}

// ErrMonthLocked はロック中(未確定以外)の月の集計結果が変わる変更を拒否したことを表す。
var ErrMonthLocked = errors.New("ロック中の月は変更できない")

// rowQuerier は *sql.DB と *sql.Tx に共通する1行の読み出し。
type rowQuerier interface {
	QueryRow(query string, args ...any) *sql.Row
}

// GetMonthState は月の状態を返す。行が無い月は open。
func GetMonthState(db rowQuerier, month string) (string, error) {
	var state string
	err := db.QueryRow(`SELECT state FROM month_states WHERE month = ?`, month).Scan(&state)
	if errors.Is(err, sql.ErrNoRows) {
		return MonthOpen, nil
	}
	return state, err
}

// SetMonthState は月の状態を設定する。open にしたら行を消す。
func SetMonthState(db *sql.DB, month, state string) (MonthState, error) {
	if !monthRe.MatchString(month) {
		return MonthState{}, ErrInvalidMonthState
	}
	switch state {
	case MonthOpen:
		if _, err := db.Exec(`DELETE FROM month_states WHERE month = ?`, month); err != nil {
			return MonthState{}, err
		}
	case MonthAgreed, MonthSettled:
		if _, err := db.Exec(`INSERT INTO month_states (month, state) VALUES (?, ?)
			ON CONFLICT(month) DO UPDATE SET state = excluded.state`, month, state); err != nil {
			return MonthState{}, err
		}
	default:
		return MonthState{}, ErrInvalidMonthState
	}
	return MonthState{Month: month, State: state}, nil
}

// IsMonthLocked は月が未確定以外(編集を制限する状態)かを返す。空の月はロックの対象外。
func IsMonthLocked(db rowQuerier, month string) (bool, error) {
	if month == "" {
		return false, nil
	}
	state, err := GetMonthState(db, month)
	if err != nil {
		return false, err
	}
	return state != MonthOpen, nil
}

// checkUnlocked は months にロック中の月があれば ErrMonthLocked を包んだエラーを返す。
func checkUnlocked(db rowQuerier, months ...string) error {
	for _, m := range months {
		locked, err := IsMonthLocked(db, m)
		if err != nil {
			return err
		}
		if locked {
			return fmt.Errorf("%w: %s", ErrMonthLocked, m)
		}
	}
	return nil
}
