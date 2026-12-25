package decode

import (
	"maps"
	"math"
	"slices"
	"strings"
	"testing"
)

func (t toy) Successors(left string, fn func(string, float64)) {
	for k, p := range t.bi {
		if w, ok := strings.CutPrefix(k, left+" "); ok {
			fn(w, p)
		}
	}
}

func context() *Context {
	lm := toy{
		uni: map[string]float64{
			"天": .001, "夫": .002, "吃": .01, "飯": .001, "反": .01, "我": .02,
			"今天": .01, "今夫": .02, "電影院": .03,
			"大": .001, "學": .001, "大學": .01, "生": .001, "費": .001,
		},
		bi: map[string]float64{"<s> 天": .5, "吃 飯": .3, "吃 今天": .3, "大學 生": .2, "學 費": .9},
	}
	return NewContext(lm, slices.Collect(maps.Keys(lm.uni)), .9)
}

// best 回傳分數最高的字，沒有唯一的最高分時回傳空字串。
func best(c *Context, left, rs string) string {
	next := c.Next([]rune(left))
	top, at := 0.0, ""
	for _, r := range rs {
		switch s := next(r); {
		case s > top:
			top, at = s, string(r)
		case s == top:
			at = ""
		}
	}
	return at
}

func TestNextUsesTheTextBefore(t *testing.T) {
	c := context()
	for _, x := range []struct{ name, left, want string }{
		{"句首", "", "天"},
		{"前一個詞", "我吃", "飯"},
		{"沒打完的詞看詞頻", "今", "夫"},
		{"沒打完的詞看前一個詞", "吃今", "天"},
		{"沒有線索時用詞頻，算進以它開頭的詞", "我", "電"},
		{"比較可能的斷詞影響比較大", "大學", "生"},
		{"前文有詞庫沒有的字", "龘吃", "飯"},
		{"很長的前文", strings.Repeat("我龘", 200) + "吃", "飯"},
	} {
		t.Run(x.name, func(t *testing.T) {
			if got := best(c, x.left, "夫天反飯電生費"); got != x.want {
				t.Errorf("%q 之後選 %s，要 %s", x.left, got, x.want)
			}
		})
	}
}

// starts 直接照定義算：在 prev 之後寫下去，以 text 開頭的機率。
func starts(c *Context, words []string, prev, text string) float64 {
	sum := 0.0
	for _, w := range words {
		p := c.lambda*c.lm.Bi(prev, w) + (1-c.lambda)*c.lm.Uni(w)
		if strings.HasPrefix(w, text) {
			sum += p
		} else if rest, ok := strings.CutPrefix(text, w); ok {
			sum += p * starts(c, words, w, rest)
		}
	}
	return sum
}

func TestNextSumsEverySegmentation(t *testing.T) {
	words := []string{"大", "學", "生", "大學", "學生", "大學生", "生活", "學生活動", "活", "活動", "大學生活大學生活"}
	lm := toy{uni: map[string]float64{}, bi: map[string]float64{
		"<s> 大學": .2, "<s> 大": .1, "大 學生": .3, "大學 生": .1, "大學 生活": .4, "大 學": .2, "學 生活": .5, "生 活動": .3, "學生 活": .2,
	}}
	for i, w := range words {
		lm.uni[w] = .01 * float64(i+1)
	}
	c := NewContext(lm, words, .7)
	for _, left := range []string{"", "大", "大學", "大學生", "大學生活", "大學生活大學", "大學生活大學生", "大學生活大學生活"} {
		next := c.Next([]rune(left))
		for _, r := range "大學生活動" {
			got, want := next(r), starts(c, words, bos, left+string(r))
			if math.Abs(got-want) > 1e-9*want {
				t.Errorf("%q 之後 %c 的分數是 %g，要 %g", left, r, got, want)
			}
		}
	}
}
