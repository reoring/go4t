# 初めての go4t 合成：法則から Go 関数へ、履歴から Operator へ

まず「大きい方を返す」関数を作り、次に「承認より前には公開しない」Operator を作ります。
どちらも要求ファイルは実行しません。合成した通常の `.gt` を `check` に渡します。

この機能を含むソースのルートで、同じシェルから順に実行します。リリース済みの
`@latest` ではなく、このチェックアウトから CLI をビルドします。Bash と Go 1.22 以上が必要です。
以下は中断しても既存の出力を上書きしません。やり直すときは新しい作業ディレクトリを作ります。

```sh
set -eu
root=$PWD
work=$(mktemp -d)
export GOWORK=off
go build -o "$work/go4t" ./cmd/go4t
export PATH="$work:$PATH"
printf '作業場所: %s\n' "$work"
```

## 1. 実装の代わりに三つの法則を書く

この節と次の節だけは Z3 が必要です（検証版 4.13.4）。なければ手順 3 へ進めます。

```sh
z3 --version
cat > "$work/maximum.gt" <<'GT'
package extrema

synth func maximum(a Int, b Int) Int

law commutative(a Int, b Int) { maximum(a, b) == maximum(b, a) }
law upperBound(a Int, b Int) { maximum(a, b) >= a }
law selective(a Int, b Int) { (maximum(a, b) == a) || (maximum(a, b) == b) }
GT
go4t synth "$work/maximum.gt" --bundle "$work/max"
cat "$work/max/derived.spec.gt"
cat "$work/max/source/maximum.gt"
```

`upperBound` に書いたのは `a` 以上という条件だけです。引数を交換しても結果が同じなので、
`b` 以上でもあります。`derived.spec.gt` でこの条件を探してください。さらに `selective` が、
両方より大きな第三の値を返すことを禁じます。`source/maximum.gt` には選んだ関数本体と証明が入ります。

試しに交換法則だけを取り除きます。先頭の引数を返すだけの関数も許されるので、答えが一つに決まりません。

```sh
sed '/^law commutative/d' "$work/maximum.gt" > "$work/ambiguous.gt"
if go4t synth "$work/ambiguous.gt" --bundle "$work/ambiguous" 2> "$work/diagnostic"; then
  echo '予想に反して合成が成功しました' >&2; exit 1
fi
grep UNDERSPECIFIED "$work/diagnostic"
test ! -e "$work/ambiguous"
```

これは制約の矛盾を示す `CONFLICT` とは異なります。探索を打ち切った `BOUNDED` や検証できなかった
`UNKNOWN` でも採用できる実装はありません。複数解を許すと決めたときだけ `synth any func` を使います。

## 2. 選んだ関数を再検査し、Go から呼ぶ

```sh
go4t synth "$work/maximum.gt" --check-bundle "$work/max" > "$work/receipt.json"
grep '"outcome": "RECHECKED"' "$work/receipt.json"
go4t check "$work/max/source"
(
  cd "$work"
  go mod init example.org/lesson
  go mod edit -require=github.com/reoring/go4t@v0.0.0 "-replace=github.com/reoring/go4t=$root"
  go4t build --emit-go extrema --package extrema max/source
  cat > main.go <<'GO'
package main

import (
    "fmt"
    "example.org/lesson/extrema"
)

func main() { fmt.Println(extrema.Maximum(-3, 7), extrema.Maximum(7, -3)) }
GO
  go run .
)
```

最後に `7 7` が表示されます。`check` が証明するのは与えたプログラムに残っている法則です。
`--check-bundle` は元の要求から検査条件を作り直し、保存された実装・証明・IR を照合します。
元の入力は空白を含めて保管し、再検査の出力は Bundle の外に置いてください。ハッシュは署名ではありません。

## 3. 履歴から公開処理を生成する

ここからは独立した例です。`controller/go.mod` に合う Go（1.26.9 以上）と依存モジュールが必要です。
生成時にモデルと生成パッケージを実行するので、信頼する入力とモジュールだけを使います。
クラスタへの接続や CRD のインストールは不要です。

[要求](../controller/example/policies/publication/requirements.gt)には初期状態 `Waiting`、目標 `Live`、
承認成功の記憶と安全条件があります。`step` はありません。[対応表](../controller/example/policies/publication/binding.json)
では `A` が承認、`P` が公開要求です。先に `P` が来ても公開してよい、という意味ではありません。

```sh
cd "$root/controller"
trial=$(mktemp -d ./lesson-XXXXXXXX)
policy=example/policies/publication
go4t controller "$policy/requirements.gt" --machine-binding "$policy/binding.json" -o "$trial/document"
go4t check "$trial/document/source"
cat "$trial/document/report.json"
cat > "$trial/main.go" <<GO
package main

import (
    "fmt"
    op "github.com/reoring/go4t/controller/${trial#./}/document/operator"
)

func main() {
    for _, events := range []string{"P", "PA", "PAP"} {
        state, err := op.Project(events)
        if err != nil { panic(err) }
        fmt.Println(events, state)
    }
}
GO
go run "$trial"
```

期待する出力は次のとおりです。

```text
P Waiting
PA Approved
PAP Live
```

最後のイベントは `P` でも、最初と最後で結果が違います。`Project` はそのオブジェクトの履歴全体を
初期状態から再生します。`report.json` で目標への経路 `Approve → Publish` と、選ばれた表が
一つであることを確認してください。`check` の行の証明だけでは、履歴の安全性は分かりません。

履歴用の再現方法は、元の 2 入力から新しいディレクトリに生成して比較することです。

```sh
go4t controller "$policy/requirements.gt" --machine-binding "$policy/binding.json" -o "$trial/repeated"
diff -qr "$trial/document" "$trial/repeated"
cd "$root"
printf '成果物: %s と %s/controller/%s\n' "$work" "$root" "$trial"
```

同じツールと入力で差分がなければ `diff` は何も表示しません。作業後は表示された今回の 2 ディレクトリだけを
片付けてください。生成は配備ではありません。Manager、権限、書き手の一意性と ConfigMap への書き込みの限界は
[CLI ガイド](cli.ja.md#履歴から-operator-と-crd-を生成する)、証明の前提は[信頼境界](laws-trust.md)を参照してください。
