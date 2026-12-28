# 法則: 扱える範囲と限界

[English](laws.md)

## はじめての法則の読み方

クライアントがサーバーに作成要求を送った直後に再起動しました。
**クライアントが再起動すると、送った要求まで取り消されるのでしょうか。**
ここでは、取り消されないものとします。まず Go のテストで、次に go4t の法則で表してみましょう。

### 1. Go のテストから始める

`Stage` はクライアントが返事を待っているか（`Waiting`）、待っていないか（`Idle`）を表します。
`Wire` は通信中の要求や応答を表します。たとえば `Creating` は、作成要求がサーバーに届く途中という意味です。

Go のテストでは、実際に得た値に `got`、期待する値に `want` という名前をよく使います。
この 2 つが違ったら（`got != want`）、テストは失敗です。
次のコードを `restart_test.go` に保存すると、`go test restart_test.go` で試せます。

```go
package restart

import "testing"

func TestRestartKeepsCreate(t *testing.T) {
	before := State{Stage: "Waiting", Wire: "Creating"}
	after := restart(before)
	if got, want := after.Wire, "Creating"; got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
}

type State struct{ Stage, Wire string }

func restart(s State) State {
	s.Stage = "Idle"
	if s.Wire != "Creating" && s.Wire != "Updating" {
		s.Wire = "Quiet"
	}
	return s
}
```

返事を待っている `Waiting` の状態ではテストが通ります。では、すでに `Idle` だったら？
最初の `Stage` を一つに決めずに、同じことを確かめたいところです。

### 2. 同じことを法則で書く

**法則（`law`）** は、go4t に証明してほしいことを書いたものです。
ここでは、再起動（`Restart`）などの出来事が起きた後の状態を求める関数を `step` と名づけました。
まずは法則の 3 行だけ読んでみてください。コードの全文は手順 9 にあります。

```text
law restartKeepsCreate(s State) {
  step(s{wire: Creating}, Restart).wire == Creating
}
```

`restartKeepsCreate` は法則につけた名前です。`(s State)` は「`State` 型の値を
**どれでも一つ**選んで `s` とする」と読みます。法則の意味は「作成要求の送信中に
クライアントが再起動しても、再起動の直後にはまだその要求が通信中である」です。

### 3. `==` は何と何を比べているのか

Go のテストに出てきた `got` と `want` に対応させると、こうなります。

```text
step(s{wire: Creating}, Restart).wire == Creating
└─────────────────┬─────────────────┘    └───┬──┘
           計算結果 (got)              期待値 (want)
```

go4t は検証結果を表示するとき、`==` の左右を次の略語で区別します。

- **LHS**（Left-Hand Side、左辺）：この例では、再起動後の状態から `.wire` で取り出した値（`got`）。
- **RHS**（Right-Hand Side、右辺）：この例では、期待する値 `Creating`（`want`）。

再起動の前後で**状態全体が同じ**かどうかを比べているわけではありません。
また、`LHS` と `RHS` は式の位置を表すだけです。両方に計算式を書くこともできます。

### 4. `Creating` はどこで定義されているのか

`Creating` は予約語ではありません。この例の中で、次のように定義した値です。

```text
type Wire = Quiet | Creating | Updating | AcceptedReply deriving Eq
type Stage = Idle | Waiting
type State = {stage: Stage, wire: Wire}
type Event = Restart
```

`|` は選択肢の区切りです。`Wire` の値は、通信なし（`Quiet`）、作成要求（`Creating`）、
更新要求（`Updating`）、書き込みを受理したという応答（`AcceptedReply`）のいずれかです。
`Creating` のように型の値を作る名前を**コンストラクタ**と呼びます。
`deriving Eq` は、関数の中で `Wire` の値が等しいかどうかを調べる処理を go4t に作らせる指定です。

`State` は Go の構造体に相当する**レコード**です。`wire: Wire` は
「`wire` という名前のフィールドの型は `Wire`」と読みます。
この例で使うイベントは `Restart` だけです。

