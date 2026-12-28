# go4t — Go for types

[English](README.md)
+
+<p align="center">
+  <img src="docs/gopher-proof.svg" width="520" alt="黒板で「AならばB、BならばC。よってAならばC」の証明を仕上げるGopherくん">
+</p>

go4t は、Go の検証ツールであり、通常の Go にコンパイルできる小さな言語です。
**製品コードは Go のままでも使えます。** 変更前後の返り値を比較し、Go 関数が
満たすべき法則を証明し、API 呼び出しの間に古くなった判断を検出できます。
検証のためにアプリケーションを go4t ランタイムに依存させる必要はありません。

## 既存の Go プログラムを検証する

| 確かめたいこと | コマンド | 検査する範囲 |
| --- | --- | --- |
| どの関数を抽出できるか | `go4t analyze ./...` | 抽出できる関数と未対応の関数を一覧にします。証明ではありません。 |
| 判断が仕様を満たすか | `go4t check ./...` | [注釈を付けた Go 関数](examples/direct-go/policy/decision.go)や go4t のコードについて法則を検査します。注釈だけでは抽出の確認にとどまります。 |
| 変更で返り値が変わったか | `go4t verify --base HEAD` | HEAD と作業ツリーの変更関数を比較します。注釈は不要です。コミット間なら `--base origin/main --head HEAD` を指定します。 |
| 前に観測した事実をまだ使えるか | `go4t freshness policy.gt --go . --func Reconcile` | 途中の呼び出しで何が変わり得るかを宣言し、関数内の各経路を検査します。 |
| どのイベント順序で安全条件が破れるか | `go4t explore ./...` | モデルの到達可能状態を探索し、違反があれば最短のイベント列を返します。 |

