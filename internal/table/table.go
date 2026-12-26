// Package table 讀寫字根碼表：碼（a–z）對字，並由倉頡碼表產生速成碼表。
package table

import (
	"bufio"
	"cmp"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"unicode"
)

// MaxCode 是倉頡一個字最多的碼數。
const MaxCode = 5

// Table 是一份碼表。同一個碼的字維持來源的順序。
type Table struct {
	Chars map[string][]rune // 碼 → 字
	Codes map[rune][]string // 字 → 碼，短的在前，等長依字母順序
}

func valid(code string) bool {
	if code == "" || len(code) > MaxCode {
		return false
	}
	for i := range len(code) {
		if code[i] < 'a' || code[i] > 'z' {
			return false
		}
	}
	return true
}

func (t *Table) add(code string, r rune) {
	if !slices.Contains(t.Chars[code], r) {
		t.Chars[code] = append(t.Chars[code], r)
		t.Codes[r] = append(t.Codes[r], code)
	}
}

func (t *Table) finish() *Table {
	for _, codes := range t.Codes {
		slices.SortFunc(codes, func(a, b string) int {
			if len(a) != len(b) {
				return len(a) - len(b)
			}
			return strings.Compare(a, b)
		})
	}
	return t
}

func empty() *Table { return &Table{Chars: map[string][]rune{}, Codes: map[rune][]string{}} }

// ReadUpstream 讀倉頡三代補完計劃的碼表：[DATA] 之後每行是碼、空白、一個字。
func ReadUpstream(r io.Reader) (*Table, error) {
	t := empty()
	data := false
	s := bufio.NewScanner(r)
	for n := 1; s.Scan(); n++ {
		// 只去掉 ASCII 空白與換行：碼表裡有全形空格這個字。
		line := strings.Trim(strings.TrimPrefix(s.Text(), "\ufeff"), " \t\r")
		if !data {
			data = line == "[DATA]"
			continue
		}
		if line == "" {
			continue
		}
		code, char, _ := strings.Cut(line, " ")
		rs := []rune(strings.TrimLeft(char, " "))
		if !valid(code) || len(rs) != 1 {
			return nil, fmt.Errorf("第 %d 行格式不符：%q", n, line)
		}
		t.add(code, rs[0])
	}
	if err := s.Err(); err != nil {
		return nil, err
	}
	if len(t.Chars) == 0 {
		return nil, fmt.Errorf("沒有 [DATA] 或沒有內容")
	}
	return t.finish(), nil
}

// Read 讀 Write 產生的碼表：每行是碼、Tab、這個碼的所有字。
func Read(r io.Reader) (*Table, error) {
	t := empty()
	last := ""
	s := bufio.NewScanner(r)
	for n := 1; s.Scan(); n++ {
		line := s.Text()
		if line == "" || line[0] == '#' {
			continue
		}
		code, chars, ok := strings.Cut(line, "\t")
		if !ok || !valid(code) || chars == "" || code <= last {
			return nil, fmt.Errorf("第 %d 行格式不符或沒有依碼排序：%q", n, line)
		}
		last = code
		for _, c := range chars {
			t.add(code, c)
		}
	}
	return t.finish(), s.Err()
}

// Write 依碼排序寫出碼表。
func (t *Table) Write(w io.Writer) error {
	codes := make([]string, 0, len(t.Chars))
	for c := range t.Chars {
		codes = append(codes, c)
	}
	slices.Sort(codes)
	b := bufio.NewWriter(w)
	fmt.Fprintln(b, "# 倉頡三代：碼、Tab、這個碼的字。由 cmd/0c-zigen-table 產生，不要手改。")
	for _, c := range codes {
		fmt.Fprintf(b, "%s\t%s\n", c, string(t.Chars[c]))
	}
	return b.Flush()
}

// Quick 由倉頡碼表產生速成碼表：取第一碼與最後一碼，一碼的字不變。z 開頭的符號碼不收。
func (t *Table) Quick() *Table {
	codes := make([]string, 0, len(t.Chars))
	for c := range t.Chars {
		if c[0] != 'z' {
			codes = append(codes, c)
		}
	}
	slices.Sort(codes)
	q := empty()
	for _, c := range codes {
		k := c
		if len(c) > 2 {
			k = c[:1] + c[len(c)-1:]
		}
		for _, r := range t.Chars[c] {
			q.add(k, r)
		}
	}
	return q.finish()
}

