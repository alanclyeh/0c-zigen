// 0c-zigen-rank 比較倉頡候選字依字頻與依前文排序的成績，包含猜錯碼、同碼字與萬用字元，再量打到一半先猜字能少按幾鍵，輸出 Markdown 表格。
//
//	go run ./cmd/0c-zigen-rank -ime <0c-ime 原始碼套件> 文章.txt...
//
// 文字檔是 UTF-8 純文字，# 開頭的行不計。每段連續的漢字各自當成一句，標點、英文與數字是界線。
package main

import (
	"bufio"
	"cmp"
	"flag"
	"fmt"
	"io"
	"log"
	"maps"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/0c-biggo/0c-ime/core/lm"

	"github.com/0c-biggo/0c-zigen/internal/decode"
	"github.com/0c-biggo/0c-zigen/internal/table"
)

// tally 是同一批字在兩種排序下的成績。
type tally struct {
	n            int
	freq, ctx    int // 原本的字排第一的次數
	freq5, ctx5  int // 原本的字在前五個的次數
	fixed, broke int // 依前文後才排第一、依前文後不再排第一
}

// add 記一個字在兩種排序裡的位置，從 0 起算，-1 是沒有出現。
func (t *tally) add(freq, ctx int) {
	t.n++
	five := func(at int) bool { return at >= 0 && at < 5 }
	if freq == 0 {
		t.freq++
	}
	if ctx == 0 {
		t.ctx++
	}
	if five(freq) {
		t.freq5++
	}
	if five(ctx) {
		t.ctx5++
	}
	if freq != 0 && ctx == 0 {
		t.fixed++
	}
	if freq == 0 && ctx != 0 {
		t.broke++
	}
}

func (t *tally) merge(o tally) {
	t.n += o.n
	t.freq += o.freq
	t.ctx += o.ctx
	t.freq5 += o.freq5
	t.ctx5 += o.ctx5
	t.fixed += o.fixed
	t.broke += o.broke
}

type result struct {
	chars int
	typo  tally // 兩碼以上的字各打錯一碼後的猜測
	same  tally // 打對時，同碼的字
}

func main() {
	log.SetFlags(0)
	ime := flag.String("ime", "", "0c-ime 原始碼套件解開後的目錄（要有 assets/data/lm.bin 與 data/lexicon）")
	tab := flag.String("table", "tables/cangjie3.tsv", "倉頡碼表")
	sample := flag.Int("wildcards", 5000, "每篇文章最多抽幾個字量萬用字元，0 不做")
	early := flag.Int("ahead", 5000, "每篇文章最多抽幾個字量打到一半先猜字，0 不做")
	flag.Parse()
	if *ime == "" || flag.NArg() == 0 {
		log.Fatal("用法：0c-zigen-rank -ime <0c-ime 原始碼套件> 文章.txt...")
	}
	b, err := os.ReadFile(filepath.Join(*ime, "assets/data/lm.bin"))
	check(err)
	model, err := lm.DecodeCompact(b)
	check(err)
	words := loadWords(filepath.Join(*ime, "data/lexicon"))
	freq := charFreq(model, words)
	f, err := os.Open(*tab)
	check(err)
	t, err := table.Read(f)
	check(err)
	check(f.Close())
	context := decode.NewContext(model, words, .9)

	fmt.Println("| 文章 | 全部字數 | 項目 | 次數 | 排第一：字頻 | 排第一：前文 | 前五個：字頻 | 前五個：前文 | 改對 | 改錯 |")
	fmt.Println("|---|---:|---|---:|---:|---:|---:|---:|---:|---:|")
	var wild, guessed []string
	for _, path := range flag.Args() {
		f, err := os.Open(path)
		check(err)
		sents, skipped, err := sentences(f, t)
		check(err)
		check(f.Close())
		r := compare(t, context, freq, sents)
		if skipped > 0 {
			log.Printf("%s：%d 句含碼表沒有的字，不計", path, skipped)
		}
		name := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
		fmt.Println(row(name, r.chars, "猜錯碼", r.typo))
		fmt.Println(row(name, r.chars, "同碼字", r.same))
		if *sample > 0 {
			for i, w := range wildcards(t, context, freq, sents, *sample) {
				wild = append(wild, wildRow(name, shapes[i].name, "全部", w.all), wildRow(name, shapes[i].name, "較罕用", w.rare))
			}
		}
		if *early > 0 {
			guessed = append(guessed, aheadRow(name, ahead(t, context, sents, *early)))
		}
	}
	if len(wild) > 0 {
		fmt.Printf("\n| 文章 | 萬用字元 | 字 | 次數 | 前 %[1]d 個：字頻 | 前 %[1]d 個：前文 |\n", table.MaxMatches)
		fmt.Println("|---|---|---|---:|---:|---:|")
		fmt.Println(strings.Join(wild, "\n"))
	}
	if len(guessed) > 0 {
		fmt.Println("\n| 文章 | 先猜字：抽樣字數 | 每字按鍵：不猜 | 每字按鍵：選猜字 | 每字按鍵：只按標示的 Tab | 打一碼就列出 | 打兩碼就列出 | 每百字標示 | 標示猜對 |")
		fmt.Println("|---|---:|---:|---:|---:|---:|---:|---:|---:|")
		fmt.Println(strings.Join(guessed, "\n"))
	}
}

