package main

import (
	"maps"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/0c-biggo/0c-ime/core/lm"

	"github.com/0c-biggo/0c-zigen/internal/decode"
	"github.com/0c-biggo/0c-zigen/internal/table"
)

// 甲、乙同碼，甲較常用；「丙乙」是詞；丁最短的碼只有一碼。
func setup(t *testing.T) (*table.Table, *decode.Context, func(rune) float64) {
	tab, err := table.Read(strings.NewReader("bc\t乙甲\nmmm\t丙\ny\t丁\nyyy\t丁\n"))
	if err != nil {
		t.Fatal(err)
	}
	m := lm.NewMem()
	m.SetUni("甲", .1)
	m.SetUni("乙", .01)
	m.SetUni("丙", .1)
	m.SetUni("丙乙", .05)
	words := []string{"甲", "乙", "丙", "丙乙"}
	return tab, decode.NewContext(m, words, .9), charFreq(m, words)
}

// realTable 用真的碼表，字頻隨意給，只求每個字不同。
func realTable(t *testing.T) (*table.Table, *decode.Context, func(rune) float64) {
	f, err := os.Open("../../tables/cangjie3.tsv")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	tab, err := table.Read(f)
	if err != nil {
		t.Fatal(err)
	}
	_, c, _ := setup(t)
	return tab, c, func(r rune) float64 { return float64(r % 9973) }
}

func TestCharFreqSumsWordsWithTheCharacter(t *testing.T) {
	_, _, freq := setup(t)
	for r, want := range map[rune]float64{'甲': .1, '乙': .06, '丙': .15, '丁': 0} {
		if got := freq(r); math.Abs(got-want) > 1e-12 {
			t.Errorf("%c 的字頻是 %g，要 %g", r, got, want)
		}
	}
}

func TestCompareCountsFixedAndBroken(t *testing.T) {
	tab, c, freq := setup(t)
	// 丙乙：前文把乙換到第一。丙甲：前文反而讓甲掉到第二。句首的甲兩邊都對。丁只計入字數。
	const times = 50 // 句數要遠多於 CPU 數，漏掉任何一句都看得出來
	got := compare(tab, c, freq, slices.Repeat([]string{"丙乙", "丙甲", "甲", "丁"}, times))
	want := result{
		chars: 6 * times,
		typo:  tally{n: 5 * times, freq: 4 * times, ctx: 4 * times, freq5: 5 * times, ctx5: 5 * times, fixed: times, broke: times},
		same:  tally{n: 3 * times, freq: 2 * times, ctx: 2 * times, freq5: 3 * times, ctx5: 3 * times, fixed: times, broke: times},
	}
	if got != want {
		t.Errorf("得到 %+v，要 %+v", got, want)
	}
}

func TestCompareVariesTheTypo(t *testing.T) {
	tab, c, freq := realTable(t)
	got := compare(tab, c, freq, slices.Repeat([]string{"飯"}, 200)).typo
	if got.freq == 0 || got.freq == got.n {
		t.Errorf("同一個字打錯 %d 次，排第一 %d 次，看起來每次都是同一個錯碼", got.n, got.freq)
	}
}

func TestCompareDoesNotDependOnCPUCount(t *testing.T) {
	tab, c, freq := realTable(t)
	sents := slices.Repeat([]string{"今天天氣很好", "我們明天見"}, 20)
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
	one := compare(tab, c, freq, sents)
	runtime.GOMAXPROCS(4)
	if four := compare(tab, c, freq, sents); one != four {
		t.Errorf("1 個 CPU 得到 %+v，4 個得到 %+v", one, four)
	}
}

func TestTallyTopFive(t *testing.T) {
	var got tally
	got.add(5, 4)
	got.add(-1, 0)
	if want := (tally{n: 2, ctx: 1, ctx5: 2, fixed: 1}); got != want {
		t.Errorf("得到 %+v，要 %+v", got, want)
	}
}

func TestSentences(t *testing.T) {
	tab, _, _ := setup(t)
	got, skipped, err := sentences(strings.NewReader("# 甲甲\n甲乙，丙 bug 乙\n甲戊\n"), tab)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"甲乙", "丙", "乙"}; !slices.Equal(got, want) || skipped != 1 {
		t.Errorf("得到 %q、略過 %d 句，要 %q、略過 1 句", got, skipped, want)
	}
}

