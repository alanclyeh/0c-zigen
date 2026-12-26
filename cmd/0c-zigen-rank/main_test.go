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

// aheadTable：a 是「日」的碼；前文是「丙」時「乙」最可能，其餘時候「甲」最可能，「戊」最不可能。
func aheadTable(t *testing.T) (*table.Table, *decode.Context) {
	tab, err := table.Read(strings.NewReader("a\t日\nabcd\t甲\nabd\t乙\nace\t丁\nafg\t戊\nm\t丙\n"))
	if err != nil {
		t.Fatal(err)
	}
	m := lm.NewMem()
	m.SetUni("甲", .8)
	m.SetUni("乙", .1)
	m.SetUni("日", .01)
	m.SetUni("丁", .005)
	m.SetUni("戊", .001)
	m.SetUni("丙", .01)
	m.SetBi("丙", "乙", .9)
	words := []string{"甲", "乙", "丙", "丁", "戊", "日"}
	return tab, decode.NewContext(m, words, .9)
}

func TestAheadCountsKeysAndMarks(t *testing.T) {
	tab, c := aheadTable(t)
	const times = 50 // 句數要遠多於 CPU 數，漏掉任何一句都看得出來
	for _, x := range []struct {
		name, sent string
		want       hints
	}{
		// a 之後「日」在 1、「甲」在 2：按 2 或 Tab 共兩鍵，不猜要五鍵。
		{"第一碼就猜對", "甲", hints{n: times, plain: 5 * times, pick: 2 * times, tab: 2 * times,
			codes: [2]int{times, times}, listed: [2]int{times, times}, marks: times, rightMarks: times}},
		// 「乙」排在猜字第二，數字選得到；a、ab 都標示「甲」，打完 abd 才沒有。
		{"標示猜錯", "乙", hints{n: times, plain: 4 * times, pick: 2 * times, tab: 4 * times,
			codes: [2]int{times, times}, listed: [2]int{times, times}, marks: 2 * times}},
		// a 的前三個是甲、乙、丁，沒有「戊」；af 只剩「戊」。
		{"第二碼才列出", "戊", hints{n: times, plain: 4 * times, pick: 3 * times, tab: 3 * times,
			codes: [2]int{times, times}, listed: [2]int{0, times}, marks: 2 * times, rightMarks: times}},
		// 「丙」只有一碼，沒有猜字；接著的「乙」依前文排第一。
		{"依前文", "丙乙", hints{n: 2 * times, plain: 6 * times, pick: 4 * times, tab: 4 * times,
			codes: [2]int{times, times}, listed: [2]int{times, times}, marks: times, rightMarks: times}},
		// 打 a 就是「日」，但標示的是「甲」。
		{"碼打完時的標示也算", "日", hints{n: times, plain: 2 * times, pick: 2 * times, tab: 2 * times, marks: times}},
	} {
		t.Run(x.name, func(t *testing.T) {
			if got := ahead(tab, c, slices.Repeat([]string{x.sent}, times), 1000); got != x.want {
				t.Errorf("得到 %+v，要 %+v", got, x.want)
			}
		})
	}
}

func TestAheadSamplesAtMost(t *testing.T) {
	tab, c := aheadTable(t)
	for sample, want := range map[int]int{300: 300, 299: 150, 100: 100} {
		if n := ahead(tab, c, slices.Repeat([]string{"甲乙丙"}, 100), sample).n; n != want {
			t.Errorf("300 個字最多抽 %d 個，量了 %d 個，要 %d 個", sample, n, want)
		}
	}
}

func TestAheadRow(t *testing.T) {
	got := aheadRow("文章", hints{n: 10, plain: 45, pick: 25, tab: 31, codes: [2]int{8, 4}, listed: [2]int{6, 3}, marks: 5, rightMarks: 4})
	if want := "| 文章 | 10 | 4.50 | 2.50 | 3.10 | 75.0% | 75.0% | 50.0 | 80.0% |"; got != want {
		t.Errorf("得到 %s，要 %s", got, want)
	}
	if got, want := aheadRow("文章", hints{}), "| 文章 | 0 | – | – | – | – | – | – | – |"; got != want {
		t.Errorf("得到 %s，要 %s", got, want)
	}
}
