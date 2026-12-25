// 0c-zigen-rank 比較倉頡候選字依字頻與依前文排序的成績，每個文字檔一列，輸出 Markdown 表格。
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
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"unicode"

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
