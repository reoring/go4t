# 法則: 扱える範囲と限界

[English](laws.md)

## はじめての法則の読み方

クライアントがサーバーに作成要求を送った直後に再起動しました。
**クライアントが再起動すると、送った要求まで取り消されるのでしょうか。**
ここでは、取り消されないものとします。まず Go のテストで、次に go4t の法則で表してみましょう。

### 1. Go のテストから始める

クライアントが何をしているかを `Stage`、通信中の要求や応答を `Wire` で表します。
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

まずはこの 3 行だけ読んでみてください。コードの全文は手順 9 にあります。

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

左辺の `step` は再起動後の状態を返します。そこから `.wire` で一つの値だけを取り出し、
右辺の期待値と比べています。再起動の前後で**状態全体が同じ**かどうかを比べているわけではありません。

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
`deriving Eq` を付けると、後で出てくる `_request` の中でこれらの値を比較できます。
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

なぜ `stage` だけが変わったのでしょうか。`step` は `Restart` を受け取ると `_restart` を呼びます。
`_restart` が最初に調べるのは、送信中の要求があるかどうかです。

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

左右が同じになりました。これで証明は終わりです。go4t では、この証明方法を `refl` と呼びます。
証明の書き方を指定しなければ、go4t はまず `refl` を試します。
証明したのはモデルの性質であって、実際のサーバーが要求を受理するかどうかではありません。

### 8. わざと間違えて反例を見てみる

手順 9 のコードをコピーして、`_restart` の最初の分岐を `s{stage: Idle}` から
`s{stage: Idle, wire: Quiet}` に変えてみてください。もう一度 `go4t check restart.gt` を
実行すると、次のように左右の違いが表示されます。

```text
LHS: Quiet
RHS: Creating
```

`LHS` が計算結果、`RHS` が期待値です。反例として `s = State(Idle, Quiet)` が表示されることがあります。
「最初から `Quiet` なの？」と思ったら、手順 5 を思い出してください。これは元の `s` です。
法則の中で `wire` を `Creating` に変えてから `step` を呼んだのに、再起動処理がそれを消してしまったのです。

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

## 法則とは

`law` に等式を書き、`go4t check` で選んだテスト入力だけでなく全入力について検証できます。

```go4t
package main
law distribute(a Int, b Int, c Int) { (a + b) * c == a * c + b * c }
proof distribute(a, b, c) { refl }
func main() IO[Unit] { ioPure(unit()) }
```