`verify` が比較するのは返り値で、副作用は含みません。`PROVED` は対応する範囲での証明、
`EXHAUSTIVE` は宣言した入力領域・解析経路・到達可能状態の網羅を表します。
探索の打ち切り、未対応、判定不能は検証成功になりません。入力範囲の指定、任意の
Z3 連携、移植時の `extract` と `verify --against` は [CLI リファレンス](docs/cli.md#keep-production-code-in-go)を参照してください。

### 判断が正しくても、根拠が古いことがある

休止期限に達したら接続を開かず、休止処理に入る Gate を考えます。
[修正前の Go](examples/freshness/before/gate.go) は起動要求を問い合わせる**前**に時計を読みます。
期限の 1 ns 前に問い合わせを始め、期限ちょうどに応答が返ると、先ほどの「まだ期限前」
という判断で `Open` を選んでしまいます。[修正後](examples/freshness/after/gate.go) は
問い合わせの**後**に時計を読み、`Drain` を選びます。

Go 1.22 以上を PATH に入れ、このリポジトリのルートで実行します。
以下の検証コマンドは go4t v0.2.0 から使えます。

```sh
go build -o ./go4t ./cmd/go4t
./go4t check examples/direct-go/...
./go4t freshness examples/freshness/deadline.gt --go examples/freshness/after --func Reconcile --against examples/freshness/before
./go4t explore examples/verified-time --invariant safe
```

比較結果は修正前が `before.verdict: COUNTEREXAMPLE`、修正後が `verdict: EXHAUSTIVE` です。
[ポリシー](examples/freshness/deadline.gt)では、時計は進んでも期限は固定です。
「期限切れ」はその後も成り立ちますが、**「まだ期限前」は成り立たなくなります**。
呼び出し順序は Go から読み取り、同じ対象に対して各 API が変え得る事実は人が宣言します。
検査は呼び出し時点までです。送信が間に合っても受理が間に合うとは限らないことを、
[時間モデル](examples/verified-time/time.gt)で別に検証しています。

## go4t で判断を書く

判断そのものを go4t で書くと、コンパイラが次の 3 つを検査します。

1. **状態をデータで表す。** 値は名前の付いたケースのいずれかです
   (`NoTtl | InvalidTtl | TtlNanos(Int)`)。
   `match` にケースが欠けていると、足りないパターンを示すコンパイルエラーになります。
2. **純粋なコードと作用を分ける。** I/O を行う関数は `IO[A]` 型の値を返します。
   純粋関数からは呼び出せません。コンパイラがこの制約を検査します。
3. **法則を書く。** 純粋なコードについて等式を書きます。たとえば
   「TTL が経過したときに限り stale」は
   `isStale(freshness(TtlNanos(t), AtNanos(at), now)) == (now - at >= t)` です。
   `go4t check` は、法則が明記した範囲の**すべての**入力について証明します。
   テストに列挙した入力だけの検査ではありません。

それ以外は、意図的に普段の Go と同じにしています。
出力は読みやすい Go で、`go build` でビルドでき、依存は `go.mod` で管理します。
ビルド時に生成するバインディングを通じて、任意の Go パッケージを呼べます
(`import "go:net/http"`)。
プログラム全体を go4t で書いても、Go プログラムを残して関数を 1 つだけ移してもかまいません。

### 言語を 2 分で試す

PATH に **Go 1.22 以上**が必要です。

```sh
go install github.com/reoring/go4t/cmd/go4t@latest
go4t eval '1 + 2'        # 3
```

`hello/main.gt` を作ります。

```go4t
package main
import "std/string"
func main() IO[Unit] {
  let names = [" Ada ", " Bob "] |> map(string.trim)
  println("Hello, " + string.join(" and ", names) + "!")
}
```

```sh
go4t check hello/main.gt      # type-check (and prove laws, if any)
go4t run hello/main.gt        # Hello, Ada and Bob!
go4t build hello/main.gt      # builds ./main; keeps Go sources in hello/main_gen/
```

Go を知っている方には、[チュートリアル](docs/tutorial.md)があります。
Go での書き方を出発点に、何が変わるかを 18 の短い章で説明します。

## 小さな決定を端から端まで

次は go4t が対象とするコードの例です。
controller が、観測した情報をまだ有効とみなせるか判断します。
TTL とタイムスタンプは、それぞれ未指定や不正な値の可能性があります。

```go4t
package decide

type Ttl       = NoTtl | InvalidTtl | TtlNanos(Int)                 deriving Eq, Debug
type Timestamp = NoTimestamp | InvalidTimestamp | AtNanos(Int)      deriving Eq, Debug
type Freshness = Fresh(Int) | TtlInvalid | TimestampMissing
               | TimestampInvalid | Stale                            deriving Eq, Debug

func freshness(ttl Ttl, observedAt Timestamp, nowNanos Int) Freshness {
  match (ttl, observedAt) {
    (NoTtl, _)                                          => Fresh(0)
    (InvalidTtl, _)                                     => TtlInvalid
    (TtlNanos(_), NoTimestamp)                          => TimestampMissing
    (TtlNanos(_), InvalidTimestamp)                     => TimestampInvalid
    (TtlNanos(t), AtNanos(at)) if nowNanos >= at + t    => Stale
    (TtlNanos(t), AtNanos(at))                          => Fresh(at + t - nowNanos)
  }
}

func main() IO[Unit] { println(debug(freshness(TtlNanos(10), AtNanos(5), 12))) }
```

注目する点は 3 つです。

- 入力は `*time.Time` と `bool` の組み合わせではなく、**直和型**です。
  関数が扱うべき組み合わせがすべてシグネチャに表れています。
- `(TtlNanos(_), InvalidTimestamp)` の分岐を削除すると、`go4t check` は
  `missing: (TtlNanos(_), InvalidTimestamp)` で失敗します。
- **法則**を追加すると、`Stale` のガードを別のチェックの後ろへ動かしたときや
  `>=` を `>` に変えたとき、すべての `t`、`at`、`now` を対象とする検証が失敗します。
  証明は通常、何も書かないか(proof のない法則は `refl` で検査されます)、
  ケース分けで書けます。

  ```text
  func plausible(t Int, at Int, now Int) Bool {
    0 <= t && t <= 1000000000000 && 0 <= at && at <= now && now <= 4000000000000000000
  }
  law staleOnceElapsed(t Int, at Int, now Int) requires plausible(t, at, now) {
    isStale(freshness(TtlNanos(t), AtNanos(at), now)) == (now - at >= t)
  } proof {
    match now - at >= t
  }
  ```

  範囲は通常の `Bool` 関数として 1 度だけ書き、必要な法則すべてで共有します。
  `requires` 句は飾りではありません。`Int` は桁あふれで折り返すため、
  「経過した」が文字どおりの意味を持つのは `at + t` があふれない範囲だけです。
  この句を消すと、`go4t check` は法則を退け、反例を表示します:
  `counterexample: t = 9223372036854775807, at = 1, now = 0`。

Go から使うには、`go4t build --emit-go decide --package decide decide/decide.gt`
を実行します。通常は `//go:generate` 行から実行します。
生成されたパッケージは各関数と、各レコード・直和型に対応する通常の Go の型を公開します。
Go 側は結果に応じて `switch` します。
(`freshness` は型 `Freshness` を返すため、公開される関数名は `FreshnessFn` です。
関数名が `decide` なら `decide.Decide` になります。)

```go
switch step := decide.FreshnessFn(ttl, observedAt, now.UnixNano()).(type) {
case decide.FreshnessStale:
    return requeue(ctx, obj)
case decide.FreshnessTtlInvalid:
    return reject(ctx, obj, "evidence TTL invalid")
// …
}
```

[examples/go-decision-template](examples/go-decision-template) は、この決定をそのまま
コピーして使える Go モジュールにしたものです。`.gt` ファイル 1 つ、`//go:generate` 1 行、
その前に置く Go の API、Go のテストで構成されています。

### 同じ決定を、I/O も go4t で

決定の外側(シェル)を Go で書く必要はありません。作用は `IO[A]` 型の値で、
`do` ブロックがそれを順に実行します。`x <- action` は作用を実行して結果を束縛し、
式をそのまま書けばそれは純粋な値です。「外の世界を読む」ことと
「読んだものを `Timestamp` に解釈する」ことは別の仕事なので、別の関数にします。

```go4t
package main
import "std/io"
import "std/string"

type Ttl       = NoTtl | InvalidTtl | TtlNanos(Int)                 deriving Eq, Debug
type Timestamp = NoTimestamp | InvalidTimestamp | AtNanos(Int)      deriving Eq, Debug
type Freshness = Fresh(Int) | TtlInvalid | TimestampMissing
               | TimestampInvalid | Stale                            deriving Eq, Debug

func freshness(ttl Ttl, observedAt Timestamp, nowNanos Int) Freshness {
  match (ttl, observedAt) {
    (NoTtl, _)                                          => Fresh(0)
    (InvalidTtl, _)                                     => TtlInvalid
    (TtlNanos(_), NoTimestamp)                          => TimestampMissing
    (TtlNanos(_), InvalidTimestamp)                     => TimestampInvalid
    (TtlNanos(t), AtNanos(at)) if nowNanos >= at + t    => Stale
    (TtlNanos(t), AtNanos(at))                          => Fresh(at + t - nowNanos)
  }
}

// Reading the file is IO; deciding what the text means is pure.
func observedAt(path String) IO[Timestamp] {
  do {
    read <- io.tryIO(io.readFile(path))
    match read {
      Err(io.NotFound(_)) => NoTimestamp
      | Err(e)            => io.ioRaise(e)
      | Ok(text)          => match string.parseInt(string.trim(text)) {
        Some(nanos) => AtNanos(nanos)
        None        => InvalidTimestamp
      }
    }
  }
}

func main() IO[Unit] {
  do {
    at     <- observedAt("/var/run/last-seen")
    millis <- io.nowMillis()
    match freshness(TtlNanos(30 * 1000000000), at, millis * 1000000) {
      Fresh(left)      => println("fresh for ${left / 1000000} ms more")
      Stale            => println("stale: re-observe")
      TimestampMissing => println("never observed")
      | other          => io.ioFail("invalid input: " + debug(other))
    }
  }
}
```

`io.tryIO` は失敗しうる作用を `Result` に変えるので、ファイルが無いことを
例外ではなく `NoTimestamp` というケースとして扱えます。それ以外の失敗は
`io.ioRaise` でそのまま投げ直します。`match` の腕は、純粋な値(`NoTimestamp`)でも
作用(`io.ioFail(...)`)でもかまいません。`IO` が期待される位置ではどちらも書けます。
ファイルが無ければ `never observed`、最近の UnixNano が入っていれば
`fresh for 29170 ms more` と表示し、不正な内容なら `invalid input: TimestampInvalid`
で終了コード 1 になります。`freshness` は 1 行も変わっておらず、法則もそのまま成り立ちます。

## Go プログラムへの組み込み方

まずは Go のまま[別ファイルに法則を書く](examples/direct-go/check.gt)だけで始められます。
Go を生成する場合も、どこまで移すかは選べます。

| 構成 | Go に残す部分 | go4t が担当する部分 | 例 |
| --- | --- | --- | --- |
| 外側を Go、決定ロジックを go4t にする | クライアント、reconcile ループ、観測と操作の適用 | `decide` | [go-shell](examples/go-shell)、[node-drain-controller](examples/node-drain-controller) |
| 外側を Go、controller を go4t にする | クライアントとループ | Go のクライアントをネイティブハンドルとして受け取る、公開 IO 関数の `observe`、`decide`、`apply` | [node-drain-shell](examples/node-drain-shell)、[approval-controller](examples/approval-controller) (実際の controller。Go は 271 行から 88 行になり、6 つのテストは無変更) |
| プログラム全体を go4t にする | なし。`main` も go4t | すべて。Go パッケージは `import "go:…"` で呼ぶ | [node-drain-typed](examples/node-drain-typed) (kind クラスタで 3 時間の連続稼働試験を実施) |

境界の規則は単純です。**情報が失われる変換はしません。**
すべてのフィールドが公開されている Go の構造体は、レコードとしてコピーします。
それ以外 (`*kubernetes.Clientset`、`error`、構造体内の `time.Time` など) は、
同一性を保った不透明なハンドルとして渡します。
情報を失う可能性がある操作には名前の付いた関数があり、意図して呼び出します。
詳細、使い方、生成される名前は [docs/go-interop.md](docs/go-interop.md) にあります。

## なぜ Go だけでは足りないか

reconciler、ワークフローエンジン、ポリシー評価、料金ルールでは、
部分的にしか分からない多くの事実をもとにした判断が難しい部分です。
Go はその事実を `(value, ok)` の組、sentinel 値、nil になりうるポインタ、
bool フラグで表します。判断は早期 return の連鎖になり、
すべてのケースを扱えているかはテストでしか示せません。

| 決定ロジックで必要なこと | go4t | Go |
| --- | --- | --- |
| N 個の名前付きケースのいずれかである状態 | 直和型 (`A \| B(Int) \| C`) | const + コメント、または `*T` + `bool` |
| 「すべてのケースを扱ったか?」 | 網羅性検査付きの `match`。欠けたパターンを列挙するコンパイルエラー | `default:` を書いて済ませる |
| エラーをデータとして扱う | `Result[E, A]`、`Option[A]`、`do` による逐次処理 | `(T, error)` と `if err != nil` |
| 決定ロジックが I/O をしない保証 | 作用は `IO[A]` 型の値。純粋関数からは実行できない | 規律 |
| ネストしたデータの等価・順序・デバッグ表示 | `deriving Eq, Ord, Debug, Show` | 手書きか `reflect.DeepEqual` |
| コンテナに対する汎用的な操作 | 型クラス、高カインド (`Functor`、`Monad`、`Monoid`) | 型ごとにコピー |
| 「この不変条件はすべての入力で成り立つ」 | `law` + `proof`。コンパイル時にすべての値について検査 | 選んだ入力のテーブルテスト、またはランダム入力の property-based testing (`rapid`) |

最後の行には注釈が要ります。同じ決定ロジックに対して、
`rapid` による property-based testing は、試したバグ注入をすべて検出しました。
法則が加えるのは、確率ではなく証明です。
`if` が 2 つで済む `decide` なら、Go のままで十分です。

証明が届いて生成器が届かないのは、入力の形を人が決めなければならない場面です。
node-drain controller は DaemonSet の Pod に手を出してはならず、
Pod は owner reference の*どれか 1 つ*が DaemonSet なら DaemonSet の Pod です。

```text
law daemonSetOwnerAnywhere(prefix List[meta.OwnerReference], owner meta.OwnerReference, rest List[meta.OwnerReference]) {
  ownedByDaemonSet(append(prefix, Cons(owner{kind: "DaemonSet"}, rest))) == true
}
```

`meta.OwnerReference` は `import "go:…"` で束縛した `k8s.io/apimachinery` の実際の型です。
この法則は、すべての prefix、すべての suffix、owner の他のすべてのフィールドについて成り立ちます。
証明は `prefix` に対する帰納法です
([examples/node-drain-typed](examples/node-drain-typed/decide.gt))。
同じ性質を `rapid` で試すには、まず owner reference のリストの生成器を書く必要があり、
検査できるのはその生成器が作るリストについてだけです。

**速度。** 実行コストは推測ではなく計測しています ([bench/PERF.md](bench/PERF.md))。
値をボックス化せずに済むコードの実行時間は、同等の Go の 1.6〜4 倍です。
ホットループ内で永続 `Map` を更新すると 19〜24 倍になります。
これは他の永続コレクションと同じく、永続性のためのコストです。
IO 専用の代替である `std/mutmap` は 5 倍です。
決定ロジックや controller はマップを*読む*ため、この更新コストはかかりません。

## 法則の概要

法則は純粋なコードについての等式で、証明にはその検査方法を書きます。
たいていの証明は短く書けます。

```go4t
package main
law distribute(a Int, b Int, c Int) { (a + b) * c == a * c + b * c }
proof distribute(a, b, c) { refl }
func main() IO[Unit] { ioPure(unit()) }
```

証明は `refl`、コンストラクタの `match`、ガードの `if`、`rewrite`、
`induction` を組み合わせて書きます。
`proof { auto }` は証明済みの補題や場合分けを試し、対応するスカラー式では
必要に応じて Z3 も使います。
証明済みの法則から実行時コードは生成されません。
法則は一階のデータ (直和型、レコード、リスト、マップ、`Int`、`String` など) と、
それらを扱う純粋関数を対象とします。I/O は対象外です。
また、不透明な Go 関数に依存する等式は、サンプルによる検査 (`sample(N)`) だけが可能です。
`go4t test` で実行しますが、証明済みとはみなしません。

法則には前提条件 (`requires 0 <= a && a < limit`) を書けます。
`Int` は 64 ビットで折り返すため、比較を判定するのは、仮定から桁あふれが起きないと分かる場合だけです。
`a + 1 > a` は、範囲の指定がなければ退けられ、指定があれば証明できます。
証明に失敗すると、`go4t check` は両辺が食い違う具体的な引数を探して表示します。
法則が誤っている場合と、証明が足りない場合を見分けられます。

法則で表せることと表せないことは [docs/laws.md](docs/laws.md)、
「証明済み」が何に依拠し、それを実際のランタイムとどう突き合わせているかは
[docs/laws-trust.md](docs/laws-trust.md)、
具体例は [チュートリアル §14](docs/tutorial.md#14-laws) にあります。

## 使われてきた場所

- **既存の Go 関数。** AppThrust から選んだ判断関数 10 件のうち 9 件を自動抽出し、
  生成 Go と元の Go の返り値が計 13,390 入力で一致しました。7 件は手書きの変換なしで
  CLI から比較でき、2 件はアプリケーション側に比較用のコードが必要でした。
  残る 1 件は外部メソッドが未対応でした。controller 全体の同値性を証明したわけではありません。
- **controller のモデル。** [状態遷移の例](examples/verified-lifecycle/lifecycle.gt)では、
  再起動・応答消失・許可撤回を検証します。[呼び出し削減の例](examples/verified-refinement/refinement.gt)では、
  同じスナップショットを読める場合だけ重複する読み取りを省き、SQL の前後の許可確認は残します。
- **Kubernetes controller。** AppThrust プラットフォームで本番利用されている
  controller を 2 つ移植しました。元の Go のテストを正しさの基準として残しています
  ([approval-controller](examples/approval-controller)、
  [attachment-repair-controller](examples/attachment-repair-controller))。
  node-drain controller には前述の 3 つの構成があり、全体を go4t で書いたものは、
  3 時間の連続稼働試験で 839/839 回の drain/recover サイクルを実行しました。
- **通常のプログラム。** CLI ツール、HTTP サービス、そしてコンパイラを見たことのない
  コーディングエージェント 4 本がドキュメントだけを頼りに書いたプログラムがあります
  ([docs/evaluation.md](docs/evaluation.md) に、つまずいた点と変更内容を記録しています)。
  上記はすべてプロジェクト自身の手によるもので、外部の利用者はまだいません。
- **go4t 自身。** `selfhost/` は go4t で書かれた 5.4k 行の go4t→Go コンパイラです。
  自分自身の出力を再現でき (`bash selfhost/bootstrap.sh`)、CI で検査しています。

法則では、これまで次の性質を固定してきました。

| 対象 | 固定した性質 |
| --- | --- |
| 操作の順序 | 「cordon してから evict する」 |
| 繰り返し実行 | 冪等性 |
| 期限 | `>=` / `>` の正確な境界 |
| ゾーンの選択 | 「満杯のゾーンは選ばない」 |
| pod の変換 | 「DaemonSet に所有される pod は `DaemonSet` に写す」 |
| リファクタリング | 変更前後で `decide(o) == decideV2(o)` |

## 言語の概要

- 代数的データ型、イミュータブルな更新ができるレコード、タプル、
  永続データ構造の `List`/`Map`/`Set`/`Array`。
- Hindley–Milner 型推論。スーパークラスと高カインドを扱える型クラス。
  `deriving Eq, Ord, Show, Debug, Functor, Foldable, Traversable`、JSON の `Encode`/`Decode`。
- 網羅性検査付きの `match`。ガード、タプル・リストのパターン、パターン束縛の `let`。
- 明示的な作用: `IO[A]`、`do` ブロック、`IoError` による型付きのエラー回復、
  キャンセル対応の fiber (`fork`/`await`/race/timeout)。IO 専用の `Ref`、`MutMap`、チャネル。
- `std`: 文字列、数値、コレクション、JSON、HTTP クライアント/サーバ、正規表現、
  遅延評価される値、`State`、ファイル・プロセス I/O。
- 双方向の Go 連携: `import "go:…"` が、任意の Go パッケージの関数、メソッド、
  フィールド、ジェネリクス、アップキャストをビルド時にバインドします。
  `--emit-go` は go4t の関数・レコード・直和型を通常の Go として公開します。
- Go 風の構文: `func`、`package`、`import`、波括弧、`|>` パイプライン。
- ツール: `check`、`build`、`run`、`test`、`eval`、`fmt`、LSP サーバ、VS Code 拡張。
  診断にはソースの該当範囲を表示します。

## 現状と go4t でないもの

- **1.0 ではありません。** 現在のリリースは
  [v0.2.0](https://github.com/reoring/go4t/releases/tag/v0.2.0) です。
  `@latest` は最新のタグを、`@v0.2.0` はそのバージョンを固定します。
  文法、標準ライブラリ、Go ABI は、上記の移植に使える程度に安定しており、
  [SPEC.md](SPEC.md) に記述しています。ただし、リリース間で変わる可能性があります。
  既知の制限は [SPEC §9](SPEC.md#9-known-limitations) にあります。
- **Go や結合試験の代替ではありません。** 法則が検査するのは純粋な判断です。
  API が最新の値を返したことや、操作の成功までは保証しません。
- **証明支援系ではありません。** 法則は一階のデータについての等式検査器で、
  使える証明戦術は固定されています。
- **エフェクトシステムの研究言語ではありません。** 作用の型は `IO` の 1 つです。
- **どこでも高速なわけではありません。** ホットループに永続 `Map` を入れる前に、
  上の「速度」を参照してください。

## ドキュメント

| ドキュメント | 内容 |
| --- | --- |
| [Go 開発者向けチュートリアル](docs/tutorial.md) | 18 の短い章。すべての go4t スニペットを CI で型検査。 |
| [言語仕様](SPEC.md) | 文法、型と作用の規則、deriving、公開する Go API、境界表。 |
| [法則](docs/laws.ja.md) | 法則で扱えること、扱えないこと、証明の書き方。 |
| [「証明済み」が依拠するもの](docs/laws-trust.md) | 法則検査器が信頼している部分と、それぞれの検査方法。 |
| [Go 連携](docs/go-interop.md) | 3 つの移行構成、境界の規則、`--emit-go`、`go:` import と依存。 |
| [CLI リファレンス](docs/cli.md) | 全コマンドと終了コード。 |
| [Go のまま判断を検証する](docs/cli.md#keep-production-code-in-go) | [Go 関数](examples/direct-go/policy/decision.go) に [別ファイルの法則](examples/direct-go/check.gt) を付ける。Git の版間比較には注釈不要。 |
| [観測した事実の有効期間を検査する](docs/cli.ja.md#観測した事実の有効期間) | 問い合わせ中に期限をまたぐと、[Go のどの判断](examples/freshness/before/gate.go)が古くなるか調べる。 |
| [例](examples/README.md) | 実行できるすべての例とコマンド。 |
| [検証記録](docs/evaluation.md) | 本番 controller の移植、法則の検証、Go/`rapid` の比較、連続稼働試験、移行の記録。 |
| [アーキテクチャの決定](docs/adr/README.md) | 各規則を採用した理由。 |
| [標準ライブラリ](docs/stdlib.md) | ソースの宣言一覧から生成。 |
| [エディタ設定](editors/README.md) | stdio LSP と VS Code クライアント。 |
| [エージェント向けスキル](skills/go4t-dev/SKILL.md) | go4t を書くコーディングエージェント向けの手順(英語)。決定を go4t で書く形、法則の書き方、`go4t check` のエラーの読み方。例は CI で型検査されます。 |
| [設計履歴](docs/history/DESIGN.md) | 実装スライスごとの契約。食い違うときは SPEC が優先。 |

## ライセンス

Apache License 2.0。[LICENSE](LICENSE) を参照。
+
+イラストは Renée French 作の [Go Gopher](https://go.dev/blog/gopher)（[CC BY 4.0](https://creativecommons.org/licenses/by/4.0/)）をもとに描きました。
