// 0c-zigen-eval 量倉頡與速成的選字正確率，以及倉頡打錯一碼時，依字頻與依前文猜回原字的比例。
//
//	go run ./cmd/0c-zigen-eval -ime <0c-ime 原始碼套件> 句子.txt...
//
// 句子檔是 UTF-8 純文字。每段連續的漢字各自當成一句，標點、英文與數字是界線。
package main

import (
	"bufio"
	"cmp"
	"flag"
	"fmt"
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

type stats struct {
	sentences, chars, perfect int
	fixed, fixed5             int // 固定順序：第一個、前五個
	sentence                  int // 整句組字：不改時正確的字
	picks                     int // 整句組字：由左到右逐一選定錯字，直到全對的次數
}

func (a *stats) add(b stats) {
	a.sentences += b.sentences
	a.chars += b.chars
	a.perfect += b.perfect
	a.fixed += b.fixed
	a.fixed5 += b.fixed5
	a.sentence += b.sentence
	a.picks += b.picks
}

var buckets = []struct {
	name string
	max  int
}{{"1–2 字", 2}, {"3–5 字", 5}, {"6–10 字", 10}, {"11 字以上", 1 << 30}}

type result struct {
	by   [4]stats
	miss []string
}

func main() {
	log.SetFlags(0)
	ime := flag.String("ime", "", "0c-ime 原始碼套件解開後的目錄（要有 assets/data/lm.bin 與 data/lexicon）")
	tab := flag.String("table", "tables/cangjie3.tsv", "倉頡碼表")
	lambda := flag.Float64("lambda", .9, "bigram 的權重")
	beam := flag.Int("beam", 20, "每個位置保留的路徑數")
	errs := flag.String("errors", "", "把速成選錯的句子寫到這個檔（正確、Tab、結果）")
	typos := flag.Int("typos", 20000, "依字頻抽字模擬打錯一碼的次數，0 不做；句子檔另外逐字模擬")
	flag.Parse()
	if *ime == "" {
		log.Fatal("要指定 -ime")
	}
	b, err := os.ReadFile(filepath.Join(*ime, "assets/data/lm.bin"))
	check(err)
	model, err := lm.DecodeCompact(b)
	check(err)
	words := loadWords(filepath.Join(*ime, "data/lexicon"))
	freq := map[rune]float64{}
	for _, w := range words {
		p := model.Uni(w)
		for _, r := range w {
			freq[r] += p
		}
	}
	of := func(r rune) float64 { return freq[r] }
	f, err := os.Open(*tab)
	check(err)
	cangjie, err := table.Read(f)
	check(err)
	check(f.Close())
	cangjie.Sort(of)
	quick := cangjie.Quick()
	quick.Sort(of)

	var out *bufio.Writer
	if *errs != "" {
		f, err := os.Create(*errs)
		check(err)
		defer f.Close()
		out = bufio.NewWriter(f)
		defer out.Flush()
	}
	decoders := []struct {
		name string
		t    *table.Table
		d    *decode.Decoder
	}{
		{"倉頡", cangjie, decode.New(model, words, cangjie.Codes, *lambda, *beam)},
		{"速成", quick, decode.New(model, words, quick.Codes, *lambda, *beam)},
	}
	next := decode.NewContext(model, words, *lambda)
	for _, path := range flag.Args() {
		sents, skipped := sentences(path, cangjie)
		fmt.Printf("\n%s：%d 句；另有 %d 句含碼表沒有的字，不計\n", filepath.Base(path), len(sents), skipped)
		for _, x := range decoders {
			r := run(x.d, x.t, sents)
			var all stats
			for i, s := range r.by {
				all.add(s)
				if x.name == "速成" && s.chars > 0 {
					show("  "+buckets[i].name, s)
				}
			}
			show(x.name, all)
			if out != nil && x.name == "速成" {
				for _, m := range r.miss {
					fmt.Fprintln(out, m)
				}
			}
		}
		context(cangjie, next, of, sents)
	}
	if *typos > 0 {
		guess(cangjie, freq, *typos)
	}
}

func show(name string, s stats) {
	p := func(n int) float64 { return 100 * float64(n) / float64(s.chars) }
	fmt.Printf("%s：%d 句 %d 字｜固定順序 第一個 %.2f%% 前五個 %.2f%%｜整句 字正確 %.2f%% 全對 %.1f%%｜每百字選字 固定 %.1f 次、整句 %.1f 次\n",
		name, s.sentences, s.chars, p(s.fixed), p(s.fixed5), p(s.sentence),
		100*float64(s.perfect)/float64(s.sentences), 100-p(s.fixed), p(s.picks))
}

func run(d *decode.Decoder, t *table.Table, sents []string) result {
	n := runtime.GOMAXPROCS(0)
	parts := make([]result, n)
	var wg sync.WaitGroup
	for w := range n {
		wg.Go(func() {
			for i := w; i < len(sents); i += n {
				one(d, t, []rune(sents[i]), &parts[w])
			}
		})
	}
	wg.Wait()
	var all result
	for _, p := range parts {
		for i := range p.by {
			all.by[i].add(p.by[i])
		}
		all.miss = append(all.miss, p.miss...)
	}
	slices.Sort(all.miss)
	return all
}

func one(d *decode.Decoder, t *table.Table, want []rune, r *result) {
	s := stats{sentences: 1, chars: len(want)}
	codes := make([]string, len(want))
	for i, c := range want {
		codes[i] = t.Codes[c][0]
		switch at := slices.Index(t.Chars[codes[i]], c); {
		case at == 0:
			s.fixed++
			s.fixed5++
		case at < 5:
			s.fixed5++
		}
	}
	got := d.Decode(codes, nil)
	for i := range got {
		if got[i] == want[i] {
			s.sentence++
		}
	}
	if s.sentence == len(want) {
		s.perfect = 1
	} else {
		r.miss = append(r.miss, string(want)+"\t"+string(got))
	}
	pinned := make([]rune, len(want))
	for {
		i := 0
		for i < len(want) && i < len(got) && got[i] == want[i] {
			i++
		}
		if i == len(want) {
			break
		}
		if pinned[i] != 0 { // 選定了還是不對：詞庫沒有這個字，剩下的都算要選
			s.picks += len(want) - i
			break
		}
		pinned[i] = want[i]
		s.picks++
		got = d.Decode(codes, pinned)
	}
	for i := range buckets {
		if len(want) <= buckets[i].max {
			r.by[i].add(s)
			break
		}
	}
}

// order 是一種排序的成績：原字排第一、前五個的次數。
type order struct{ first, five int }

func (o *order) add(at int) {
	if at == 0 {
		o.first++
	}
	if at >= 0 && at < 5 {
		o.five++
	}
}

// context 比較倉頡依字頻與依前文排序：每個字隨機打錯一碼後的猜測，以及同碼字。種子固定，結果可重現。
func context(t *table.Table, c *decode.Context, freq func(rune) float64, sents []string) {
	type part struct {
		typos, shared, chars  int
		guess, same           [2]order // 依字頻、依前文
		guessWon, guessLost   int
		sharedWon, sharedLost int
	}
	n := runtime.GOMAXPROCS(0)
	parts := make([]part, n)
	var wg sync.WaitGroup
	for w := range n {
		wg.Go(func() {
			p := &parts[w]
			for i := w; i < len(sents); i += n {
				rng := rand.New(rand.NewPCG(1, uint64(i)))
				want := []rune(sents[i])
				for j, r := range want {
					p.chars++
					code := t.Codes[r][0]
					next := c.Next(want[:j])
					if rs := t.Chars[code]; len(rs) > 1 {
						p.shared++
						a := slices.Index(rs, r)
						b := slices.Index(byScore(rs, next), r)
						p.same[0].add(a)
						p.same[1].add(b)
						if a != 0 && b == 0 {
							p.sharedWon++
						}
						if a == 0 && b != 0 {
							p.sharedLost++
						}
					}
					if len(code) == 1 {
						continue
					}
					near := table.Near(code)
					typo := near[rng.IntN(len(near))]
					p.typos++
					a := slices.Index(t.Guess(typo, freq), r)
					b := slices.Index(t.Guess(typo, next), r)
					p.guess[0].add(a)
					p.guess[1].add(b)
					if a != 0 && b == 0 {
						p.guessWon++
					}
					if a == 0 && b != 0 {
						p.guessLost++
					}
				}
			}
		})
	}
	wg.Wait()
	var all part
	for _, p := range parts {
		all.typos += p.typos
		all.shared += p.shared
		all.chars += p.chars
		for k := range 2 {
			all.guess[k].first += p.guess[k].first
			all.guess[k].five += p.guess[k].five
			all.same[k].first += p.same[k].first
			all.same[k].five += p.same[k].five
		}
		all.guessWon += p.guessWon
		all.guessLost += p.guessLost
		all.sharedWon += p.sharedWon
		all.sharedLost += p.sharedLost
	}
	line := func(name string, n int, o [2]order, won, lost int) {
		p := func(x int) float64 { return 100 * float64(x) / float64(n) }
		fmt.Printf("%s %d 次：排第一 字頻 %.2f%%、前文 %.2f%%｜前五 字頻 %.2f%%、前文 %.2f%%｜改對 %d、改錯 %d\n",
			name, n, p(o[0].first), p(o[1].first), p(o[0].five), p(o[1].five), won, lost)
	}
	line("倉頡打錯一碼", all.typos, all.guess, all.guessWon, all.guessLost)
	line(fmt.Sprintf("倉頡同碼字（全部 %d 字中）", all.chars), all.shared, all.same, all.sharedWon, all.sharedLost)
}

func byScore(rs []rune, score func(rune) float64) []rune {
	rs = slices.Clone(rs)
	slices.SortStableFunc(rs, func(a, b rune) int { return cmp.Compare(score(b), score(a)) })
	return rs
}

// guess 依字頻抽字，隨機打錯一碼，看原字排在猜測的第幾個。種子固定，結果可重現。
func guess(t *table.Table, freq map[rune]float64, n int) {
	var chars []rune
	var sum []float64
	total := 0.0
	for r, p := range freq {
		if len(t.Codes[r]) > 0 && len(t.Codes[r][0]) > 1 {
			chars = append(chars, r)
			total += p
		}
	}
	slices.Sort(chars)
	acc := 0.0
	for _, r := range chars {
		acc += freq[r]
		sum = append(sum, acc)
	}
	rng := rand.New(rand.NewPCG(1, 2))
	var top [3]int
	real := 0
	for range n {
		i, _ := slices.BinarySearch(sum, rng.Float64()*acc)
		r := chars[min(i, len(chars)-1)]
		near := table.Near(t.Codes[r][0])
		code := near[rng.IntN(len(near))]
		if len(t.Chars[code]) > 0 {
			real++
		}
		at := slices.Index(t.Guess(code, func(r rune) float64 { return freq[r] }), r)
		for k, m := range []int{1, 5, 9} {
			if at >= 0 && at < m {
				top[k]++
			}
		}
	}
	p := func(x int) float64 { return 100 * float64(x) / float64(n) }
	fmt.Printf("\n倉頡打錯一碼 %d 次：原字排第一 %.1f%%、前五 %.1f%%、前九 %.1f%%；錯碼剛好是別的字 %.1f%%\n",
		n, p(top[0]), p(top[1]), p(top[2]), p(real))
}

func sentences(path string, t *table.Table) (out []string, skipped int) {
	f, err := os.Open(path)
	check(err)
	defer f.Close()
	s := bufio.NewScanner(f)
	s.Buffer(nil, 1<<24)
	for s.Scan() {
		for _, x := range strings.FieldsFunc(s.Text(), func(r rune) bool { return !unicode.Is(unicode.Han, r) }) {
			ok := true
			for _, r := range x {
				ok = ok && len(t.Codes[r]) > 0
			}
			if ok {
				out = append(out, x)
			} else {
				skipped++
			}
		}
	}
	check(s.Err())
	return out, skipped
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