### 5. なぜ `Creating` が 2 回出てくるのか

最初の `Creating` は**入力の指定**、後の `Creating` は**期待する結果**です。
`s{wire: Creating}` は、`s` の `stage` を引き継ぎ、`wire` だけを `Creating` にした新しい値です。
元の `s` は書き換えません。Go で構造体をコピーするのと同じです。

```go
before := s
before.Wire = "Creating"
```

### 6. 一度、手で計算してみる

例として `s = State(Waiting, Quiet)` を選びます。括弧の中は `stage`、`wire` の順です。
左辺を内側から順に計算してみましょう。

```text
s{wire: Creating}                     → State(Waiting, Creating)
step(s{wire: Creating}, Restart)      → State(Idle, Creating)
step(s{wire: Creating}, Restart).wire → Creating
```

なぜ `stage` だけが変わったのでしょうか。`step` の中の `match e` は、Go の `switch` のように
`e` の値に応じて処理を選びます。`Restart => _restart(s)` は
「`e` が `Restart` なら、`_restart(s)` の結果を返す」と読みます。

関数名の先頭の `_` は、その関数をこのモジュールの中だけで使うという印です。
`_restart` は `_request` を呼んで、送信中の要求があるかどうかを調べます。
`w Wire` は引数 `w` の型が `Wire`、`Bool` は戻り値が `true` か `false` という意味です。

```text
func _request(w Wire) Bool {
  w == Creating || w == Updating
}
```

`||` は「または」です。`w` に `Creating` を入れると、最初の比較だけで `true` になります。
そこで `_restart` は `s{stage: Idle}` を返します。
クライアントは返事を待つのをやめました。でも、送った要求はまだ通信中です。

### 7. なぜすべての入力について証明できるのか

最初の状態を変えて、もう何通りか試してみましょう。
真ん中の列は、`wire` を `Creating` に変えた**後**、実際に `step` に渡す値です。

| 元の `s` | `step` に渡す状態 | 再起動後の `wire` |
| --- | --- | --- |
| `State(Idle, Quiet)` | `State(Idle, Creating)` | `Creating` |
| `State(Idle, Updating)` | `State(Idle, Creating)` | `Creating` |
| `State(Waiting, Creating)` | `State(Waiting, Creating)` | `Creating` |
| `State(Waiting, AcceptedReply)` | `State(Waiting, Creating)` | `Creating` |

表で試したのは 4 通りです。`stage` は 2 種類、`wire` は 4 種類あるので、
**全件テスト**なら、元の `s` を 2 × 4 = 8 通りすべて試します。

**この証明では、8 通りを一つずつ試す必要がありません。** `s` の値を決めずに考えてみましょう。
元の `wire` が何であっても、法則の中で `Creating` に置き換えます。
もう一つの `stage` は、`_request` がそもそも調べていません。
`Idle` か `Waiting` かを決めなくても、どんな `s` でも同じ計算でここまで進めます。

```text
Creating == Creating
```

左右が同じになりました。これで証明は終わりです。
「ある値はそれ自身と等しい」という性質を**反射律**（reflexivity）と呼びます。
ここから名前を取った `refl` は、両辺を簡単にして同じ式になるかを確かめる証明方法です。
証明の書き方を指定しなければ、go4t は `refl` を使います。
証明したのはモデルの性質であって、実際のサーバーが要求を受理するかどうかではありません。

### 8. わざと間違えて反例を見てみる

法則が成り立たないことを示す具体的な入力を**反例**（counterexample）と呼びます。
手順 9 のコードをコピーして、`_restart` の最初の分岐を `s{stage: Idle}` から
`s{stage: Idle, wire: Quiet}` に変えてみてください。もう一度 `go4t check restart.gt` を
実行すると、反例に続いて `==` の左辺（`LHS`）と右辺（`RHS`）の値が表示されます。

```text
counterexample: s = State(Idle, Quiet)
  LHS: Quiet
  RHS: Creating
```