// charFreq 回傳字頻：含有這個字的詞的機率總和，算法和 0c-zigen-eval 相同。
func charFreq(m decode.LM, words []string) func(rune) float64 {
	sums := map[rune]float64{}
	for _, w := range words {
		p := m.Uni(w)
		for _, r := range w {
			sums[r] += p
		}
	}
	return func(r rune) float64 { return sums[r] }
}

func row(name string, chars int, item string, t tally) string {
	if t.n == 0 {
		return fmt.Sprintf("| %s | %d | %s | 0 | – | – | – | – | – | – |", name, chars, item)
	}
	p := func(x int) float64 { return 100 * float64(x) / float64(t.n) }
	return fmt.Sprintf("| %s | %d | %s | %d | %.2f%% | %.2f%% | %.2f%% | %.2f%% | %d | %d |",
		name, chars, item, t.n, p(t.freq), p(t.ctx), p(t.freq5), p(t.ctx5), t.fixed, t.broke)
}

// compare 假設前文都打對。每個字隨機打錯一碼，種子固定，結果可重現。t 會依 freq 重排。
func compare(t *table.Table, c *decode.Context, freq func(rune) float64, sents []string) result {
	t.Sort(freq)
	n := runtime.GOMAXPROCS(0)
	parts := make([]result, n)
	var wg sync.WaitGroup
	for w := range n {
		wg.Go(func() {
			for i := w; i < len(sents); i += n {
				rng := rand.New(rand.NewPCG(1, uint64(i)))
				want := []rune(sents[i])
				for j, r := range want {
					one(t, c.Next(want[:j]), freq, r, rng, &parts[w])
				}
			}
		})
	}
	wg.Wait()
	var all result
	for _, p := range parts {
		all.chars += p.chars
		all.typo.merge(p.typo)
		all.same.merge(p.same)
	}
	return all
}

func one(t *table.Table, next, freq func(rune) float64, r rune, rng *rand.Rand, out *result) {
	out.chars++
	code := t.Codes[r][0]
	if rs := t.Chars[code]; len(rs) > 1 {
		sorted := slices.Clone(rs)
		slices.SortStableFunc(sorted, func(a, b rune) int { return cmp.Compare(next(b), next(a)) })
		out.same.add(slices.Index(rs, r), slices.Index(sorted, r))
	}
	if len(code) > 1 {
		near := table.Near(code)
		typo := near[rng.IntN(len(near))]
		out.typo.add(slices.Index(t.Guess(typo, freq), r), slices.Index(t.Guess(typo, next), r))
	}
}

