# CLI リファレンス

[English](cli.md)

| コマンド | 目的 |
| --- | --- |
| `go4t check [--full-types] FILE.gt\|DIR...` | 読み込み・型検査・法則と証明の検証。warning では失敗しない。foreign ABI はここでは検査しない。 |
| `go4t synth FILE.gt [--plan auto] [-o FILE.gt]` | [有限型の法則から関数と証明を生成](#法則から実装を生成する)し、検査。 |
| `go4t synth FILE.gt [--plan auto] --against DIR --func NAME [--domain FILE.json] --emit-go NEW_DIR` | [元の Go 型で候補を生成](#既存の-go-型を使って合成する)し、比較に合格した場合だけ出力。 |
| `go4t controller FILE.gt -o DIR` | [OwnedConfigMap または WebApplication の Reconciler](../controller/example) を生成。 |
| `go4t analyze ./...` | Go の各関数を抽出できるか調査。証明ではない。 |
| `go4t check ./...` | `//go4t:verify` の付いた Go 関数を抽出し、各パッケージの法則を検査。[例](../examples/direct-go/check.gt) |
| `go4t verify --base REV [--head REV]` | 変更した Go 関数を版間で比較。`--head` 省略時は作業ツリー。 |
| `go4t explore ./...` | `initial` と `step` を持つモデルを再帰的に探索。 |
| `go4t extract DIR --func NAME [-o FILE.gt]` | 対応する純粋 Go 関数を型検査済みのライブラリに変換。既存ファイルは上書きしない。 |
| `go4t verify --against DIR FILE.gt\|DIR` | 元の Go と生成 Go の返り値を比較。既定は有限領域、`--engine smt` は Z3 で Bool と int64 を検証。 |
| `go4t explore FILE.gt\|DIR --invariant NAME` | `initial` から `step` を幅優先で探索し、違反に至る最短のイベント列を表示。 |
| `go4t freshness POLICY.gt [--go DIR --func NAME]` | 観測から使用までに別の呼び出しを挟んでも、判断の根拠が成立するかを検査。 |
| `go4t build [--full-types] [-o FILE] FILE.gt\|DIR...` | 実行ファイルをビルドし、生成した Go ソースを入力の隣に残す。 |
| `go4t build [--full-types] --emit-go DIR [--package NAME] FILE.gt\|DIR...` | Go ソースのみ出力。パッケージ名の既定値は `main`。別名を指定すると型付き export を生成(§8.7)。 |
| `go4t run [--full-types] FILE.gt\|DIR... [-- args...]` | ビルドして実行。stdin を継承、終了コードを保持。 |
| `go4t test FILE.gt\|DIR...` | `Bool` または `IO[Bool]` を返す引数なしの `testName` 関数を実行。 |
| `go4t eval 'EXPR' [FILE.gt\|DIR...]` | 純粋値または IO 結果を評価。import は最初のファイルから。 |
| `go4t bind IMPORT [FILE.gt\|DIR...] [-o FILE.gt\|DIR] [--prefix STR] [--shim DIR]` | 確認用または従来の連携用に宣言と任意の Go shim を生成。 |
| `go4t fmt [-w\|-d\|-l] FILE...\|DIR` | 正規整形。`-l` は差分があれば 1 で終了。 |
| `go4t init <module-path>` / `go4t get <path>@<version>` | プロジェクトと依存の管理。 |
| `go4t lsp` | stdio 言語サーバ(診断、hover、定義、シンボル)。 |

`verify` と `explore` は法則を検査しない。信頼できる純粋なコードだけに使う。
終了コードが 0 なのは `EXHAUSTIVE`（宣言した領域を網羅）か `PROVED`（対応する意味論で差なし）のみ。
実行上限・未対応・反例・単一経路の再生は区別する。[範囲と再現手順](cli.md#checking-a-refactoring)。

`check` は法則を検証します。`freshness` も同じ証明器で安定性を検査します。
`build`、`run`、`test`、`eval` は法則と証明を
生成コードに含めませんが、構文・型検査は行います。

`go4t build` はカレントディレクトリに実行ファイルを作ります。
名前は最初の入力ディレクトリ名、または最初の入力ファイル名から `.gt` を除いたものです。
`-o FILE` で出力先を指定できます。既存のディレクトリは指定できません。
生成した Go ソースは、ディレクトリ入力なら `DIR/_gen`、
ファイル入力なら `FILE_gen` に残ります。
`--emit-go DIR` はソースのみを出力し、`-o` とは併用できません。
`--package NAME` は `--emit-go` を指定したときだけ使えます。
`check` と `main` 以外のパッケージ名で生成するライブラリでは、`main` は省略できます。
定義する場合は `func main() IO[Unit]` とし、ライブラリでは `Main() rt.IO` として公開されます。
`run`、実行ファイルのビルド、パッケージ名を `main` にした `--emit-go` では `main` が必要です。
たとえば、`main` のないライブラリを `run` で実行すると次のエラーになります:
`run: an executable needs func main() IO[Unit]; use build --emit-go DIR --package NAME for a library without main`。

ビルドには PATH 上の Go が必要です。
`go4t` を提供する Go module があれば、それを使います。
なければ、一時 module にコンパイラ内蔵のランタイムを配置します。
ユーザーの `go.mod` は変更しません。
Go のビルド診断は stderr に出力し、失敗時は非ゼロで終了します。

`go4t get <path>@<version>` は `go get` を実行し、選択されたバージョンを
`go4t.mod` に記録します。binding は生成しません。`import "go:<path>"` を使うと、
プログラムの読み込み時に必要な Go パッケージの binding が生成されます。

終了コード:通常の IO エラーは 1、捕捉されない action panic は 2。プログラム内での回復は
`io.tryIO(action) : IO[Result[io.IoError, A]]`。

## 法則から実装を生成する

次の内容を `gate.gt` に保存し、`go4t synth gate.gt -o generated/gate.gt` を実行します。
出力は通常の go4t なので、`go4t check generated/gate.gt` で再検証できます。

```text
package gate
synth func allow(ready Bool, approved Bool) Bool
law notReady(a Bool) { allow(false, a) == false }
law notApproved(r Bool) { allow(r, false) == false }
law proceed() { allow(true, true) == true }
```

`proceed` を消すと、`true, true` の結果を決められず `UNDERSPECIFIED` になります。
法則同士の矛盾は `CONFLICT`、対象外は `UNSUPPORTED`、探索上限や証明の失敗は `UNKNOWN` です。
成功時だけ出力を置き換えます。失敗時は古い出力を使わず、処理を止めてください。
`Bool` と引数なしの列挙型に加え、それらをフィールドに持つ[平坦なレコード1個](cli.md#synthesize-a-decision)も入力にできます。
法則にはレコード全体を渡し、`requires !o.suspended` のように直接フィールドを指定します。
生成した Go の引数もレコードのままです。

### 判定を自動分割し、独立した法則を検査する

このチェックアウトからビルドした CLI で[アクセス判定の例](../cmd/go4t/testdata/access/policy.gt)を試します。

```sh
work=$(mktemp -d)
go4t synth cmd/go4t/testdata/access/policy.gt --plan auto -o "$work/access.gt" &&
go4t check "$work/access.gt"
```

`rules` だけで答えを決め、`invariant` は決定後の関数に対して検査します。
`publish` 行を消すと仕様不足になり、`canPublish` は穴を埋めません。
同じ行の結果だけを `Wait` にすると、仕様は完全でも `canPublish` に対する反例が出ます。
どちらも以前の出力を上書きしません。生成物は通常の `law` と証明です。手書きの証明は変更しません。

`--plan auto` と `invariant` はそれぞれ単独でも使えます。引数は Bool フィールドを持つ空でない平坦なレコードです。
この例では全 128 通りを解き、結果に影響しない `retry` と `logged` を関数の型には残したまま判定から除きます。
内部で Bool の判定を共通化することがありますが、分割は保証しません。入力・法則・証明の上限は変わりません。
`--plan auto` と手動の `stage`・`from` は併用できません。

通常の合成では標準エラーの `plan` と `obligations`、`--against` では JSON の `stages[].plan` と
`obligations` を確認します。`obligations` の反例は独立した法則への違反、`raw` の反例は元の Go との不一致です。
証明が終わらなかっただけでは反例とは言えません。

## 既存の Go 型を使って合成する

元の関数と同じパッケージ、引数型、戻り値型の候補を生成し、元の Go 関数と実行結果を比較します。
非公開フィールドも利用できます。信頼できるコードだけで実行してください。
対象パッケージの初期化処理も実行され得ます。

```sh
fixture=cmd/go4t/testdata/retirement
out=$(mktemp -d)
./go4t synth "$fixture/retirement.gt" --against "$fixture" --func decide \
  --domain "$fixture/domain.json" --emit-go "$out/review"
./go4t check "$out/review/stage0.gt"
./go4t check "$out/review/stage1.gt"
```

[入力例](../cmd/go4t/testdata/retirement/retirement.gt) の `rules` は法則をまとめ、
`when` は配下の各法則に前提を追加します。先に書いた規則が優先されるわけではありません。
`fact` は Go の値から事実を取り出し、`from` は前段の判定をつなぎ、`yield` は元の型で結果を返します。

出力先は新しいディレクトリに限ります。`candidate.go`、検査済みの `stage0.gt` と
`stage1.gt`、比較結果の `evidence.json` が入ります。例では各段の全4通り・512通りと、
元の Go に渡す1,152通りを別々に検査します。`EXHAUSTIVE` は指定した範囲での一致です。
法則が証明できても元の戻り値と異なれば `COUNTEREXAMPLE` を報告し、出力しません。
[不一致を試す](law-first.ja.md#法則の間違いを見つける) · [対応する式・入力範囲・制限](cli.md#keep-the-original-go-signature)

## Kubernetes Controller を生成する

```sh
cd controller
go generate ./example ./finalizer
go test ./...
```

OwnedConfigMap では、利用者は型・フィールド・データキーの対応と、
`Maintain` または `Pause` を返す法則を書きます。生成した `Reconciler` を既存の
Manager に登録します。`Pause` は子を削除せず、送信済みの処理を取り消しません。
[権限・登録・証明の範囲](cli.md#generate-a-controller) も参照してください。

[WebApplication の例](../controller/example/policies/web/policy.gt) では、4本の法則で
休止、Database 待ち、Secret 待ち、維持を選びます。両方が未準備のときの優先順位は法則で指定します。
すべての入力に答えがあっても、依存先を無視したり、準備完了後も永久に休止したりする指定は拒否します。

生成された一つの Reconciler が ConfigMap・Deployment・Service と `Ready` を管理します。
変更は1回につき最大1件です。`Ready` を読むときは `observedGeneration` を照合してください。
親の削除時には依存先を待たず、子の削除を Kubernetes の GC に任せます。
[外部処理の Finalizer](../controller/finalizer) は明示して使う別の仕組みです。
Secret はメタデータだけを観測しますが、RBAC 上の読み取り権限や Pod の名前参照による
差し替えリスクは残ります。[構成と保証の境界](adr/0039-controller-composition.md) を参照してください。

## 観測した事実の有効期間

```sh
cd examples/freshness
go4t freshness deadline.gt
go4t freshness deadline.gt --go before --func Reconcile > old.json
go4t freshness deadline.gt --go before --func Reconcile --replay old.json
go4t freshness deadline.gt --go after --func Reconcile --against before
```

[この例](../examples/freshness/deadline.gt)では期限は固定で、起動要求を確認する間に時計が進みます。
「すでに期限を過ぎた」ならその後も成立しますが、「まだ期限前」は1ns後に覆り得ます。
2、3行目の `freshness` はその反例を検出して終了コード1を返します。
最後のコマンドは、確認後に時計を読む版と変更前の `before` を同じ条件で比較します。

`--go` なしでは `//go4t:stable` で宣言した法則を、指定時は Go の関数内で
観測・干渉・使用の順序から導いた法則を検査します。対応付けは利用者の仮定です。
`--replay` は反例の2状態で法則を再評価するだけで、Go の実行経路や受信時の安全性は
証明しません。[指定方法と保証範囲](cli.md#observation-freshness)。

## ドキュメントのテスト

`go test ./docs ./std` が SPEC、tutorial、stdlib、`docs/laws.md`、英語 README、
`skills/go4t-dev/SKILL.md` のすべての `go4t` fence を取り出し、`go4t check` と同じローダと型検査器にかけます。
`go4t error` fence は拒否されなければなりません。

`selfhost/` は別管理の進行中セルフホストコンパイラで、リリース対象ではありません。