「最初から `Quiet` なの？」と思ったら、手順 5 を思い出してください。これは元の `s` です。
法則の中で `wire` を `Creating` に変えてから `step` を呼びました。
ところが、書き換えた再起動処理が要求を消したので、期待した `Creating` ではなく `Quiet` が返りました。

### 9. コード全文を試す

次のコードを `restart.gt` に保存して、`go4t check restart.gt` を実行してください。
このままなら証明が通ります。次に、手順 8 の変更を試してみましょう。

```go4t
package restart

type Wire = Quiet | Creating | Updating | AcceptedReply deriving Eq

type Stage = Idle | Waiting

type State = {stage: Stage, wire: Wire}

type Event = Restart

func _request(w Wire) Bool {
  w == Creating || w == Updating
}

func _restart(s State) State {
  if _request(s.wire) {
    s{stage: Idle}
  } else {
    s{stage: Idle, wire: Quiet}
  }
}

func step(s State, e Event) State {
  match e {
    Restart => _restart(s)
  }
}

law restartKeepsCreate(s State) {
  step(s{wire: Creating}, Restart).wire == Creating
}
```

## どの記述が答えを決めるのか

通常のプログラムでは `law` は書いた関数を検査します。`synth` の入力では `law` と
`rules` の各行が、まだ本体のない関数の答えを**決めます**。
その決定に使わせたくない要件は `invariant` に書きます。別の `invariant` は証明の補題に使えません。
証明を省くとコンパイラが生成し、明示した証明は書いたとおりに検査します。