func TestRowKeepsColumnOrder(t *testing.T) {
	got := row("文章", 20, "猜錯碼", tally{n: 10, freq: 1, ctx: 2, freq5: 3, ctx5: 4, fixed: 5, broke: 6})
	if want := "| 文章 | 20 | 猜錯碼 | 10 | 10.00% | 20.00% | 30.00% | 40.00% | 5 | 6 |"; got != want {
		t.Errorf("得到 %s，要 %s", got, want)
	}
	if got, want := row("文章", 0, "同碼字", tally{}), "| 文章 | 0 | 同碼字 | 0 | – | – | – | – | – | – |"; got != want {
		t.Errorf("得到 %s，要 %s", got, want)
	}
}

func TestLoadWords(t *testing.T) {
	dir := t.TempDir()
	for name, text := range map[string]string{"words.tsv": "# 詞\t注音\n今天\tx\n今天\ty\n", "chars.tsv": "# 字\t注音\n天\tx\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if got, want := loadWords(dir), []string{"今天", "天"}; !slices.Equal(got, want) {
		t.Errorf("得到 %q，要 %q", got, want)
	}
}

func TestWildcardsCountListedCharacters(t *testing.T) {
	// a 開頭有 60 個較常用的字，排在「乙」前面，只有前文能把它拉進來。
	var b strings.Builder
	b.WriteString("a\t")
	for r := rune(0x4e00); b.Len() < 2+3*60; r++ {
		if r != '乙' && r != '丙' {
			b.WriteRune(r)
		}
	}
	b.WriteString("\nabcd\t乙\nm\t丙\n")
	tab, err := table.Read(strings.NewReader(b.String()))
	if err != nil {
		t.Fatal(err)
	}
	m := lm.NewMem()
	m.SetUni("丙乙", .05)
	c := decode.NewContext(m, []string{"丙乙"}, .9)
	freq := func(r rune) float64 {
		if r == '乙' {
			return 0
		}
		return 1
	}
	const times = 50
	got := wildcards(tab, c, freq, slices.Repeat([]string{"丙乙"}, times), 2*times)
	both := hits{n: times, freq: times, ctx: times}
	// 前兩碼*尾碼、首碼*尾碼、前兩碼* 只對到「乙」；首碼* 還對到另外 60 個字。
	for i, want := range []hits{both, both, both, {n: times, ctx: times}} {
		if got[i].all != want || got[i].rare != (hits{}) {
			t.Errorf("%s：得到 %+v，要 %+v，沒有較罕用的字", shapes[i].name, got[i], want)
		}
	}
}

func TestWildcardsSamplesAtMost(t *testing.T) {
	tab, c, freq := realTable(t)
	for sample, want := range map[int]int{300: 300, 299: 150, 150: 150, 100: 100} {
		if n := wildcards(tab, c, freq, slices.Repeat([]string{"飯"}, 300), sample)[0].all.n; n != want {
			t.Errorf("300 個字最多抽 %d 個，量了 %d 個，要 %d 個", sample, n, want)
		}
	}
}

func TestWildcardsRareStartsAfterTheTop1000(t *testing.T) {
	tab, c, _ := realTable(t)
	chars := slices.Sorted(maps.Keys(tab.Codes))
	at := slices.Index(chars, '飯')
	// 飯排第 1000 名，它的下一個字排第 1001 名。
	scores := map[rune]float64{}
	for i, r := range chars[at-999:] {
		scores[r] = float64(len(chars) - i)
	}
	freq := func(r rune) float64 { return scores[r] }
	next := chars[at+1]
	if len(tab.Codes[next][0]) < 2 {
		t.Fatalf("%c 只有一碼", next)
	}
	for r, want := range map[rune]int{'飯': 0, next: 1} {
		if n := wildcards(tab, c, freq, []string{string(r)}, 1)[3].rare.n; n != want {
			t.Errorf("%c 算較罕用的次數是 %d，要 %d", r, n, want)
		}
	}
}

func TestWildRow(t *testing.T) {
	got := wildRow("文章", "首碼", "全部", hits{n: 10, freq: 3, ctx: 4})
	if want := "| 文章 | 首碼 | 全部 | 10 | 30.0% | 40.0% |"; got != want {
		t.Errorf("得到 %s，要 %s", got, want)
	}
	if got, want := wildRow("文章", "首碼", "較罕用", hits{}), "| 文章 | 首碼 | 較罕用 | 0 | – | – |"; got != want {
		t.Errorf("得到 %s，要 %s", got, want)
	}
}