等式は `Eq` インスタンスとは独立した定義的等価です。`refl`、コンストラクタの
`match`、条件の `if`、構造的帰納法を含む `rewrite` を組み合わせて証明します。
対象は条件を満たす純粋で停止する依存だけで、信頼されない extern は除外されます。
Float 型の式は除外されますが、`dyn.Value` のように Float を含むだけのデータ型は量化変数に使えます。
`Map` は記号的にモデル化され、`mapLookup(mapInsert(m, k, v), k2)` は
キーが等しいかどうかのケース分けに簡約されます。法則の実行時コードは生成されません。
[チュートリアル §14](tutorial.md#14-laws) に cancel の冪等性、
`freshness` の `staleIff`、リストの帰納法の例があり、`laws/testdata/placement.gt` と
`refactor_v2.gt` に Map を持つ決定ロジックとリファクタ同値の証明があります。

`refl` に失敗すると、証明が止まった位置と両辺の正規形を表示し、反例を探します。
法則の元の引数に境界値などの 64 候補、固定 seed の乱数による 64 候補を代入します。
探索は正規化器の中で行い、候補ごとにステップ数の上限を設けます。Go ツールチェーンは不要です。
`""` や `0` などの標準の候補に加え、法則の両辺、`requires` 節、
そこから呼び出す関数に現れる String と Int のリテラルも候補に使います。
たとえば `(a + 1 > a) == true` は Int の桁あふれで成立しません:

```text
counterexample: a = 9223372036854775807
  LHS: false
  RHS: true
```

反例が見つからなければ、
`no counterexample in 128 candidates: the law may hold; this proof needs a case split, rewrite or induction`
と表示します。これは法則が正しいことの証明ではありません。
候補を生成できない型には `counterexample search skipped: no candidates for <type>` と表示します。
Float や handle を含む型、未対応の Map キー型、深さの上限内で値を作れない型は探索しません。
両辺が具体的な値まで正規化されて異なるときだけ反例を報告します。
未簡約の項が残った候補やステップ数の上限に達した候補は捨てます。
証明が通った法則では、`requires` があるときだけ前提を満たす引数を探し、反例は探しません。

変数はソースの名前で表示し、一つの診断内で異なる変数の名前が衝突するときだけ `#n` を付けます。
多項式は `now - at` や `2 * a - b + 1` と表示します。
比較の向きは正規形のまま、不要な外側の括弧を省きます。
`stuck on:` の項は `LHS:` / `RHS:` と同じ表記です。

**扱えるもの:** 関数を含まないデータ(ADT、レコード、`List`、`Option`、`Result`、`Map`)、
`o{field: v}` による「他のフィールドは任意」型の不変条件、ゲート順、早期 return、冪等性、
分岐の網羅、構造的帰納、二つの `decide` の同値性、`requires` による前提条件付きの等式。
構造的帰納には std の `filter`/`head`/`append` に加え、
`std/list` が定義する `length`、`sum`、`product`、`count`、`reverse`、
`zipWith`、`unzip`、`partition`、`flatten`、`intercalate`、`init`、`span`、
`findIndex`、`indexed` の構造的モデルも使えます。
たとえば長さを保存する map や append の法則は、ライブラリ関数のまま証明できます。
実行時の累積変数による実装は変わらず、Int の周回もモデルに反映されます。
同名のユーザー関数には適用せず、コールバックの依存検査も省略しません。
各式と対象外の理由は [ADR 0014](adr/0014-structural-models-for-std-list.md) に記載しています。

**扱えないもの:** `Set`/`Array`、文字列の中身の推論、制限のない整数の順序演算、
他の fold の累積変数に関する自動的な一般化、二つの記号的な Map の等式。

証明の長さは分岐数に比例しますが、それは仕様自体の複雑さであって証明器の制約ではありません。

## 前提条件と順序

`law successor(a Int) requires a < 9223372036854775807 { (a + 1 > a) == true }`
は `proof successor(a) { refl }` で証明できます。`requires` は予約語ではありません。
Bool 型の前提条件には、等式の両辺と同じ純粋性・停止性・Float・一階の制約が適用されます。
証明は前提条件を真と仮定し、最上位の `&&` を個別の仮定に分けます。
帰納法の仮説を含む `rewrite` は、具体化した前提条件が現在の仮定の下で
`true` に簡約される場合に限り使えます。実行時の検査は生成されません。
`requires` と `sample` の併用はできません。

範囲は通常の Bool 関数として再利用できます。たとえば
`func inRange(t Int, at Int, now Int) Bool { 0 <= t && t <= 1000 && 0 <= at && at <= now && now <= 2000 }`
を定義し、各法則に `requires inRange(t, at, now)` と書きます。
関数を展開すると、範囲を直接書いたときと同じ仮定が得られます。

証明を始める前に、各条件を順に検査して仮定に加えます。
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
引数の型が探索の対象外なら、試した候補数は 0 です。CLI とエディタの両方で警告を表示します。

順序推論は二段階です。

- **全順序:** 正規化した Int/String の項を内部構造に立ち入らず扱い、
  反射性・反対称性・推移性・全順序性と定数の順序を使います。
  `a < b && b < c` から `a < c` を導けますが、`a + 1` と `a` は別の項です。
- **ラップしない Int 演算:** 定数との比較から範囲を絞り、任意精度整数で区間解析します。
  両辺とその差、および単項式の途中の積が int64 に収まる場合だけ、
  比較を `0 ⋈ (q - p)` に正規化します。定数の差、または仮定した非負の一次式を
  最大二つ足して非負定数を加えた形を判定します。厳密な不等号には、
  厳密な不等号の仮定か正の定数が必要です。逆向きの規則で反証もできます。

完全な算術ソルバーではなく、非線形の判定、`/`・`%` の推論、文字列の算術は対象外です。
範囲の制約なしでは `a + 1 > a` は証明できず、
`now >= at + t` と `now - at >= t` も一致するとは限りません。
[TTL の例](../laws/testdata/requires_ttl.gt)では、範囲を指定して経過時間の法則を証明します。