たとえば「許可が取り消されたら公開しない」は、決して公開しないサービスでも守れます。
「この条件なら必ず公開を選ぶ」という要件も対にしましょう。
[両方の検査を試す](law-first.ja.md#答えを決めずに要件を検査する)。
[許可判定や複数の呼び出し](cli.ja.md#判定を自動分割し独立した法則を検査する)も検査できます。
いずれも、いつか実際に公開されることまでは保証しません。
`explore --invariant` は別の機能で、モデルの到達可能な状態を検査します。

## 法則とは

両辺に計算式を書いて、計算の仕方を変えても結果が同じだと示すこともできます。
次の例では `Int` は符号付き 64 ビット整数です。`law` に主張、`proof` に証明方法を書きます。
最後の行は何もしないプログラムです。`IO[Unit]` は意味のある結果を返さない処理を表す型で、
`ioPure(unit())` は何もせずに終了します。法則を検証するだけなら `main` は不要です。

```go4t
package main
law distribute(a Int, b Int, c Int) { (a + b) * c == a * c + b * c }
proof distribute(a, b, c) { refl }
func main() IO[Unit] { ioPure(unit()) }
```

go4t は規則に従って両辺をそれ以上簡単にできないところまで計算します。
この手順を**正規化**、その結果を**正規形**と呼びます。
両辺の正規形が同じなら、二つの式は**定義的に等しい**といいます。
法則の一番外側の `==` はこの方法で等しさを確かめます。関数内の比較に使う `Eq` は呼び出しません。

`refl` だけでは証明できないときは、次のような指示（証明戦術）を組み合わせます。

- `match` は値の作り方ごとに、`if` は条件が真か偽かで証明を分けます。
- `rewrite` は、証明済みの等式の左辺を右辺に置き換えます。
- `induction` は、リストの先頭を除いた残りのような、より小さい部分で同じ主張が成り立つことを使います。これを構造的帰納法と呼びます。

証明に使う関数は純粋で（副作用がなく）、どの入力でも計算が終わる必要があります。
`extern` は go4t の外で実装した Go 関数を指します。証明に使えるのは明示的に信頼されたものだけです。
浮動小数点数（`Float`）の式は証明の対象外ですが、`dyn.Value` のように
型の中に `Float` を含むだけなら法則の引数に使えます。

キーと値を対応づける `Map` は、中身を決めなくても検証できます。
たとえば `mapLookup(mapInsert(m, k, v), k2)` は、キー `k` に値 `v` を入れてから
キー `k2` の値を読む式です。`k` と `k2` が等しいかどうかで証明を分けます。

証明済みの法則から実行時のコードは生成されません。
[チュートリアル §14](tutorial.md#14-laws) では、取り消しを何度繰り返しても結果が同じになる性質（冪等性）を
`cancel` の例で証明します。期限切れの判定 `staleIff` やリストの帰納法の例もあります。
`laws/testdata/placement.gt` と `refactor_v2.gt` には、`Map` を使った判断と、
書き直す前後で結果が同じことを示す証明があります。

`refl` が失敗すると、両辺の正規形と、証明が止まった分岐が表示されます。
`stuck on:` はそれ以上計算できなかった式、`differs at:` は最初に違いが見つかった箇所です。
どちらも、それだけでは法則が誤っているとはいえません。

そこで go4t は反例を探します。境界値などを最大 64 通り、同じ手順で再現できる乱数を最大 64 通り試します。
候補ごとに計算のステップ数に上限があります。Go ツールチェーンは不要です。
`""` や `0` などのほかに、法則の両辺、入力を制限する前提条件（`requires`）、
そこから呼び出す関数に直接書かれた文字列や整数も候補にします。
たとえば `(a + 1 > a) == true` は、`Int` の最大値に 1 を足すと最小値に戻るため成り立ちません。

```text
counterexample: a = 9223372036854775807
  LHS: false
  RHS: true
```

反例が見つからなければ、
`no counterexample in 128 candidates: the law may hold; this proof needs a case split, rewrite or induction`
と表示します。これは法則が正しいことの証明ではありません。
入力の候補を作る仕組みを**生成器**と呼びます。候補を生成できない型には
`counterexample search skipped: no candidates for <type>` と表示します。
`Float` やハンドル（go4t から中身を調べられない Go の値）を含む型、
未対応の `Map` キー型、深さの上限内で値を作れない型は探索しません。
両辺が具体的な値まで正規化されて異なるときだけ反例を報告します。
具体的な値まで計算できなかった候補や、ステップ数の上限に達した候補は捨てます。
証明が通った法則では、`requires` があるときだけ前提を満たす引数を探し、反例は探しません。
平坦な Bool レコードでフィールドとその否定の連言なら、必要な値を固定して残りを偽とし、
元の前提を満たすことを確かめます。合成用の関数で名前を付けた連言も対象です。前提の成立は法則の証明には使いません。

変数はソースの名前で表示し、一つの診断内で異なる変数の名前が衝突するときだけ `#n` を付けます。
多項式は `now - at` や `2 * a - b + 1` と表示します。
比較の向きは正規形のまま、不要な外側の括弧を省きます。
`stuck on:` の項は `LHS:` / `RHS:` と同じ表記です。

**扱えるもの:** 関数を含まないデータ。たとえば `Wire` のような選択肢や `State` のような
フィールドを組み合わせて作る代数的データ型（Algebraic Data Type、ADT）、`List`、`Option`、`Result`、`Map` です。
検証できる性質には、`o{field: v}` でほかのフィールドを任意にしても常に成り立つ条件（不変条件）、
条件を調べる順序、早期 return、冪等性、分岐の網羅、二つの判断関数 `decide` の同値性、
`requires` による前提条件付きの等式があります。
構造的帰納法には標準ライブラリ（`std`）の `filter`/`head`/`append` に加え、
`std/list` が定義する `length`、`sum`、`product`、`count`、`reverse`、
`zipWith`、`unzip`、`partition`、`flatten`、`intercalate`、`init`、`span`、
`findIndex`、`indexed` の構造的モデルも使えます。
たとえば長さを保存する map や append の法則は、ライブラリ関数のまま証明できます。
実行時の累積変数による実装は変わらず、Int の周回もモデルに反映されます。
同名のユーザー関数には適用せず、コールバックの依存検査も省略しません。
各式と対象外の理由は [設計判断の記録（ADR 0014）](adr/0014-structural-models-for-std-list.md) に記載しています。

**扱えないもの:** `Set`/`Array`、文字列の中身の推論、制限のない整数の大小比較、
中身が未確定の二つの `Map` の等式です。
途中までの結果を次の要素に引き継いで計算する処理を畳み込み（fold）と呼びます。
上記以外の畳み込みでは、どんな初期値でも成り立つように証明を自動で一般化することはできません。

## 前提条件と順序

`law successor(a Int) requires a < 9223372036854775807 { (a + 1 > a) == true }`
は `proof successor(a) { refl }` で証明できます。`requires` は予約語ではありません。
前提条件は `Bool` 型の式で、法則の両辺と同じ制約を受けます。
`&&`（かつ）でつないだ条件は、一つずつ順番に真だと仮定します。
前提条件付きの法則を `rewrite` で使うには、渡す引数で前提条件が成り立つと示す必要があります。
帰納法で小さい入力に同じ法則を使うときも同様です。前提条件を実行時に検査するコードは生成されません。
`sample(N)` は証明の代わりに生成した `N` 通りの入力でテストする指定で、`requires` とは併用できません。

範囲は通常の Bool 関数として再利用できます。たとえば
`func inRange(t Int, at Int, now Int) Bool { 0 <= t && t <= 1000 && 0 <= at && at <= now && now <= 2000 }`
を定義し、各法則に `requires inRange(t, at, now)` と書きます。
関数を展開すると、範囲を直接書いたときと同じ仮定が得られます。

証明を始める前に、各条件を順に検査して仮定に加えます。次の表示の `<conjunct>` は
`&&` でつないだ個々の条件を指します。
それまでの仮定から偽と分かる条件があれば、`requires` の位置にエラーを出します。

```text
law <name>: requires can never hold: <conjunct> is false given the conditions before it
```

最初の条件や前提全体が単独で偽になるときは、末尾が `is false` になります。
証明内の `if`・`match` の不可能な分岐には、この検査を適用しません。
検査は完全ではなく、`0 <= a && a <= 10 && a * 2 == 21` は検出できません。
探索候補には、正規化した前提中の Int・String 定数と、桁あふれしない範囲で Int の前後の値も加えます。
前提を満たす候補がなければ、証明失敗時の末尾は
`no arguments satisfying requires were found in 128 candidates: no counterexample could be tried`
になります。証明が通ったときは、代わりに警告を出します。

```text
warning: law <name>: no arguments satisfying requires were found in 128 candidates; the law may say nothing
```

狭い範囲では条件を満たす引数を探索で見逃すこともあるため、警告は終了ステータスを変えません。
引数の型が探索の対象外なら、試した候補数は 0 です。コマンド実行時にもエディタにも警告を表示します。

順序推論は二段階です。

- **大小関係だけを使う:** まず整数や文字列を表す式の中身を調べずに、
  `a < b && b < c` から `a < c` を導きます。この段階では `a + 1` と `a` は別の式で、
  どちらが大きいかはまだ分かりません。
- **桁あふれのない `Int` 演算:** 定数との比較をもとに、各式の値が取りうる範囲を求めます。
  この計算には桁数に制限のない整数を使います。
  両辺とその差、および単項式の途中の積が int64 に収まる場合だけ、
  比較を `0 ⋈ (q - p)` に正規化します。`⋈` は比較演算子の代わりに置いた記号です。
  たとえば `p < q` は `0 < q - p` になります。定数の差、または仮定した非負の一次式を
  最大二つ足して非負定数を加えた形を判定します。厳密な不等号には、
  厳密な不等号の仮定か正の定数が必要です。逆向きの規則で反証もできます。

完全な算術ソルバーではなく、非線形の判定、`/`・`%` の推論、文字列の算術は対象外です。
範囲の制約なしでは `a + 1 > a` は証明できず、
`now >= at + t` と `now - at >= t` も一致するとは限りません。
[有効期間（Time To Live、TTL）の例](../laws/testdata/requires_ttl.gt)では、範囲を指定して経過時間の法則を証明します。
