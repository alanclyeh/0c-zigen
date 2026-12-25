#!/bin/sh
# 下載固定版本的語言模型與文章，跑出倉頡依字頻與依前文排序的成績。下載的檔案放在 build/rank，重跑時沿用。
set -eu
cd "$(dirname "$0")/.."
dir=build/rank
mkdir -p "$dir"

# get <檔名> <SHA-256> <網址>
get() {
	if ! echo "$2  $dir/$1" | shasum -a 256 -c -s 2>/dev/null; then
		curl -fsSL -o "$dir/$1" "$3"
		echo "$2  $dir/$1" | shasum -a 256 -c -s || { echo "$1 的雜湊不符" >&2; exit 1; }
	fi
}

get ime.tar.xz ebffb0f7abca7905f057add369e2f1b4dc926cb1f3f956c97c04b23c64c4bbc2 \
	https://github.com/0c-biggo/0c-ime/releases/download/v0.9.7/0c-ime-0.9.7.tar.xz
get ptt.csv 1f3689826277cf6a34e10ff633c6fec9a2cebb5985daec5a37f8a4f87dc87a88 \
	https://raw.githubusercontent.com/zake7749/Gossiping-Chinese-Corpus/65b7e3630a560223a2b4d702d78d120d5ff1e8dd/data/Gossiping-QA-Dataset-2_0.csv
get pud.conllu 38ad4f76224567a275f3492a87a9b7ed91690b8f0959ee4eabac0ae022d6cf41 \
	https://raw.githubusercontent.com/UniversalDependencies/UD_Chinese-PUD/21371e545b51464a9dd714f88efb03878cc8d111/zh_pud-ud-test.conllu

tar -xJf "$dir/ime.tar.xz" -C "$dir"
# 論壇問答有七十多萬行，去掉重複、固定亂數打亂後取 3,500 行。
python3 - "$dir" <<'PY'
import random, sys
d = sys.argv[1]
lines = open(f"{d}/ptt.csv", encoding="utf-8").read().split("\n")[1:]
lines = sorted({l for l in lines if l})
random.Random(7).shuffle(lines)
open(f"{d}/論壇問答.txt", "w", encoding="utf-8").write("\n".join(lines[30000:33500]) + "\n")
PY
sed -n 's/^# text = //p' "$dir/pud.conllu" >"$dir/新聞與百科.txt"
cp testdata/articles/chat.txt "$dir/聊天與 prompt（AI 寫）.txt"

go run ./cmd/0c-zigen-rank -ime "$dir/0c-ime-0.9.7" "$dir/聊天與 prompt（AI 寫）.txt" "$dir/論壇問答.txt" "$dir/新聞與百科.txt"
