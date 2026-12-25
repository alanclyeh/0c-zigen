package decode

import "strings"

const maxLeft = 2 * maxWord // 前文最多看幾個字；太長時機率會小到變成 0

// ContextLM 除了 LM，還能列出某個前詞的所有後詞，github.com/0c-biggo/0c-ime/core/lm 的 Compact 符合。
type ContextLM interface {
	LM
	Successors(left string, fn func(w string, p float64))
}

// Context 依前文估計下一個字的機率。可以同時給多個 goroutine 使用。
type Context struct {
	lm     ContextLM
	words  map[string]bool
	prefix map[string]float64 // 開頭 → 以它開頭的詞的 unigram 總和
	lambda float64            // bigram 的權重，其餘給 unigram
}

// NewContext 以 words 建立索引，lambda 與 New 相同。
func NewContext(lm ContextLM, words []string, lambda float64) *Context {
	c := &Context{lm: lm, words: map[string]bool{}, prefix: map[string]float64{}, lambda: lambda}
	for _, w := range words {
		c.words[w] = true
		p := lm.Uni(w)
		for i := range w {
			if i > 0 {
				c.prefix[w[:i]] += p
			}
		}
		c.prefix[w] += p
	}
	return c
}

// Next 回傳 left 之後接某個字的分數，只能用來比較同一個 left 的字。分數是所有斷詞方式的機率總和，最後一個詞可以還沒打完。
//
// left 是同一句裡前面的字，只看最後 maxLeft 個；空的代表句首。
func (c *Context) Next(left []rune) func(rune) float64 {
	left = left[max(0, len(left)-maxLeft):]
	n := len(left)
	// ends[i] 是前 i 個字斷完詞時，最後一個詞 → 機率。
	ends := make([]map[string]float64, n+1)
	ends[0] = map[string]float64{bos: 1}
	for end := 1; end <= n; end++ {
		ends[end] = map[string]float64{}
		for start := max(0, end-maxWord); start < end; start++ {
			w := string(left[start:end])
			// 詞庫沒有的單字也算一個詞，前文才不會斷在這裡。
			if !c.words[w] && end-start > 1 {
				continue
			}
			for prev, p := range ends[start] {
				ends[end][w] += p * (c.lambda*c.lm.Bi(prev, w) + (1-c.lambda)*c.lm.Uni(w))
			}
		}
	}
	next := map[rune]float64{} // 只有 bigram 的部分
	total := make([]float64, n+1)
	for start := max(0, n-maxWord+1); start <= n; start++ {
		open := string(left[start:])
		for prev, p := range ends[start] {
			total[start] += p
			c.lm.Successors(prev, func(w string, q float64) {
				if rest, ok := strings.CutPrefix(w, open); ok {
					for _, r := range rest {
						next[r] += p * c.lambda * q
						break
					}
				}
			})
		}
	}
	return func(r rune) float64 {
		s := next[r]
		for start := max(0, n-maxWord+1); start <= n; start++ {
			s += total[start] * (1 - c.lambda) * c.prefix[string(left[start:])+string(r)]
		}
		return s
	}
}
