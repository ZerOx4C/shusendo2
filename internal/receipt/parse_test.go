package receipt

import (
	"reflect"
	"strings"
	"testing"
)

// parseLines は「種類|行」を並べた文字列から行を作る。
func parseLines(s string) []line {
	var out []line
	for l := range strings.Lines(strings.TrimSpace(s)) {
		kind, text, _ := strings.Cut(strings.TrimSpace(l), "|")
		out = append(out, line{text: text, kind: kind})
	}
	return out
}

func TestAssemble(t *testing.T) {
	for _, c := range []struct {
		name, lines string
		want        []Item
		total       int64 // 0なら合計なし
	}{
		{"税別・割引・個数の行・対象額の取り違え", `
other|電話 052-000-0000
item|4900000000001JAN
item|*ソーダ
detail|2コ×単88 ¥176
item|A* クッキー ¥1,148
discount|割引対象額 ¥1,324
discount|▲割引 5% -24
subtotal|小計 ¥1,300
tax|8%対象額 ¥1,300
tax|8%税額 ¥104
total|合計 ¥1,404
total|カード払 ¥1,404
item|ポイント 10`,
			[]Item{{"ソーダ", 88, 2}, {"クッキー", 1148, 1}, {"割引 5%", -24, 1}, {"消費税", 104, 1}}, 1404},
		{"税込み・単価が先・金額の後の印", `
item|パン ¥300軽
detail|単100 × 3個
item|牛乳
item|¥198※
discount|値引 50
subtotal|小計 448円
total|合計 448円
tax|(内消費税 ¥33)`,
			[]Item{{"パン", 100, 3}, {"牛乳", 198, 1}, {"値引", -50, 1}}, 448},
		{"小計の後の割引は消費税に混ぜない", `
item|米 ¥1,000
subtotal|小計 ¥1,000
tax|税 ¥80
discount|クーポン ¥-100
total|合計 ¥980`,
			[]Item{{"米", 1000, 1}, {"クーポン", -100, 1}, {"消費税", 80, 1}}, 980},
		{"大きすぎる差は消費税にしない", `
item|米 ¥1,000
subtotal|小計 ¥1,000
tax|税 ¥80
total|合計 ¥7,080`,
			[]Item{{"米", 1000, 1}}, 7080},
		{"合計が無ければ小計", "item|米 ¥1,000\nsubtotal|小計 ¥1,100", []Item{{"米", 1000, 1}}, 1100},
		{"何も無い", "other|領収証", []Item{}, 0},
	} {
		items, total := assemble(parseLines(c.lines))
		if !reflect.DeepEqual(items, c.want) {
			t.Errorf("%s: 明細が違う: %+v", c.name, items)
		}
		if (total == nil) != (c.total == 0) || total != nil && *total != c.total {
			t.Errorf("%s: 合計が違う: %v", c.name, total)
		}
	}
}

func TestCleanName(t *testing.T) {
	for in, want := range map[string]string{
		"007954*カマンベール入りベ": "カマンベール入りベ",
		"009200*★お徳用ウインナー": "お徳用ウインナー",
		"007954 * 牛乳":      "牛乳",
		"007954 牛乳":        "牛乳",
		"007954":           "",
		"A* クッキー":          "クッキー",
		"▲割引 10%":          "割引 10%",
		"* ☆きゅうり徳用":        "きゅうり徳用",
		"4連ベーコン":           "4連ベーコン",
		"2026 カレンダー":       "2026 カレンダー",
		"10000mAhバッテリー":    "10000mAhバッテリー",
		"$EDRP 木綿豆腐":       "$EDRP 木綿豆腐",
	} {
		if got := cleanName(in); got != want {
			t.Errorf("%q: %q になった(想定 %q)", in, got, want)
		}
	}
}

func TestSplitAmount(t *testing.T) {
	for in, want := range map[string]int64{
		"卵10個M ¥308":    308,
		"割引 20% -60":    -60,
		"値引 ▲30":        -30,
		"値引 30-":        -30,
		"(税合計 ¥1,185)":  1185,
		"登録番号:T4180001": 0,
		"焼そば 140g":      0,
		"4900000000001": 0,
	} {
		if _, got, ok := splitAmount(in); got != want || ok != (want != 0) {
			t.Errorf("%q: %d %v になった(想定 %d)", in, got, ok, want)
		}
	}
}