// Sort 把每個碼的字依 freq 由高到低排，相同時維持原順序。
func (t *Table) Sort(freq func(rune) float64) {
	for _, rs := range t.Chars {
		slices.SortStableFunc(rs, func(a, b rune) int {
			switch x, y := freq(a), freq(b); {
			case x > y:
				return -1
			case x < y:
				return 1
			}
			return 0
		})
	}
}

// Near 回傳和 code 差一次輸入錯誤的碼：打錯、少打、多打一碼，或相鄰兩碼對調。不含 code 本身，依字母順序。
func Near(code string) []string {
	seen := map[string]bool{}
	add := func(s string) {
		if s != code && valid(s) && s[0] != 'z' {
			seen[s] = true
		}
	}
	for i := 0; i <= len(code); i++ {
		for c := byte('a'); c <= 'y'; c++ {
			add(code[:i] + string(c) + code[i:])
			if i < len(code) {
				add(code[:i] + string(c) + code[i+1:])
			}
		}
		if i < len(code) {
			add(code[:i] + code[i+1:])
		}
		if i+1 < len(code) {
			add(code[:i] + code[i+1:i+2] + code[i:i+1] + code[i+2:])
		}
	}
	out := make([]string, 0, len(seen))
	for s := range seen {
		out = append(out, s)
	}
	slices.Sort(out)
	return out
}

// Guess 依 freq 由高到低列出 code 打錯一碼時可能要打的字，不含 code 本身的字。
func (t *Table) Guess(code string, freq func(rune) float64) []rune {
	seen := map[rune]bool{}
	for _, r := range t.Chars[code] {
		seen[r] = true
	}
	var out []rune
	for _, c := range Near(code) {
		for _, r := range t.Chars[c] {
			if !seen[r] {
				seen[r] = true
				out = append(out, r)
			}
		}
	}
	slices.SortStableFunc(out, func(a, b rune) int {
		switch x, y := freq(a), freq(b); {
		case x > y:
			return -1
		case x < y:
			return 1
		}
		return int(a - b)
	})
	return out
}

// MaxAhead 是 Ahead 最多列出的字數。
const MaxAhead = 3

// sureShare 是 Ahead 的第一個字要標示時，分數至少要超過的比例。
const sureShare = .7

// Ahead 在碼還沒打完時猜字：依 score 由高到低，列出碼以 code 開頭而且更長的漢字，最多 MaxAhead 個，不含 code 本身的字。
// 碼表裡的標點與符號不列。score 可以是字頻，或 decode.Context 的 Next 依前文算的分數，不能是負的。
//
// sure 代表第一個字的分數超過所有碼以 code 開頭的字總和的七成，code 本身的字也算在內。
func (t *Table) Ahead(code string, score func(rune) float64) (guesses []rune, sure bool) {
	if code == "" {
		return nil, false
	}
	scores := map[rune]float64{} // 依前文算分較慢，每個字只算一次
	for r, codes := range t.Codes {
		// yyy 開頭全是符號，其中的蘇州碼子〡〢〣在 Unicode 也算漢字。
		if !unicode.Is(unicode.Han, r) || strings.HasPrefix(codes[0], "yyy") {
			continue
		}
		if slices.ContainsFunc(codes, func(c string) bool { return strings.HasPrefix(c, code) }) {
			scores[r] = score(r)
			if !slices.Contains(codes, code) {
				guesses = append(guesses, r)
			}
		}
	}
	slices.SortFunc(guesses, func(a, b rune) int {
		return cmp.Or(cmp.Compare(scores[b], scores[a]), cmp.Compare(a, b))
	})
	total := 0.
	for _, r := range slices.Sorted(maps.Keys(scores)) { // 固定相加的順序，結果才能重現
		total += scores[r]
	}
	guesses = guesses[:min(len(guesses), MaxAhead)]
	return guesses, len(guesses) > 0 && scores[guesses[0]] > sureShare*total
}
