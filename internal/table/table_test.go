package table

import (
	"bytes"
	"os"
	"slices"
	"strings"
	"testing"
)

func load(t *testing.T) *Table {
	t.Helper()
	f, err := os.Open("../../tables/cangjie3.tsv")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	tb, err := Read(f)
	if err != nil {
		t.Fatal(err)
	}
	return tb
}

func TestCangjie(t *testing.T) {
	tb := load(t)
	for code, want := range map[string]rune{"hqi": '我', "a": '日', "ab": '明'} {
		if !slices.Contains(tb.Chars[code], want) {
			t.Errorf("%s = %s，沒有 %c", code, string(tb.Chars[code]), want)
		}
	}
}

func TestQuickTakesFirstAndLast(t *testing.T) {
	q := load(t).Quick()
	if !slices.Contains(q.Chars["hi"], '我') || !slices.Contains(q.Chars["ab"], '明') || !slices.Contains(q.Chars["a"], '日') {
		t.Fatal("速成碼不是首尾碼")
	}
	for c := range q.Chars {
		if len(c) > 2 || c[0] == 'z' {
			t.Fatalf("不該有 %s", c)
		}
	}
}

func TestRoundTripAndUpstream(t *testing.T) {
	src := "\ufeffname=x\r\n[DATA]\r\na      日\r\na      曰\r\nhqi    我\r\nzxaa   　\r\n"
	tb, err := ReadUpstream(strings.NewReader(src))
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if err := tb.Write(&b); err != nil {
		t.Fatal(err)
	}
	back, err := Read(&b)
	if err != nil || string(back.Chars["a"]) != "日曰" || string(back.Chars["hqi"]) != "我" || string(back.Chars["zxaa"]) != "　" {
		t.Fatal(err, back)
	}
	for _, bad := range []string{"[DATA]\nabcdef 日\n", "[DATA]\na 日月\n", "a 日\n"} {
		if _, err := ReadUpstream(strings.NewReader(bad)); err == nil {
			t.Errorf("%q 應該失敗", bad)
		}
	}
}

func TestGuessFindsEveryKindOfTypo(t *testing.T) {
	tb := load(t)
	flat := func(rune) float64 { return 0 }
	// 我＝hqi：打錯、少打、多打、對調。
	for _, typo := range []string{"hqo", "hq", "hqii", "qhi"} {
		if !slices.Contains(tb.Guess(typo, flat), '我') {
			t.Errorf("%s 猜不到「我」", typo)
		}
	}
	if slices.Contains(tb.Guess("hqi", flat), '我') {
		t.Error("碼本身的字不該列入猜測")
	}
}

func TestAhead(t *testing.T) {
	tb, err := Read(strings.NewReader("a\t日\nab\t明\nabc\t暝日\nabcde\t甲\nac\t乙\nb\t月\nbd\t丁丙\nyy\t戊\nyyy\t〡\nyyyab\t」\nzxab\t、\n"))
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range []struct {
		name, code string
		scores     map[rune]float64
		want       string
		sure       bool
	}{
		{"只列分數最高的三個", "a", map[rune]float64{'甲': 4, '乙': 3, '暝': 2, '明': 1}, "甲乙暝", false},
		{"同分時依字碼", "b", nil, "丁丙", false},
		{"不列碼本身的字，有更長的碼也一樣", "a", map[rune]float64{'日': 9, '甲': 1}, "甲乙明", false},
		{"只看以這個碼開頭的字", "ab", map[rune]float64{'乙': 9, '甲': 6, '日': 4}, "甲日暝", false},
		{"超過七成才有把握", "b", map[rune]float64{'丙': 71, '丁': 29}, "丙丁", true},
		{"剛好七成沒有把握", "b", map[rune]float64{'丙': 7, '丁': 3}, "丙丁", false},
		{"碼本身的字也算進總和", "b", map[rune]float64{'丙': 71, '月': 40}, "丙丁", false},
		{"沒列出來的字也算進總和", "a", map[rune]float64{'甲': 69, '乙': 11, '暝': 10, '明': 10}, "甲乙明", false},
		{"碼本身的字排最前面時沒有把握", "b", map[rune]float64{'月': 9, '丙': 1}, "丙丁", false},
		{"全部零分時沒有把握", "abc", nil, "甲", false},
		{"唯一的字有把握", "abcd", map[rune]float64{'甲': 1}, "甲", true},
		{"打滿五碼", "abcde", map[rune]float64{'甲': 1}, "", false},
		{"還沒打", "", map[rune]float64{'甲': 1}, "", false},
		{"沒有這樣的碼", "bb", nil, "", false},
		{"含萬用字元", "a*", nil, "", false},
		{"不列符號", "y", map[rune]float64{'戊': 1, '〡': 9, '」': 9}, "戊", true},
		{"只有符號的碼", "yyy", map[rune]float64{'」': 1}, "", false},
		{"z 開頭的符號", "z", map[rune]float64{'、': 1}, "", false},
	} {
		t.Run(x.name, func(t *testing.T) {
			got, sure := tb.Ahead(x.code, func(r rune) float64 { return x.scores[r] })
			if string(got) != x.want || sure != x.sure {
				t.Errorf("%q 得到 %q、%v，要 %q、%v", x.code, string(got), sure, x.want, x.sure)
			}
		})
	}
}

func TestAheadSkipsSymbolsInTheRealTable(t *testing.T) {
	tb := load(t)
	flat := func(rune) float64 { return 1 }
	for _, code := range []string{"z", "zx", "yyy"} {
		if got, _ := tb.Ahead(code, flat); len(got) > 0 {
			t.Errorf("%s 列出 %s", code, string(got))
		}
	}
	if got, _ := tb.Ahead("xx", flat); !slices.Contains(got, '〇') {
		t.Errorf("xx 列出 %s，沒有「〇」", string(got))
	}
}
