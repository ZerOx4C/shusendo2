package receipt

import (
	"regexp"
	"strconv"
	"strings"
)

// 書き写した行の種類。LLMが行ごとに1つ選ぶ。
const (
	kindItem     = "item"
	kindDetail   = "detail"
	kindDiscount = "discount"
	kindSubtotal = "subtotal"
	kindTax      = "tax"
	kindTotal    = "total"
	kindOther    = "other"
)

// line は書き写したレシートの1行と、その種類。
type line struct {
	text string
	kind string
}

// taxPurpose は税別のレシートに足す行の品名。
const taxPurpose = "消費税"

const minusChars = `[-−－▲△]`

var (
	// amountRe は行末の金額。「¥」が付くか、前が空白で区切られた数だけを金額とみなす(登録番号などを拾わないため)。
	amountRe = regexp.MustCompile(`(?:(?:^|[\s(（])(` + minusChars + `?)|(` + minusChars + `?)[¥￥])\s*(` + minusChars + `?)\s*(\d{1,3}(?:[,，]\d{3})+|\d{1,7})(-?)[\s円*＊※軽内外込税非)）]*$`)
	// numberRe は行の中の数と、直後の個数の単位。
	numberRe = regexp.MustCompile(`(\d{1,3}(?:[,，]\d{3})+|\d+)\s*([コｺ個点ヶケ]?)`)
	// codeRe は商品コードだけの行。
	codeRe = regexp.MustCompile(`^\d{8,}`)
	// markRe は品名の前に付く、店の商品番号と、軽減税率・値引き・特売の印。
	// 「4連ベーコン」や「10000mAh」のような品名を削らないよう、番号は5桁以上で、後ろに印か空白があるものに限る。
	markRe = regexp.MustCompile(`^(?:\d{5,}(?:[\s　]*[*＊※]+|[\s　]+|$)|[A-Za-z]?[*＊※]+|[▲△])?[\s　]*[★☆]*[\s　]*`)
)

func parseNumber(s string) int64 {
	n, _ := strconv.ParseInt(strings.NewReplacer(",", "", "，", "").Replace(s), 10, 64)
	return n
}

// splitAmount は行を、行末の金額とそれより前に分ける。金額が無ければ ok は false。
func splitAmount(s string) (rest string, amount int64, ok bool) {
	m := amountRe.FindStringSubmatchIndex(s)
	if m == nil {
		return s, 0, false
	}
	group := func(i int) string {
		if m[i*2] < 0 {
			return ""
		}
		return s[m[i*2]:m[i*2+1]]
	}
	amount = parseNumber(group(4))
	if group(1)+group(2)+group(3)+group(5) != "" {
		amount = -amount
	}
	return s[:m[0]], amount, true
}

func cleanName(s string) string {
	return strings.TrimSpace(markRe.ReplaceAllString(strings.TrimSpace(s), ""))
}

// findQuantity は行の中から、掛けると amount になる単価と個数を探す。
// 「コ」や「個」の付いた数を個数とし、どちらにも無ければ小さい方を個数とみなす。
func findQuantity(s string, amount int64) (price, quantity int64, ok bool) {
	ms := numberRe.FindAllStringSubmatch(s, -1)
	for i := range ms {
		for j := i + 1; j < len(ms); j++ {
			a, b := parseNumber(ms[i][1]), parseNumber(ms[j][1])
			if a < 1 || b < 1 || a > amount || b > amount || a*b != amount {
				continue
			}
			aUnit, bUnit := ms[i][2] != "", ms[j][2] != ""
			if aUnit != bUnit && aUnit || aUnit == bUnit && a <= b {
				return b, a, true
			}
			return a, b, true
		}
	}
	return 0, 0, false
}

// row は組み立て中の明細。
type row struct {
	Item
	priced        bool
	discount      bool
	signed        bool // 割引の金額にマイナスが印字されていた
	afterSubtotal bool
}

// assemble は種類の分かった行から、明細とレシートに印字された合計を組み立てる。
// 税別なら消費税の行を末尾に足す。合計が印字されていなければ total は nil。
func assemble(lines []line) (items []Item, total *int64) {
	var rows []*row
	var last *row // 直前の品目
	var subtotal *int64
	hasTax := false
	for _, l := range lines {
		if codeRe.MatchString(l.text) {
			continue
		}
		rest, amount, ok := splitAmount(l.text)
		name := cleanName(rest)
		switch l.kind {
		case kindItem:
			if name == "" { // 金額だけの行は、直前の品名の続き
				if last != nil && !last.priced && ok {
					last.UnitPrice, last.priced = amount, true
				}
				continue
			}
			last = &row{Item: Item{Purpose: name, UnitPrice: amount, Quantity: 1}, priced: ok, afterSubtotal: subtotal != nil}
			rows = append(rows, last)
		case kindDetail:
			if last != nil {
				applyDetail(last, l.text, rest, amount, ok)
			}
		case kindDiscount:
			if ok && amount != 0 {
				signed := amount < 0
				if !signed {
					amount = -amount
				}
				rows = append(rows, &row{Item: Item{Purpose: name, UnitPrice: amount, Quantity: 1}, priced: true, discount: true, signed: signed, afterSubtotal: subtotal != nil})
			}
		case kindSubtotal:
			if ok && subtotal == nil {
				subtotal = &amount
			}
		case kindTax:
			hasTax = true
		case kindTotal:
			if ok {
				total = &amount
			}
		}
		if total != nil { // 合計より後は支払いの内訳なので見ない
			break
		}
	}

	// 割引にマイナスを印字するレシートなら、マイナスの無い行は対象額などの取り違えとみなす
	anySigned := false
	for _, r := range rows {
		anySigned = anySigned || r.signed
	}
	items = []Item{}
	var after int64 // 小計より後の明細の合計
	for _, r := range rows {
		if !r.priced || r.discount && anySigned && !r.signed {
			continue
		}
		items = append(items, r.Item)
		if r.afterSubtotal {
			after += r.UnitPrice * r.Quantity
		}
	}
	if subtotal != nil && total != nil && hasTax {
		// 税額の行は「対象額」と取り違えやすいので、合計と小計の差から求める。
		// 税率の上限(10%)を超える差は読み違いとみなし、足さずに合計とのずれとして残す。
		if tax := *total - *subtotal - after; tax > 0 && tax*10 <= *subtotal+after+10 {
			items = append(items, Item{Purpose: taxPurpose, UnitPrice: tax, Quantity: 1})
		}
	}
	if total == nil {
		total = subtotal
	}
	return items, total
}

// applyDetail は個数と単価の行(「2コ×単88 ¥176」など)を直前の品目に反映する。
func applyDetail(it *row, text, rest string, amount int64, ok bool) {
	if ok {
		if p, q, found := findQuantity(rest, amount); found {
			it.UnitPrice, it.Quantity, it.priced = p, q, true
			return
		}
	}
	if it.priced {
		if p, q, found := findQuantity(text, it.UnitPrice*it.Quantity); found {
			it.UnitPrice, it.Quantity = p, q
		}
	} else if ok {
		it.UnitPrice, it.priced = amount, true
	}
}