// shapes 是評測用的萬用字元打法：留下前 head 碼與後 tail 碼，中間換成 *。
var shapes = []struct {
	name       string
	head, tail int
}{{"前兩碼 + `*` + 尾碼", 2, 1}, {"首碼 + `*` + 尾碼", 1, 1}, {"前兩碼 + `*`", 2, 0}, {"首碼 + `*`", 1, 0}}

const common = 1000 // 字頻在這個名次以內的字算常用，其餘算較罕用

// hits 是用萬用字元查同一批字的成績。
type hits struct {
	n         int
	freq, ctx int // 原本的字有列出來的次數
}

func (h *hits) merge(o hits) {
	h.n += o.n
	h.freq += o.freq
	h.ctx += o.ctx
}

type wild struct{ all, rare hits }

func wildRow(name, shape, chars string, h hits) string {
	if h.n == 0 {
		return fmt.Sprintf("| %s | %s | %s | 0 | – | – |", name, shape, chars)
	}
	p := func(x int) float64 { return 100 * float64(x) / float64(h.n) }
	return fmt.Sprintf("| %s | %s | %s | %d | %.1f%% | %.1f%% |", name, shape, chars, h.n, p(h.freq), p(h.ctx))
}

// wildcards 從 sents 平均抽最多 sample 個字，把一部分的碼換成 *，量每種打法。假設前文都打對，用最短的碼，* 至少代替一碼。
func wildcards(t *table.Table, c *decode.Context, freq func(rune) float64, sents []string, sample int) [4]wild {
	rare := map[rune]bool{}
	chars := slices.SortedFunc(maps.Keys(t.Codes), func(a, b rune) int {
		return cmp.Or(cmp.Compare(freq(b), freq(a)), cmp.Compare(a, b))
	})
	for _, r := range chars[min(common, len(chars)):] {
		rare[r] = true
	}
	total := 0
	starts := make([]int, len(sents)) // 每句的第一個字是全文第幾個字
	for i, s := range sents {
		starts[i] = total
		total += utf8.RuneCountInString(s)
	}
	step := max(1, (total+sample-1)/sample)
	n := runtime.GOMAXPROCS(0)
	parts := make([][4]wild, n)
	var wg sync.WaitGroup
	for w := range n {
		wg.Go(func() {
			for i := w; i < len(sents); i += n {
				want := []rune(sents[i])
				for j, r := range want {
					if (starts[i]+j)%step == 0 {
						lookUp(t, c.Next(want[:j]), freq, r, rare[r], &parts[w])
					}
				}
			}
		})
	}
	wg.Wait()
	var all [4]wild
	for _, p := range parts {
		for i := range p {
			all[i].all.merge(p[i].all)
			all[i].rare.merge(p[i].rare)
		}
	}
	return all
}

func lookUp(t *table.Table, next, freq func(rune) float64, r rune, rare bool, out *[4]wild) {
	code := t.Codes[r][0]
	for i, x := range shapes {
		if len(code) <= x.head+x.tail {
			continue
		}
		pattern := code[:x.head] + "*" + code[len(code)-x.tail:]
		listed := func(score func(rune) float64) int {
			if slices.ContainsFunc(t.Match(pattern, score), func(f table.Found) bool { return f.Char == r }) {
				return 1
			}
			return 0
		}
		h := hits{1, listed(freq), listed(next)}
		out[i].all.merge(h)
		if rare {
			out[i].rare.merge(h)
		}
	}
}

// hints 是打到一半先猜字的成績。
type hints struct {
	n                 int
	plain, pick, tab  int    // 按鍵數：不猜、選列出的猜字、只在有標示時按 Tab
	codes, listed     [2]int // 打一碼、兩碼時還沒打完的字數，與其中已經列出來的
	marks, rightMarks int    // 只按 Tab 時看到的標示，與其中猜對的
}

func (h *hints) merge(o hints) {
	h.n += o.n
	h.plain += o.plain
	h.pick += o.pick
	h.tab += o.tab
	for i := range h.codes {
		h.codes[i] += o.codes[i]
		h.listed[i] += o.listed[i]
	}
	h.marks += o.marks
	h.rightMarks += o.rightMarks
}

func aheadRow(name string, h hints) string {
	per := func(x, n int, format string, scale float64) string {
		if n == 0 {
			return "–"
		}
		return fmt.Sprintf(format, scale*float64(x)/float64(n))
	}
	return fmt.Sprintf("| %s | %d | %s | %s | %s | %s | %s | %s | %s |", name, h.n,
		per(h.plain, h.n, "%.2f", 1), per(h.pick, h.n, "%.2f", 1), per(h.tab, h.n, "%.2f", 1),
		per(h.listed[0], h.codes[0], "%.1f%%", 100), per(h.listed[1], h.codes[1], "%.1f%%", 100),
		per(h.marks, h.n, "%.1f", 100), per(h.rightMarks, h.marks, "%.1f%%", 100))
}

// ahead 從 sents 平均抽最多 sample 個字，量打到一半先猜字。假設前文與碼都打對、用最短的碼，要的字一出現就選。
func ahead(t *table.Table, c *decode.Context, sents []string, sample int) hints {
	type spot struct {
		left []rune
		want rune
	}
	var spots []spot
	for _, s := range sents {
		rs := []rune(s)
		for i := range rs {
			spots = append(spots, spot{rs[:i], rs[i]})
		}
	}
	step := max(1, (len(spots)+sample-1)/sample)
	n := runtime.GOMAXPROCS(0)
	parts := make([]hints, n)
	var wg sync.WaitGroup
	for w := range n {
		wg.Go(func() {
			for i := w * step; i < len(spots); i += n * step {
				typeAhead(t, c.Next(spots[i].left), spots[i].want, &parts[w])
			}
		})
	}
	wg.Wait()
	var all hints
	for _, p := range parts {
		all.merge(p)
	}
	return all
}

// typeAhead 一碼一碼打出 r。同碼的字最多 6 個，加上猜字不超過一頁 9 個，所以選字都算一鍵。
func typeAhead(t *table.Table, next func(rune) float64, r rune, out *hints) {
	code := t.Codes[r][0]
	plain := len(code) + 1
	pick, tab := plain, plain
	for n := 1; n <= len(code); n++ {
		guesses, sure := t.Ahead(code[:n], next)
		at := slices.Index(guesses, r)
		if n < len(code) && n <= len(out.codes) {
			out.codes[n-1]++
			if at >= 0 {
				out.listed[n-1]++
			}
		}
		if at >= 0 {
			pick = min(pick, n+1)
		}
		if sure && tab == plain {
			out.marks++
			if at == 0 {
				out.rightMarks++
				tab = n + 1
			}
		}
	}
	out.n++
	out.plain += plain
	out.pick += pick
	out.tab += tab
}

// sentences 切出漢字句子。含碼表沒有的字的句子不收，只算進 skipped。
func sentences(r io.Reader, t *table.Table) (out []string, skipped int, err error) {
	s := bufio.NewScanner(r)
	s.Buffer(nil, 1<<24)
	for s.Scan() {
		if strings.HasPrefix(s.Text(), "#") {
			continue
		}
		for _, x := range strings.FieldsFunc(s.Text(), func(r rune) bool { return !unicode.Is(unicode.Han, r) }) {
			if strings.ContainsFunc(x, func(r rune) bool { return len(t.Codes[r]) == 0 }) {
				skipped++
			} else {
				out = append(out, x)
			}
		}
	}
	return out, skipped, s.Err()
}

func loadWords(dir string) []string {
	seen := map[string]bool{}
	for _, name := range []string{"words.tsv", "chars.tsv"} {
		f, err := os.Open(filepath.Join(dir, name))
		check(err)
		s := bufio.NewScanner(f)
		s.Buffer(nil, 1<<20)
		for s.Scan() {
			if w, _, ok := strings.Cut(s.Text(), "\t"); ok && !strings.HasPrefix(w, "#") {
				seen[w] = true
			}
		}
		check(s.Err())
		check(f.Close())
	}
	out := make([]string, 0, len(seen))
	for w := range seen {
		out = append(out, w)
	}
	slices.Sort(out)
	return out
}

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
