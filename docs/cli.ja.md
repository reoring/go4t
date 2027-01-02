# CLI リファレンス

[English](cli.md)

| コマンド | 目的 |
| --- | --- |
| `go4t check [--full-types] [--trace-rewrites[=LAW]] FILE.gt\|DIR...` | 読み込み・型検査・法則と証明の検証。warning では失敗しない。foreign ABI はここでは検査しない。 |
| `go4t synth FILE.gt [--plan auto] [-o FILE.gt]` | [有限型の法則から関数と証明を生成](#法則から実装を生成する)し、検査。 |
| `go4t synth FILE.gt --interactive [--answer State,Event=Next]... [--json] [-o NEW_DIR]` | [質問に答えて履歴の要求を補う](#質問に答えて履歴の要求を補う)。 |
| `go4t synth --incremental [--json] [-o NEW_DIR] FILE.gt...` | [履歴要求を変更しながら再合成する](#履歴要求を変更しながら再合成する)。 |
| `go4t synth FILE.gt --bundle NEW_DIR [--depth N]` | [整数関数を合成し、証明とともに保存する](#整数関数を合成して再検査する)。 |
| `go4t synth FILE.gt --check-bundle DIR` | 元の要求から保存済みの実装を再探索せずに検査する。 |
| `go4t synth FILE.gt [--plan auto] --against DIR --func NAME [--domain FILE.json] --emit-go NEW_DIR` | [元の Go 型で候補を生成](#既存の-go-型を使って合成する)し、比較に合格した場合だけ出力。 |
| `go4t controller FILE.gt -o DIR` | [OwnedConfigMap または WebApplication の Reconciler](../controller/example) を生成。 |
| `go4t controller FILE.gt --machine-binding BINDING.json -o NEW_DIR` | [履歴から Operator と CRD を生成する](#履歴から-operator-と-crd-を生成する)。 |
| `go4t diff --before OLD.gt --after NEW.gt [--json]` | [状態機械の意味差分を調べる](#状態機械の意味差分を調べる)。最短の相違履歴も表示。 |
| `go4t diff --before OLD.gt --after NEW.gt --before-binding OLD.json --after-binding NEW.json` | [API と保存済み履歴の互換性を調べる](#api-と保存済み履歴の互換性を調べる)。 |
| `go4t observe DIR [--timeout DURATION]` | [既存のテストから削除条件を検査する](#既存-go-テストの観測と増幅)（実験機能）。 |
| `go4t amplify DIR --plan FILE [--timeout DURATION]` | [既存テストの入力を変えて追加検査する](#既存-go-テストの観測と増幅)（実験機能）。 |
| `go4t analyze ./...` | Go の各関数を抽出できるか調査。証明ではない。 |
| `go4t check ./...` | `//go4t:verify` の付いた Go 関数を抽出し、各パッケージの法則を検査。[例](../examples/direct-go/check.gt) |
| `go4t verify --base REV [--head REV]` | 変更した Go 関数を版間で比較。`--head` 省略時は作業ツリー。 |
| `go4t explore ./...` | `initial` と `step` を持つモデルを再帰的に探索。 |
| `go4t extract DIR --func NAME [-o FILE.gt]` | 対応する純粋 Go 関数を型検査済みのライブラリに変換。既存ファイルは上書きしない。 |
| `go4t verify --against DIR FILE.gt\|DIR` | 元の Go と生成 Go の返り値を比較。既定は有限領域、`--engine smt` は Z3 で Bool と int64 を検証。 |
| `go4t explore FILE.gt\|DIR --invariant NAME` | `initial` から `step` を幅優先で探索し、違反に至る最短のイベント列を表示。 |
| `go4t linearize MODEL --history FILE` | [並行履歴を検査する](#並行履歴を検査する)。 |
| `go4t shrink MODEL --witness FILE` | [同じ違反を維持して反例を縮小する](#反例を縮小する)。 |
| `go4t mutate FILE.gt --plan FILE` | [意図的な変更を要求が検出できるか調べる](#要求の検出力を調べる)。 |
| `go4t abstract MODEL --preserve-progress NAME` | [保存する情報を指定して商モデルを作る](#保存する情報を指定して商モデルを作る)。 |
| `go4t explore FILE.gt\|DIR --progress NAME` | [処理がいつか完了するか](#処理がいつか完了するかを調べる)を検査し、無限に繰り返せる反例を再生。 |
| `go4t explore FILE.gt\|DIR --conformance NAME --emit-traces NEW_DIR` | [モデルと Go 実装を比較](#モデルと-go-実装を比較する)するためのトレースを生成。 |
| `go4t prove FILE.gt\|DIR [--composition NAME] [--invariant NAME] [--strengthen auto] [--emit-proof NEW_DIR]` | [帰納法で安全性を証明](#帰納法で安全性を証明する)し、通常の `check` で再検査できる法則を出力。 |
| `go4t prove MODEL --engine cegar` | [詳細状態を列挙せずに安全性の証明を探す](#詳細状態を列挙せずに安全性の証明を探す)。 |
| `go4t discover MODEL` | 安全条件を指定せずに[状態遷移から法則を発見する](#状態遷移から法則を発見する)。 |
| `go4t freshness POLICY.gt [--go DIR --func NAME]` | 観測から使用までに別の呼び出しを挟んでも、判断の根拠が成立するかを検査。 |
| `go4t build [--full-types] [-o FILE] FILE.gt\|DIR...` | 実行ファイルをビルドし、生成した Go ソースを入力の隣に残す。 |
| `go4t build [--full-types] --emit-go DIR [--package NAME] FILE.gt\|DIR...` | Go ソースのみ出力。パッケージ名の既定値は `main`。別名を指定すると型付き export を生成(§8.7)。 |
| `go4t run [--full-types] FILE.gt\|DIR... [-- args...]` | ビルドして実行。stdin を継承、終了コードを保持。 |
| `go4t test FILE.gt\|DIR...` | `Bool` または `IO[Bool]` を返す引数なしの `testName` 関数を実行。 |
| `go4t test MODEL --property NAME` | [入力の生成と反例の再生](#入力の生成と反例の再生)。 |
| `go4t test MODEL --campaign NAME` | [複数の反例を集める](#複数の反例を集める)。 |
| `go4t explore MODEL --history NAME` | [履歴を検査する](#履歴を検査する)。同じ状態で要求の判定が異なる履歴を調べる。 |
| `go4t simulate MODEL --scenario NAME` | [仮想時刻で実行して再生](#仮想時刻で実行して再生)。 |
| `go4t explore MODEL --reach NAME` | [条件が実際に成立するか確認](#条件が実際に成立するか確認)。 |
| `go4t eval 'EXPR' [FILE.gt\|DIR...]` | 純粋値または IO 結果を評価。import は最初のファイルから。 |
| `go4t bind IMPORT [FILE.gt\|DIR...] [-o FILE.gt\|DIR] [--prefix STR] [--shim DIR]` | 確認用または従来の連携用に宣言と任意の Go shim を生成。 |
| `go4t fmt [-w\|-d\|-l] FILE...\|DIR` | 正規整形。`-l` は差分があれば 1 で終了。 |
| `go4t init <module-path>` / `go4t get <path>@<version>` | プロジェクトと依存の管理。 |
| `go4t lsp` | stdio 言語サーバ(診断、hover、定義、シンボル)。 |

`go4t check --trace-rewrites=compileContext stack.gt` は `compileContext` の各 `rewrite` の直後に、
残ったゴールの両辺を標準エラー出力に表示します。`[LHS]` は左辺、`[RHS]` は右辺、`[both]` は
両辺が変わった印です。`[unchanged]` のときは、実引数を代入して探した式も `pattern` に表示します。
`--trace-rewrites` だけなら全法則の明示的な書き換えが対象です。表示を絞っても全法則を検査し、
途中で証明が失敗しても、それまでの書き換えを確認できます。

`verify` と `explore` は法則を検査しない。信頼できる純粋なコードだけに使う。
終了コードが 0 なのは `EXHAUSTIVE`（宣言した領域を網羅）か `PROVED`（対応する意味論で差なし）のみ。
[検証契約](#検証契約)を付けると、さらに `contract.gate` が `READY` の場合に限ります。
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

## 既存 Go テストの観測と増幅

どちらもローカルの Go パッケージを一つ指定します。パッケージの初期化処理、
テスト、計画内の Go コードを実行します。**信頼できる、何度実行してもよい
テスト専用の環境**で使ってください。一時的なオーバーレイはサンドボックスでは
ありません。実環境の接続先や資格情報は渡さないでください。実行時は `GOFLAGS`
を空にして `-mod=readonly` を指定し、モジュールの取得を無効にします。
例では `controller/go.mod` に合う Go と取得済みの依存が必要です。

```sh
cd controller
go mod download
go4t observe ./testdata/observe
go4t amplify ./testdata/observe --plan testdata/observe/changes.amp
```

`observe` に注釈や対応表は不要です。パッケージ内テストの
`fake.NewClientBuilder()…Build()` と、削除の UID・resourceVersion を検査する
箇所を探します。二つの前提条件を一つずつ外して同じ検査が失敗した場合に、
同じ呼び出し箇所・同じ型の別の削除にもその条件が必要と仮定して調べます。
根拠となったテストしか実行できなければ、ほかのテストへの適用は未判定です。
対象はトップレベルのテストで、二つのポインタの nil 検査と参照先の `!=` 比較を
`||` で結び、失敗時に `t.Fatal` または `t.Fatalf` を一度呼ぶ形式です。
名前付きの型へのポインタと、削除オプションなし、または `client.Preconditions`
の値一つに対応します。根拠を探す実行は最大 32 回。`limited`、`unknown`、
`skipped`、`excluded` も確認してください。一致は全削除を検査した意味ではありません。
照合対象は `Delete` に渡されたオブジェクトです。実サーバーの最新状態や
所有権は証明しません。例外が正当な場合もあるため、検出結果は確認してください。

`amplify` は[計画](../controller/testdata/observe/changes.amp)で[元のテスト](../controller/testdata/observe/cleanup_test.go)
と変更点を指定します。`source` はテスト名、`cut` は差し替える代入、
`invoke` は再実行する操作、`client` は利用するクライアント、`track` は
初期化関数・インターセプター変数・対象のポインタ型、`watch` は対象と
保護する別オブジェクトです。各 `case` で準備をやり直し、入力を変えて操作を
再実行します。`preserve` は同じ UID のまま削除なし、`withdraw` は削除 1 回と
対象の消失を要求します。同期クライアントと毎回同じ初期状態を使い、`ctx` と
二つのオブジェクトのポインタを用意します。一意な代入の前後で同じ操作文を
使い、インターセプターは `:=` で宣言します。削除時は最新の UID と
resourceVersion を `client.Preconditions` の値一つで渡します。
通常のテストは別に実行してください。

JSON の `TESTED`（終了 0）は実行した検査の一致だけを示します。
`VIOLATION`、`TEST_FAILED`、`UNKNOWN` は終了 1。入力エラー、ビルド失敗、
時間切れは反例に数えません。全体の `--timeout` は既定 `2m`、テスト出力は
1 回 8 MiB までです。[ADR 0073](adr/0073-test-observation.md) も参照してください。

## 実装が未確定の仕様を編集する

`go4t fmt` と言語サーバーは [整数関数の合成入力](../SPEC.md#editing-scalar-synthesis-requests)を扱えます。
例えば次のファイルを `choice.gt` として保存し、`go4t fmt -w choice.gt` で整形できます。

```text
package choice

synth any func pick(left Int, right Int) Int

spec pick(a Int, b Int) Int {
  result == a || result == b
  a == b => result == a
}
```

言語サーバーは合成入力をファイルごとに型検査します。まだ実装がなくても、`result` の型の誤りや、
ガードでの誤用を元の位置に表示します。解の存在や一意性は判定しません。
通常の `check DIR` は未解決の入力を無視しないため、実行するライブラリとはディレクトリを分けてください。

## 整数関数を合成して再検査する

`PATH` に Z3（検証版 4.13.4）を用意し、次の例を `maximum.gt` として保存します。

```text
package extrema

synth func maximum(a Int, b Int) Int

law commutative(a Int, b Int) { maximum(a, b) == maximum(b, a) }
law upperBound(a Int, b Int) { maximum(a, b) >= a }
law selective(a Int, b Int) { (maximum(a, b) == a) || (maximum(a, b) == b) }
```

```sh
go4t synth maximum.gt --bundle out/max &&
go4t synth maximum.gt --check-bundle out/max &&
go4t check out/max/source &&
go4t build --emit-go gen/extrema --package extrema out/max/source
```

`--bundle` は新規ディレクトリにだけ出力します。成功時は標準エラーに `SYNTHESIZED` を表示し、標準出力には何も書きません。
失敗時は後続処理を止めてください。生成時の `--depth` は分岐の深さ（0〜3、既定 3）です。
最大値を深さ 0 で探索しても解は得られませんが、これは `BOUNDED` であり矛盾ではありません。
どちらのモードも `-o`、`--plan`、`--against` とその付随オプションとは併用できません。

| ファイル | 内容 |
|---|---|
| `source/maximum.gt` | 通常の関数・法則・証明。`check` と `build` には `source/` だけを渡す |
| `maximum.ir.json` | 選んだ本体と全入力での一致を検査した Expression IR v2 |
| `derived.spec.gt` | 交換法則から推論したもう一方の上界を含む同値な定義。単独で同値な仕様にできない場合は省略。独立要件の代用にはならない |
| `evidence.smt2` | 番号付きの反例条件。再検査では再構築した問いと照合するだけで、このファイルの指示を実行しない |
| `report.json` | `profile: scalar`、版 2。入力・成果物のハッシュ、選択方針、上限、元の条件、検査の内訳、生成ツール |

別の環境にはディレクトリ全体と元の入力ファイルをコピーします。`--check-bundle` は `--depth` を受け付けず、
保存先を書き換えません。成功時は標準出力に `RECHECKED` の JSON を返し、再検査ツールと元のレポートのハッシュも記録します。
この JSON を保存するなら出力先の外に置きます。空白だけでも異なる入力、ファイルの過不足、検査の欠落、未対応の版、証明の失敗は拒否します。
旧実験版は版番号だけを書き換えず、元の入力から新しく生成してください。

`check source/` だけでは、法則そのものを消した変更を発見できません。再検査は元の要求にも戻ります。
ただし、`synth any func` の別の正解に一式を差し替え、証明も作り直した場合、元の要求だけでは以前の選択かを判断できません。
同一性が必要なら、採用した本体と IR のハッシュを別の信頼できる場所に保存してください。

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

`--plan auto` と `invariant` はそれぞれ単独でも使えます。
入力はすべてのフィールドが Bool の空でない平坦なレコード一つ、結果は Bool または引数なしの列挙型です。
[アクセス判定の例で反例を出す](law-first.ja.md#答えを決めずに要件を検査する)

- `--plan auto` は、分割しない判定と、途中で一つの Bool を渡す二段の判定を比較します。
  分割しない場合もあります。手動の `stage`・`from` とは併用できません。`fact`・`yield` は使えます。
- `invariant` は合成入力で[法則](laws.ja.md#法則とは)と同じ書式を使います。
  結果の等式、Bool を返す呼び出しかその否定、列挙型の結果を網羅して Bool を返す `match` を書けます。
  前提は Bool フィールドかその否定を `&&` でつなぎます。その連言に関数で名前を付けることもできます。
  `check` は各要件が通常の `law` になった**出力側**に実行します。

[アクセス判定の例](../cmd/go4t/testdata/access/policy.gt)に、選んだ操作が許されることと、条件を変えた三つの判断を追加できます。

```text
func permitted(o Seen, a Action) Bool {
  match a {
    Withdraw => o.revoked || o.fault || o.replaced
    Publish => o.ready && !o.revoked && !o.fault && !o.replaced
    Preserve => o.connected && !o.ready
    Wait => !o.connected && !o.ready
  }
}
func healthy(o Seen) Bool { !o.revoked && !o.fault && !o.replaced }
invariant allowed(o Seen) { permitted(o, decide(o)) }
invariant recovery(o Seen) requires healthy(o) {
  (decide(o{ready: false, connected: true}),
   decide(o{ready: false, connected: false}),
   decide(o{ready: true})) == (Preserve, Wait, Publish)
}
```

前者が検査するのは実際に選ぶ操作です。後者の各呼び出しは同じ `o` を元にし、直前の変更を引き継ぎません。
条件ごとの判断を保証するもので、いつか復旧することまでは保証しません。

通常の `synth` は `-o` を省くと標準出力にソースを出し、JSON の要約は診断とともに標準エラーに出します。
`--against` では標準出力の JSON を読みます。成功時は同じ内容が `evidence.json` に保存されます。
この場合、下表の `plan` は `stages[].plan` に読み替えてください。

| 項目 | 読み方 |
| --- | --- |
| `plan.shape`、`plan.cut`、`plan.rest` | `flat` は分割なし、`cut` は分割あり。分割時は前段・後段の入力フィールドも示す。 |
| `plan.unused` | 判定に不要なフィールド。関数の型と比較範囲には残る。 |
| `plan.table_sizes`、`plan.validated` | 内部の判定表の大きさと、元の入力で検査した件数。表の行数の合計は検査件数ではない。 |
| `obligations[]` | 要件名、証明の由来、前提を満たす入力数（`premises`）、診断で調べた代表例の数（`examined`）、判定結果。反例には `input`・`expected`・`actual` が付く。 |

分割**前**の上限は入力 16,384 通り、前提で絞る前の定義用の法則への割り当てが延べ 65,536 件です。
`invariant` は前提で絞った**後**、射影の**前**に別枠で延べ 65,536 件までです。
12 フィールド中 1 個を固定すると判断結果が定数になっても、予算は 2,048 件を使います。
`--limit` は元の Go との比較件数に対する指定です。
`obligations` の反例は要件違反、`raw` の反例は Go 関数間の不一致です。証明が終わらなかっただけでは反例とは言えません。
[有限型合成の仕様](../SPEC.md#finite-synthesis-inputs)

## 履歴から Operator と CRD を生成する

互換性のある `go4t` と `go4t/controller` に依存する、信頼できる Go モジュールで実行します。
生成時にモデルをコンパイル・実行し、出力パッケージも実行検査します。一時ディレクトリは
サンドボックスではありません。このリポジトリでは次の例を試せます。

```sh
cd controller
go run github.com/reoring/go4t/cmd/go4t controller example/policies/publication/requirements.gt --machine-binding example/policies/publication/binding.json -o out/document
go run github.com/reoring/go4t/cmd/go4t controller example/policies/configmap/requirements.gt --machine-binding example/policies/configmap/binding.json -o out/settings
go run github.com/reoring/go4t/cmd/go4t check out/document/source
go run github.com/reoring/go4t/cmd/go4t check out/settings/source
```

[要求](../controller/example/policies/publication/requirements.gt)には `State`、`Event`、
`initial`、`goal`、`safe`、`receipt`、`retain` を書き、`step` やディレクティブは書きません。
[履歴検査](adr/0068-history-machine-synthesis.md)で完全な遷移表が一つに決まる場合だけ生成します。
[対応表](../controller/example/policies/configmap/binding.json)は `kind`、`plural`、
全イベントに重複のない英大文字 1 文字を割り当てる `events` を指定します。
`kind` は英大文字で始まる英数字 1〜59 文字です。API が末尾に `List` を付けるためです。
`plural` は英小文字で始まる英小文字と数字 1〜63 文字です。出力にはモジュール内で
Go から import できるパスを使い、空白や `vendor` ディレクトリを含めないでください。

出力先の `operator` を import し、`(&operator.Reconciler{Client: mgr.GetClient()}).SetupWithManager(mgr)`
で登録します。`operator.Object()` は名前空間付きの `machines.go4t.dev/v1` オブジェクトを作ります。
`operator.Project(events)` は現在の UID の `spec.events`（追記専用、空文字から 64 文字）を先頭から再生します。
`crd.yaml` の設置、Manager、親の get/list/watch 権限、書き手の一意性は利用側の責任です。

既定では `status.phase` だけを更新します（status の update 権限が必要）。
`"configMap":{"when":"Enabled","key":"message"}` を付けると、親は読み取り専用になり、
必須文字列 `spec.value` を同名で自分の所有する ConfigMap の指定キーに反映します。
core 型を登録し、ConfigMap の get/list/watch/create/patch 権限を与えます。
停止しても子は削除せず、送信済みの子への書き込みは原子的に取り消せません。

再検証は元の 2 入力から同じモジュール内の別の新規ディレクトリへ生成し、`binding.json`、
初期状態を含む `machine.ir.json`、`source/`、`crd.yaml`、`operator/` を比較します。
`report.json` は入力と出力のハッシュ、探索、到達した状態と履歴、行の証明、Go 実行比較を記録します。
API 操作の保証ではなく、スカラー用 `--check-bundle` の対象にもなりません。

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

## 帰納法で安全性を証明する

`prove` は、指定したモデルでイベントを何回実行しても安全条件が守られることを、
初期状態・全イベントでの保存・安全条件への含意の三つの法則で検査します。
`explore` も到達グラフをすべて調べ終えれば任意の長さの実行を扱えます。
帰納法の利点は、直接証明できる場合にグラフを列挙しなくてよいことです。

```sh
model=cmd/go4t/testdata/induction/delivery.gt
out=$(mktemp -d)
go4t prove "$model" --strengthen auto --emit-proof "$out/proof"
go4t check "$out/proof"
go4t test "$model"
```

[遅延書き込みの例](../cmd/go4t/testdata/induction/delivery.gt)では、
「閉鎖中で書き込みが保留されているなら、その要求は無効化済み」という補助条件が必要です。
`--strengthen auto` は二つまたは三つの Bool フィールドの含意を候補にします。
`--candidate NAME` で自作の `State → Bool` 関数を複数指定することもできます。
補助条件を仮定するのではなく、補助条件自体が守られることも検査します。

補助条件なしの `go4t prove "$model"` は `UNKNOWN`、理由は `NOT_INDUCTIVE` です。
`induction` は閉鎖中に有効な要求が残っていた場合の一歩で、実際に到達した反例ではありません。
別の `reachability` で到達範囲を確認できます。一時コピーの `invalidated: s.pending` を
`invalidated: false` に変えると、初期状態から `Send → Fence → Arrive` で破れます。
最上位の `events` は再現できた反例だけです。初期状態から危険なら `[]` です。

対象は、平坦な Bool レコード `State`、引数のない列挙型 `Event`、公開関数 `initial`、
`step` と `safe`（変更は `--invariant NAME`）を持つ、import のない単一パッケージです。
入力はファイルまたはディレクトリ、証明の出力先は入力ディレクトリ外の新しい場所を指定します。
`PROVED` のときだけ終了コード 0 です。候補は最大 256 件。診断の既定値は
`--pairs 1000000`、`--states 100000`、`--timeout 30s`（コンパイルを除く）です。
打ち切りや判定不能は成功になりません。再開の保証や任意個の参加者の証明は対象外です。
[設計と検査範囲](adr/0047-inductive-invariant-verification.md) · [ロードマップ](roadmap-v0.7.0.ja.md)

### 一つのモデルで複数の保証を組み合わせる

```sh
models=cmd/go4t/testdata/composition
out=$(mktemp -d)
go4t prove "$models/grant.gt" --composition Lifecycle --emit-proof "$out/grant"
go4t check "$out/grant"
go4t test "$models/grant.gt"
go4t prove "$models/delivery.gt" --composition Delivery --strengthen auto
```

[再許可の例](../cmd/go4t/testdata/composition/grant.gt)では、回収完了には証拠があると
`Source` が保証します。`Grant` が `//go4t:assume sourceSafe` でこの保証を使うには、
`Source` 側の初期状態と全イベントでの保存を証明する必要があります。
`//go4t:effect safeStep` が求めるのは再許可を実行する瞬間の証拠です。再許可後に
証拠が消えても、それだけで違反にはなりません。一時コピーで `s.cachedDone && s.done`
を `s.cachedDone` に替えると、`ConfirmCleanup Recheck Observe LoseEvidence Regrant`
の順に、古い観測による再許可を再現できます。違反した条件は `composition.trace.failed`
で確認できます。遷移だけの違反は、状態だけを調べる `explore` では再現できない場合があります。

[宣言例](adr/0048-compositional-verification.md#user-contract)のように、各フィールドと
イベントの担当を一つに決めます。他の担当のフィールドはどの状態からも変更できません。
`--strengthen auto` は所有フィールドと `//go4t:reads` で指定した参照先から候補を生成し、
`--candidate` は共通の候補を指定します。どちらも検査するイベントは減らしません。
`--composition` がなければ通常の帰納証明です。常に拒否する実装と区別するため、
成功経路は `go4t test` で別に確認してください。

### 状態遷移から法則を発見する

[要求の件数を数える例](../examples/discovery/requests.gt) には `initial` と `step`
しかありません。`safe` や等式の指定、外部ソルバーは不要です。

```sh
model=examples/discovery/requests.gt
out=$(mktemp -d)
go4t discover "$model" --family conservation --emit-proof "$out/proof" --emit-discovery "$out/search" > "$out/report.json"
go4t check "$out/proof"
go4t discover "$model" --check "$out/proof"
go4t discover "$model" --baseline "$out/proof"
```

`findings[].formula` に `issued == pending + completed + cancelled` と表示されます。
`Int` は64ビットで折り返すため、等式が成立しても非負性やオーバーフローしないことは
保証しません。通常の `check` は証明を、`discover --check` はさらに元のソース、
ツール、許可条件、命題との一致を探索なしで検査します。出力先には別々の新規
ディレクトリを指定します。探索記録は証拠ではなく、再検査にも不要です。
証明した法則がない場合、証明ディレクトリは作りません。

入力は下記の CEGAR と同じ単独パッケージから検査対象の述語を除いたものです。
`Int` フィールドが一つ以上必要です。`--allowed NAME` は遷移を制限します。
`--family` は既定の `all` または次を指定します。

- `conservation`：初期値と任意の状態での保存性。
- `affine`：コピー、定数加算、リセットなどで維持される等式。
- `guarded`：Bool・列挙値による条件と等式。[復旧の例](../cmd/go4t/testdata/discovery/allocation/model.gt)
  のように進入時と条件内を別々に検査し、条件を満たす実行を生成Goで確認します。
- `modular`：単独のカウンターで保存される合同関係。
- `balance`：イベントごとの増減。`modular` と `balance` は定数加算が対象です。
  `--find-exceptions` で見つかる例外は仮説であり、不具合の判定ではありません。

`--baseline DIR` は旧証明を再検査し、旧版の初期値と命題を固定して新版で検査します。
フィールドやイベントの順序変更には名前で対応します。改名や許可条件の変更など、
対応できないものは `INCOMPARABLE` です。`LOST` は到達可能な違反を再生した場合だけで、
初期状態での違反は `[]` です。逆向きの違反と新版の証明がそろえば `NEW` です。
`--suggest-repairs` を併用すると定数増分への ±1 の修正候補を表示します。
正しい仕様を選んだり、ソースを書き換えたりはしません。

CI では、結果の `selection` を人がレビューして別の JSON として固定し、
`go4t discover MODEL --require accepted-laws.json` で検査します。フィールド番号は
0 始まりです。スキーマの順序と符号付き64ビット整数の精度を保ってください。
空の指定はエラーです。検査対象の版から毎回要件を生成し直さないでください。

通常探索は `DISCOVERED` または `NO_LAWS_FOUND`、`--check` と `--require` は
`PROVED`、`--baseline` は `PRESERVED` で終了コード 0 です。探索は不完全です。
未発見は反例ではなく、`UNKNOWN`・`BOUNDED`・`UNSUPPORTED` は証明ではありません。
既定値は `--candidate-limit 4096 --proof-limit 256 --guard-limit 256 --max-terms 6
--coefficient-bound 3 --replay-steps 100000 --timeout 30s` です。項数と係数の制限は
列挙にのみ適用し、厳密な消去法で得た候補には適用しません。

### 詳細状態を列挙せずに安全性の証明を探す

[予約配送モデル](../cmd/go4t/testdata/symbolic/reservation/model.gt) は次の世代への配送を予約し、
世代が進んだら予約を取り消します。配送時には番号を比較しないので、安全条件だけでは
到達不能な誤予約を排除できません。次の例では探索して見つけた補助条件を通常の法則として検査します。

```sh
model=cmd/go4t/testdata/symbolic/reservation/model.gt
out=$(mktemp -d)
go4t prove "$model" --engine cegar --invariant safe --emit-proof "$out/proof" --emit-discovery "$out/search"
go4t check "$out/proof"
go4t prove "$model" --engine cegar --invariant safe --check "$out/proof"
```

`check` は法則を、`prove --check` は元のソース・対象関数・入力制約との対応も検査します。
探索記録は再検査に不要です。`--backend hybrid` は探索時に Z3 を使える環境で指定します。
既定の `native` と同様、帰納的証明の再検査には Z3 を使いません。

`State` は Bool・64 ビットで折り返す Int・引数なし列挙型の平坦なレコードです。
`--predicate NAME` は状態を区別する候補であり、前提ではありません。`--allowed NAME` で
入力を制限した場合は、その関数が許可する遷移だけが証明対象です。`--require-simulation` を
指定すると、安全性の証明に加えて抽象遷移が詳細遷移を含むことも要求します。

`PROVED` のときだけ成功です。`COUNTEREXAMPLE` は初期状態から再生した実際の違反です。
抽象経路だけでは違反としません。上限に達した場合は `BOUNDED`、証明できなければ `UNKNOWN`、
非対応の入力には `UNSUPPORTED` を返します。[上限と対応範囲](cli.md#find-a-safety-proof-without-enumerating-detail-states)。

## 保存する情報を指定して商モデルを作る

Finalizer には既に `Cleanup` の宣言があります。ソースを変更せずに試せます。

```sh
out=$(mktemp -d)
go4t abstract controller/finalizer/model --preserve-progress Cleanup --emit-model "$out/review"
go4t abstract controller/finalizer/model --preserve-progress Cleanup --check "$out/review"
go4t explore controller/finalizer/model --progress Cleanup --using-abstraction "$out/review" --fairness declared
```

詳細モデルの 748 状態・11,220 遷移から、Cleanup の検査に必要な 32 状態・480 遷移を取り出します。
入力の拒否と何もしない遷移は区別します。`EXHAUSTIVE` は指定した情報を保存し、異なるクラスを
振る舞いで区別できたという判定です。危険な状態もそのまま残すので、安全性の合格とは異なります。
`--check-safety` を追加すると、保存した不変条件に違反した場合は `safety` に反例を示し、終了コード 1 を返します。

`--preserve-invariant safe`（複数指定可）、`--preserve-conformance Cleanup`、
`--preserve-progress Cleanup` を組み合わせられます。別の方法として、入口のファイルに
次の行を追加して `--plan FullCleanup` を指定できます。

```text
//go4t:abstraction FullCleanup
//go4t:preserve-invariant safe
//go4t:preserve-conformance Cleanup
//go4t:preserve-progress Cleanup
```

`--predicates auto` で、状態を区別する条件と各フィールドの影響を調べます。
名前付きの計画では `//go4t:predicate NAME` で候補関数を、
`//go4t:explain Patch TryPatch RejectPatch` でイベントと試行・拒否の印を指定できます。
拒否の有無だけでは試行条件を特定できません。比較できる状態対がない場合も「不要」とは判定しません。

`--emit-model` に `--emit-projection` を加えると、詳細状態の幅優先探索順の ID をクラス ID に変換する
`projection.gt` も生成します。最大 4,096 行で、範囲外の ID には `-1` を返します。
`--emit-model` を省くと JSON の報告だけを出力します。`--check` には生成時と同じ選択と上限を
指定します。`evidence_sha256` を別に保管し、再検査では `--pin`、活性検査では
`--abstraction-pin` で照合できます。信頼できない成果物内のコードは実行しないでください。
活性の反例は詳細モデルで閉じるまで復元し、元モデルで再生します。
再生には元の `--progress NAME --replay FILE` を使います。

詳細モデルの全探索は省略できません。単発の検査より、同じグラフで公平性を変えて繰り返し検査する
場合に向いています。[上限と出力形式](cli.md#build-a-checked-quotient)・[ADR 0052](adr/0052-checked-behavioral-abstraction.md)。

## 質問に答えて履歴の要求を補う

「公開した**後**に取り消したらどうするか」だけを未決にした[入力例](../controller/example/policies/publication-open/requirements.gt)
です。信頼できるモデルを使ってください。検査時にコンパイルして実行します。
リポジトリのルートで次を実行し、表示された番号または状態名を入力します。

```sh
go run ./cmd/go4t synth controller/example/policies/publication-open/requirements.gt --interactive
```

`Waiting`、`Approved`、`Live` のどれも、選択後に残る完全な遷移表は 1 件です。
質問は標準エラーに表示します。既定の回答はありません。`-o` がなければ、確定した要求を
標準出力に返します。スカラー合成や既存の Go 関数との比較には使えません。

自動処理では `--interactive --json` で標準入力を読まずに次の質問を取得できます。
未解決なら `outcome: UNDERSPECIFIED` の JSON を出して終了 1 です。質問の順に
`--answer 状態,イベント=遷移先` を繰り返します。例えば公開状態を維持する選択は次のとおりです。

```sh
p=controller/example/policies
out=$(mktemp -d)
go run ./cmd/go4t synth "$p/publication-open/requirements.gt" --interactive --json \
  --answer Live,Revoke=Live -o "$out/choice"
go run ./cmd/go4t check "$out/choice/source"
go run ./cmd/go4t diff --before "$p/publication-revoke/requirements.gt" --after "$out/choice/requirements.gt" \
  --before-binding "$p/publication-revoke/binding.json" --after-binding "$p/publication-revoke/binding.json"
```

`requirements.gt` に追記された `//go4t:transition Live Revoke Live` をレビューします。
元のファイルは変更しません。`report.json` は元の探索件数、質問、回答、残った候補数と
入力のハッシュ、`machine.ir.json` と `source/machine.gt` は検査済みの結果です。
再生成や比較には確定した **要求** を渡します。`check` だけでは遷移指定を検査できません。
`diff` に `--before-objects` を足せば、保存済みデータへの影響も調べられます。
`Waiting` を選んだ場合の反例は `Approve → Publish → Revoke` です。

どの回答でも残る候補数の最大値が最も小さくなる行を質問します。全体の質問回数が最小とは
限りません。候補がゼロの選択肢は出さず、未回答、矛盾、中断の場合は出力先を作りません。

## リリース承認の例

[リリースの要求仕様](../controller/example/policies/release/requirements.gt)では、
`A` は承認、`P` は公開、`R` は公開前の承認取消、`W` は配布の停止です。
`APR` では配布を続け、`APW` では止めます。`APWP` だけでは再開せず、
`APWAP` のように再承認が必要です。保存済みの `APR` の意味を変える案は更新前に拒否します。

`KUBEBUILDER_ASSETS` に envtest のバイナリのディレクトリを指定し、`controller/` で
`go test -count=1 -v -run '^TestReleaseApproval$' ./history` を実行します。
独立した利用側モジュールで 5 版を生成し、隔離した API Server で検証します。
未指定なら生成と履歴の比較までです。`-artifacts -outputdir DIR` を加えると
入力、生成物、保存データ、互換性の判定結果が残ります。

信頼するイベント記録者と、全版共通の[受付規則](../controller/example/policies/release/admission.yaml)が
必要です。生成 CRD だけでは `spec.value` の変更を防げません。受付規則で UID ごとに
ダイジェストを固定し、空の履歴から 1 回に最大 1 文字の追記だけを許し、64 文字目を `W` 用に残します。
別の成果物には新しい申請を作ります。承認者の本人確認や成果物の検証は行いません。
配布対象は所有する ConfigMap の `data.artifact` です。停止しても既存の値は消えず、処理中の書き込みも取り消せません。

## 履歴要求を変更しながら再合成する

オプションを先に書き、信頼する要求ファイルを古い順に渡します。各版は差分ではなく全文です。
次の例では「公開後の取り消し」の答えを `Live` に決め、一度撤回して `Waiting` に変更します。
リポジトリのルートで実行してください。

```sh
p=controller/example/policies/publication-open/requirements.gt
out=$(mktemp -d)
for next in Live Waiting; do
  cp "$p" "$out/$next.gt"
  echo "//go4t:transition Live Revoke $next" >> "$out/$next.gt"
done
go run ./cmd/go4t synth --incremental --json -o "$out/review" \
  "$p" "$out/Live.gt" "$p" "$out/Waiting.gt"
go run ./cmd/go4t check "$out/review/source"
```

`go4t synth --incremental --json -` なら標準入力から **ファイルパス** を 1 行ずつ受け取ります。
同じファイルを編集する場合は、結果を受け取ってから次の版を保存し、最後に入力を閉じます。

初回は 19,683 表を検査します。この例の 2 版目以降は遷移指定だけが変わるため、前回選ばれなかった
候補を含め、全表のグラフ検査結果を再利用できます。述語の振る舞いが変われば影響を受けた候補を
再検査し、状態・イベントの名前や並び、初期状態が変われば全探索します。プロセスを越えて再利用しません。

各版につき JSON 1 行です。`search` は候補全体の件数、`reuse.rechecked` と `reuse.reused` は
候補グラフの再検査数と再利用数です。要求の実行と、選択した実装の証明・実行比較・履歴の再検査は
省きません。`UNDERSPECIFIED` では次の質問を返します。途中の仕様不足や `CONFLICT` からは続行できます。
最終版が `SYNTHESIZED` のときだけ終了 0 となり、`-o` の新規ディレクトリに `requirements.gt`、
`source/machine.gt`、`machine.ir.json`、`report.json` を保存します。最終版が未決定の場合や
エラー時に以前の成功結果を代用しません。互換性の判定には別途 `diff` を使います。

## 状態機械の意味差分を調べる

信頼する二つの[履歴要求](adr/0068-history-machine-synthesis.md)から、それぞれ一意な
実装を合成・実行検査して比較します。保存済み IR や API 対応表は読みません。Z3 も
クラスタも不要です。リポジトリのルートで次を実行します。

```sh
policies=controller/example/policies
go run ./cmd/go4t diff --before "$policies/publication/requirements.gt" --after "$policies/publication-revoke/requirements.gt"
```

この例では旧版の 6 遷移を維持し、`Revoke` の 3 遷移が増えます。`Approve` と `Publish`
だけからなる任意長の履歴で結果が一致するため、終了コードは 0 です。一方、旧版は
`Revoke` 一つでも読めません。逆方向の互換性を終了コードで判定するには入力を入れ替えます。

- `Transitions` は列挙順ではなく状態名・イベント名の組で全行を照合します。
- `Shared histories` は共通イベントだけで初期状態から到達する状態の組を幅優先で探索し、
  状態名を比較します。最短の反例が複数ならイベント名の辞書順で選びます。初期状態の違いは
  `<initial>`、未対応イベントは `<unsupported>` です。
- `Backward` は旧版の全履歴を新版で同じように扱えるか、`Rollback` はその逆です。
  対象はモデルの名前と状態遷移です。API の符号変更、保存データの移行、外部作用は判定しません。

`--json` は `profile: history`、版 1 のレポートを標準出力に返します。元の入力のハッシュと
探索件数、状態・イベントの集合、遷移の件数と差分、共通履歴と両方向の判定を記録します。
差分や反例で片側が省略されていれば、その側に該当する入力がありません。反例の `events: []`
は初期状態の違いです。旧履歴に非互換があればレポートを出して終了 1、合成できなかった場合は
レポートを出さず非ゼロで終了します。`BOUNDED`、`UNDERSPECIFIED`、`CONFLICT` などの
診断は標準エラーで確認してください。

### API と保存済み履歴の互換性を調べる

対応表を新旧両方とも指定すると、生成対象の `machines.go4t.dev/v1` の契約も比較します。
信頼できるモデルを使い、リポジトリのルートで実行します。

```sh
old=controller/example/policies/publication
new=controller/example/policies/publication-revoke
go run ./cmd/go4t diff --before "$old/requirements.gt" --after "$new/requirements.gt" \
  --before-binding "$old/binding.json" --after-binding "$new/binding.json" --json
```

`history-api` 版 1 の `model` は従来の判定です。`before` と `after` に対応表と生成 CRD の
SHA-256 が入ります。`backward` は旧版から新版への移行、`rollback` はその逆です。
終了 0 は `backward.compatible` が真の場合だけです。非互換ならレポート付きで終了 1。
逆方向を必須にする場合は、要求・対応表・保存データをすべて入れ替えます。

この例では旧版の入力を維持していますが、旧版は `R` を読めません（`CODE_REMOVED`）。
同じ符号を別のイベントに割り当てると、CRD が同じでも `CODE_REASSIGNED` になります。
状態の変化、保存できなくなる `status.phase`、Kind と複数形、書き込み先、`spec.value` の
要否、管理キー、有効化条件も確認します。自動移行を前提としません。

旧版で保存したオブジェクトは `--before-objects old.json`、新版で保存したものは
`--after-objects new.json` を追加します。名前空間と名前を持つリソース単体または
Kubernetes の List 形式の JSON です。次は**新版側**の例です。

```json
{"apiVersion":"machines.go4t.dev/v1","kind":"Publication","metadata":{"namespace":"default","name":"article"},"spec":{"events":"AR"},"status":{"phase":"Waiting"}}
```

旧版では `default/article` の `AR` が読めません。`A` だけなら再生できます。
`status.phase` は遅れている場合があるため初期状態には使いません。未指定なら保存データは
未検査です。全件再生できても今後の書き込みが互換とは限りません。入力側の形式が不正なら
レポートを出さずエラーにします。任意の YAML、実クラスタの admission、RBAC、実際の子の
内容は検査しません。データの書き換えやクラスタ操作も行いません。

## 履歴を検査する

[意図的に壊した公開モデル](../examples/guided/publication/model.gt)では、承認操作が
成功していなくても `Live` に入れば承認済みと判定されます。前件が成立することを確認しても
「公開より前に承認が成功した」とは言えません。

`explore --history` はモデルに書かれた `step` を検査します。遷移を補うコマンドでは
ありません。生成した `step` の全行を `check` で証明しても、それだけでは `initial`
からどの履歴が生じるかを検査したことにはなりません。

```sh
model=examples/guided/publication
go4t explore "$model" --reach Publication --analyze-vacuity --sensitivity
go4t explore "$model" --history PriorApproval
```

最初のコマンドは到達可能な状態とは別に、型が表現する全状態で `--invariant`（既定は
`safe`）を調べます。全値で成立すれば `DOMAIN_VALID`、どれでも成立しなければ
`DOMAIN_UNSAT`、一部で成立すれば `NONTRIVIAL`。型で保証できること自体は不具合では
ありません。`--sensitivity` は許可された遷移の行き先を一つずつ変更します。未到達の
行も含みます。この例では全 12 変更を `safe` が見逃します。基準モデルの検査結果と
変異の検出数は別です。対象は列挙型と Bool・列挙型の平坦なレコード。全型領域は
65,536 値、単一遷移の変更は 4,096 件までです。遷移表と変更後の探索には合計
4,194,304 ステップ相当の上限もあります。ソースは書き換えません。

2 番目は `Publish` だけで違反し終了 1 です。有限の `History` と `//go4t:history NAME` を
宣言します。`//go4t:memory initialHistory updateHistory validTransition` の先頭は
引数なしの初期化関数。残りはともに**遷移前の履歴**、遷移前の状態、イベント、遷移後の
状態を受け取り、順に `History` と `Bool` を返します。承認は要求を送ったときではなく、
承認に成功した遷移で記録します。`//go4t:known historyKnown` は履歴が既知かどうかを
`History` から判定します。過去が不明なまま安全とは判定しません。

`pairs` は同じ状態に到達しても要求の成否が異なる履歴の組です。
`//go4t:fact receipt 3` は `receipt(History, State)` が返す Bool に観測コストを設定します。
公開後にも承認要求を送れるため、より安い `requested` だけでは識別できません。
`refinement` は総コスト、項目数、辞書順の順に選びます。最適性の対象は検査した組だけです。
`--emit-evidence NEW_DIR` は判定が確定したときに `evidence.json` を保存します。
`fact` のコストは正の整数です。組の経路展開、組数×項目数、選択の探索は各 100,000 が
目安の上限です。`pairs_bounded`、`refinement.bounded`、`refinement_error` を確認して
ください。`projection` は現在状態から履歴違反の有無を決定できるかを表し、実装の
正しさを保証しません。

## 複数の反例を集める

```sh
out=$(mktemp -d)
model=examples/guided/checkout
go4t test "$model" --campaign Invoice --guide Bulk --trials 64 --shrink --emit-report "$out/run"
go4t test "$model" --campaign Invoice --guide Bulk --regressions "$out/run" --corpus "$out/run"
```

[請求の例](../examples/guided/checkout/model.gt)は金額も出荷数量も間違っており、
どちらも意図的に失敗します。`//go4t:campaign Invoice requires validOrder` の `requires`
以降は任意の共通条件です。各 `//go4t:check FN` に同じ引数を取る Bool 述語を指定します。
`--harvest all`（キャンペーンの既定）は違反後も探索を続け、`first` は最初の違反入力で
見つけた各項目を確認して停止します。`test MODEL --property NAME --guide Bulk` は
単一項目で既定が `first`。通常の `--property` と `--replay` の証拠形式は変わりません。

- `--trials` の既定は 100（1〜100000）、`--max-findings` は 32（1〜256）。`--shrink` は
  全体で 4096 回まで縮小候補を検査します。`completion` と `verdict` は別に読みます。
- 同じ試行の同じ障害 ID は一度だけ数えます。`findings` は初期化後に再確認した反例です。
  縮小中の別の違反は独立に確認して `secondary` に残します。分類数は根本原因の数では
  ありません。打ち切りや全件除外を成功と見なしません。
- `--emit-report` は新しいディレクトリに `report.json` を保存します。`--regressions` は
  保存した反例を、`--corpus` は探索用に残した入力を、新規試行より先に実行します。
  以前の評価値は信用せず測り直します。ツール、ソース、対象、誘導条件を揃えます。
  入力値が含まれるため、成果物の共有範囲に注意してください。
- `//go4t:guide Bulk` 以下の `target` は Bool、`maximize`、`minimize` は符号付き Int を
  返す関数です。新しい到達条件や極値を記録した試行を残します。`--guide coverage`
  は検査項目の成否を利用し、Go の文カバレッジではありません。探索用入力は最大 64 件。
  新規試行のうち少なくとも 4 回に 1 回は過去の入力に依存せず生成します。

[公開モデル](../examples/guided/publication/model.gt)の同時刻の操作も探索できます。

```sh
out=$(mktemp -d)
model=examples/guided/publication
go4t simulate "$model" --scenario Race --guide Approval --trials 16 --seed 42 --emit-evidence "$out/run"
go4t simulate "$model" --replay "$out/run"
```

初期状態と各操作後の状態で誘導条件を測り、最大 32 本の選択列を保持します。
分岐点より後の選択肢は変わりうるため再生成します。保存されるのは選択した 1 実行の
再生用証拠です。`TESTED` はその試験で違反がなかったという意味で、目標到達の証明ではありません。

Go の `replay.Refine` は `Save`、`Restore`、`Release` を備えた `SnapshotAdapter` で
同じ後続操作を比較します。永続状態や通信中の操作などを復元できない場合は、
初期化から実行する `Distinguish` を使います。差異は両履歴を最初から実行し直して確認します。
復元時にしか生じない差異は `SNAPSHOT_DRIFT`、差が見つからなければ `INCONCLUSIVE`。
`replay.Separate` は非公開の観測値が残っているメモリ上で使います。
[Finalizer の例](../controller/finalizer/snapshot_test.go)は明示した操作境界の試験です。

## 条件が実際に成立するか確認

一度も公開しない実装でも「公開時は承認済み」を満たします。
[公開モデル](../examples/adequacy/publication/model.gt)では公開状態に到達できることも要求します。

```sh
model=examples/adequacy/publication
go4t explore "$model" --reach Publication
go4t explore "$model" --progress Delivery --fairness declared
```

最初のコマンドは `//go4t:reach Publication` 以下の条件を一つの有限グラフで検査します。
`reachable P` は到達例、`unreachable P` は到達不能を要求します。`sometimes P Q`
では同じ状態で P と Q が成立する必要があります。`always P Q` では P が成立する
状態が一つ以上あり、どの P でも Q が必要です。前件が成立しなくてもよい場合のみ
`alwaysOrUnreachable P Q` を使います。`occurs E` は許可され、実行として数えた遷移を
要求します。自己ループも既定では数えるので、必要なら `taken` で条件を指定します。

`traversal` は探索の完了を示し、各条件の成否と証拠は `sites` にあります。`VACUOUS`、
`VIOLATED`、未完了は成功になりません。探索上限は `--states`、`--depth`、`--timeout`。
`--emit-evidence NEW_DIR` で `evidence.json` を保存します。2 番目は公平性を仮定した
進行性の検査です。一度到達できることと、いつか必ず完了することは違います。

Go からは `verify/reach.NewPlan`、`Sample`、`Observe`、`Edge`、`Merge` を使います。
同じ計画で実行 ID を区別してください。処理前後の一致だけでは途中の遷移を観測した
ことになりません。試験での `NOT_OBSERVED` は到達不能の証明ではありません。

## 仮想時刻で実行して再生

```sh
out=$(mktemp -d)
model=examples/adequacy/publication
go4t simulate "$model" --scenario Race --seed 42 --emit-evidence "$out/run"
go4t simulate "$model" --replay "$out/run"
```

`//go4t:scenario Race safe` で不変条件を指定します（省略時 `safe`）。
`//go4t:at T ID EVENT [fault]` は非負の仮想時刻に一意な ID の操作を予約します。
例では時刻 1 に承認と公開が競合し、時刻 2 に再試行します。`fault` は障害の予算に
数える印で、動作はモデル側で定義します。正常に終わってもその実行だけの `TESTED` です。
不変のスカラーを含むレコードと列挙型の状態に対応します。`allowed`、`taken`、`enabled`
を指定したモデルは、制約を無視せず拒否します。既定はシード 1、実行・保留・障害の
各上限 1,000、`quantum` 1、実行時間 30 秒です。

`--time-mode idle` は実行可能な操作がないときに、`explicit` は明示的な選択で、
`bounded` は `--quantum` 回の実行後にも、次のタイマーまで時間を進めます。
`--steps`、`--max-time`、`--max-pending`、`--max-faults`、`--timeout` は上限です。
同じツールとモデルで記録先を指定すると、観測値ではなく選択を再生します。
候補のずれと、同じ選択で観測値が異なる場合は区別します。

Go の `verify/simulation.Run` は明示した操作境界だけを制御します。`Enumerate` は
初期化して選び直せる順序を探索します。任意の goroutine は制御しません。
`Network` では要求と応答が別々に配送されます。永続データと過去の観測値はアダプター
が保持します。応答消失・再起動・待機の取り消しは確定済みの書き込みを戻しません。

## 入力の生成と反例の再生

```sh
out=$(mktemp -d)
model=examples/adequacy/postage
go4t test "$model" --property memberRate --trials 100 --shrink --emit-witness "$out/bug"
go4t test "$model" --replay "$out/bug"
```

[送料の例](../examples/adequacy/postage/model.gt)は会員にも課金するため、どちらも
意図的に失敗します。独立したコメント `//go4t:property memberRate requires validOrder`
は公開された単相の Bool 述語と、同じ引数を取る任意の事前条件を指定します。
数量が正でない入力は除外します。すべて除外された試験は成功ではありません。
`--seed` で生成を再現し、`--shrink` で反例を縮小できます。`witness.json` を含む
ディレクトリを同じツールとソースで再生してください。入力値を含みうるため扱いに注意してください。

既定は 100 試行（指定範囲 1〜100000）、シード `0x674f3474`、実行上限 30 秒です。
`--shrink` は 4096 回まで再検査します。入力は `Int`、`Bool`、`String`、`Float`、
引数なしの列挙型、レコード、長さ 0〜3 のリストに対応します。展開後の入力の上限は
1024 ノード、証拠ファイルは 8 MiB です。独自の入力や深さを制限した再帰木は
Go API を使います。

通常の `go4t test` と `sample(N)` の意味は変わりません。成功は `TESTED` であり、
証明や書き換えの補題にはなりません。Go の `verify/property` は保存した反例を先に
再生する検査や差分比較にも使えます。`verify/decision` は候補の識別子と順序、
または正確なビット幅を記録します。未消費の選択を `Finish` で確認します。

## 並行履歴を検査する

[予約モデル](../examples/counterexamples/reservation/reservation.gt)では、確定の応答を失って
別のクライアントが再試行しても、請求は一度だけです。

```sh
dir=examples/counterexamples/reservation
go4t check "$dir"
go4t linearize "$dir" --history "$dir/double-charge.json" --shrink prefix
```

2 番目は残高 80 を説明できず終了 1。最初に矛盾する応答はイベント 7 です。
履歴のコピーで両方の残高を 90 にすると、合法な逐次順序が `order` に呼び出し ID で
返ります。終了 0 はその履歴だけの判定です。法則の検査は `check` で別に行います。

履歴は `{"id":3,"client":2,"invoke":4,"return":5,"input":"Commit","output":0}`
のような呼び出しの JSON 配列です。ID は一意な正数、開始と応答には全クライアントで
重複しない正の通し番号を使います。異なるホストの壁時計は使いません。
応答が不明なら `return` と `output` を両方省略します。未反映でも、呼び出し後に一度
だけ反映されてもよく、後続の読み取りより後の反映もありえます。明示的な拒否は
応答として記録します。操作そのものが抜けたログは使えません。

モデルには `initial() State` と `apply(State, Operation) (State, Reply)` が必要です。
`State` は不変レコードか列挙型、`Operation` は引数なしの列挙型です。応答には
`Int`、`Bool`、列挙子名、または `OK | Value(Int)` のような和型を使えます。
和型は `{"tag":"OK"}`、`{"tag":"Value","value":90}` のように渡し、`null` は使いません。
履歴は通常ファイルで 1 MiB まで、検査は 4,096 操作まで。既定は `--configs 100000`
と `--timeout 30s`（コンパイルを除く）。先頭区間の探索が打ち切られたときは、
元の違反と `prefix_outcome` を別に読みます。`--emit-evidence NEW_DIR` は判定が
確定した場合だけ `evidence.json` を出力します。履歴はダイジェストのみ記録されるので、
再現用に入力も保持してください。

Go では `replay.Recorder[Op, Reply]` のゼロ値を共有し、`Invoke`、`Return`、`History` で記録します。
参照先の値は変更しません。`verify/linear` の `Check`、`Replay`、`FirstBad` は順に
履歴の検査、逐次順序の照合、最初の違反応答の特定に使います。探索上限は違反では
ありません。記録済みの書き込みだけを消すと正常な読み取りまで違反に見えるため、
操作を減らしたい場合は実装を初期化し、応答を取り直します。

### 矛盾する応答を切り分ける

```sh
out=$(mktemp -d)
dir=examples/counterexamples/reservation
go4t linearize "$dir" --history "$dir/double-charge.json" --shrink core --emit-evidence "$out/core"
go4t linearize "$dir" --history "$dir/double-charge.json" --check-core "$out/core"
```

矛盾を確認した探索は終了 1、証拠の再検査に成功すると終了 0 です。履歴が正しくなった
意味ではありません。同じ履歴、モデル、ツール、上限で再検査します。`core.required`
には必須の応答 ID が入ります。他の呼び出しも、実行された可能性は残します。
`core.necessity` は必須の応答を一つずつ緩和したときの合法な順序です。これ以上一つも
緩和できないことを確認しますが、件数が最小とは限りません。残高 80 だけでも矛盾を
示せますが、それだけでは二重請求の再現手順になりません。

## 反例を縮小する

```sh
out=$(mktemp -d)
model=cmd/go4t/testdata/contract/write.gt
go4t explore "$model" --invariant safe > "$out/bad.json"
go4t shrink "$model" --witness "$out/bad.json" --emit-witness "$out/reduced"
go4t explore "$model" --replay "$out/reduced/witness.json"
```

最初と最後は違反を確認して終了 1。中央は同じ違反を再現でき、これ以上単一削除
できないと確認して終了 0。安全という意味ではありません。幅優先探索で既に最短の
反例なら長さは変わりません。契約のない通常のレポートを使い、選択したモデルで
検査し直します。既定は `--invariant safe --budget 10000 --timeout 30s`。
新規出力先の `evidence.json` は縮小結果、`witness.json` は再生用です。

`explore --progress Cleanup` の反例には `shrink MODEL --progress Cleanup --witness FILE`
を使い、元と同じモデル、ツール、公平性、グラフ上限を指定します。要求の未完了、
具体状態のループ閉包、公平性を再確認します。`--emit-witness` で出力し、
`explore --progress Cleanup --replay` で再生できます。

Go では `verify/shrink` の `Sequence`、`Int64`、`Minimize` および `verify/temporal` の
`Shrink` が使えます。既存の `replay.Shrink` も同じ判定を利用します。対象と検証条件を
固定し、毎回初期化してから `verify.Assessment` を返してください。違反時には
`FailureID` 全体を照合します。極小性は候補の範囲だけで、最短とは限りません。

## 要求の検出力を調べる

```sh
dir=examples/counterexamples/seats
go4t mutate "$dir/seats.gt" --plan "$dir/weak.json" --suggest-laws
go4t mutate "$dir/seats.gt" --plan "$dir/strong.json"
```

[弱い計画](../examples/counterexamples/seats/weak.json)は非負条件しか調べないため、
使用数を 1 に戻す変異を見逃し、`SURVIVED` で終了 1 になります。追加の診断では
`Retry` によって合計が 7 から 8 に変わることを示します。この保存則を人が確認して
[強い計画](../examples/counterexamples/seats/strong.json)で `conserve` を要求すると、
同じ変異を `CAUGHT` と判定します。提案で元の結果を変えたり自動採用したりしません。

信頼できる import のないモデル 1 ファイルを使います。各変異には `step` 内で一意の
`from` と変更後の `to`、検出を期待する性質の名前 `expect` を指定します。全変異で
期待された違反を検出する必要があります。`results`、性質×変異の `cells`、その検出を
被覆する `cover` は別に読みます。最小性は指定した変異についてのみで、不明なセルが
ある場合や `--cover-budget` 打ち切り時には確定しません。`--emit-report NEW_DIR` は
`report.json` を保存します。

`--analyze-survivors` では変異を見逃した理由を調べられます。変更箇所を通らなかった、
途中で差が消えた、差を観測しなかった、要求が差を識別しなかった場合を、計測した
境界で区別します。証拠不足は `UNKNOWN` で、同値性の証明ではありません。
`--suggest-laws` と併用すると `MISSING_PROPERTY` のときだけ法則を探索します。
`--guide-survivors` は分析を有効にして、変異の影響を確認できる入力を探索します。
`diagnosis.probes` で実行ペアを確認できます。ゲートの判定や検出範囲は書き換えません。
CLI の計測対象は Bool・Int・String の平坦な状態と、イベントを直接照合するガードなしの
分岐です。述語がどのフィールドを読んだか確定できなければ `UNKNOWN` です。
実装側では変更直後・外部境界・実際の観測値を含むペアを `mutation.Diagnose` に渡します。
判定はその実行ペアについてのみです。

Go では `verify/mutation` の `Evaluate` と `Coverage` を使います。正常版・変異版を
別々に固定し、仕様、観測方法、範囲、上限を揃えます。`ConformanceResult.Assessment`
は元の差異を保持します。コンパイルエラー、停止した証明、別の障害は検出成功になりません。

## モデルと Go 実装を比較する

```sh
out=$(mktemp -d)
go4t explore controller/finalizer/model --conformance Cleanup \
  --coverage transitions --emit-traces "$out/review"
```

ここでの `EXHAUSTIVE` は**モデルの遷移**が対象です。748 状態、自己ループ 7,174 件を
含む 11,220 遷移を、10,473 本のトレースで網羅します。`--states`、`--edges`、
`--depth`、`--steps`（全トレースの合計長）、`--timeout` で上限を指定できます。
出力先は入力ディレクトリの外の新規ディレクトリです。探索が途中で打ち切られた場合は
不完全な結果を出力先に残しません。

[Finalizer モデル](../controller/finalizer/model/lifecycle.gt)の宣言例です。
観測値には、成果物に含めてよい情報だけを選んでください。

```go4t
//go4t:conformance Cleanup
//go4t:observe boundary
//go4t:effects required
//go4t:reads Primary Database ObserveProvider Current
```

`boundary(State) Observation` は Bool と列挙型からなる平坦なレコードを返します。
任意の `required(State, Event, State) List[Effect]` で、必須の観測と副作用を
順番に列挙します。`//go4t:reads` の項目は必須観測です。`//go4t:cost` には同じ引数で
非負の `Int` を返す関数を指定でき、呼び出し回数の上限を別に検査できます。
余分な読み取りを省くときも、再認可の確認や書き込みを比較から落としてはいけません。

Go テストでは `suite.json` を `replay.DecodeSuite` に渡し、信頼できる生成元から
別途取得した `suite_sha256` と照合します。同じ未検証のファイルから取り出した
ハッシュだけでは出所を保証できません。テスト、対象実装、アダプター、対応規則の版を
固定し、変更した場合は識別子も変更します。

`replay.Conform` はテストが用意した操作だけを実行します。1 対 1 の全件比較では
経路に nil を指定します。複数イベントを一つの実装操作にまとめる場合は、操作列と、
事前状態から展開を決める `Expand` を明示します。初期化、障害注入、対象を変更しない
観測、撤去はテスト側の責務です。既存の `replay.Run` の契約は変わりません。

[Reconciler の例](../controller/finalizer/conformance_api_test.go)では、Kubernetes
の fake client と実際の永続 Store で 5 シナリオを比較します。1 回の Reconcile が
複数のモデル遷移に対応しても、途中のすべてを観測できたことにはなりません。
`mapped`、`traversed`、`observed`、`matched` とモデル全体の件数を区別します。
`MATCHED` は実行した範囲の `TESTED` です。Controller モジュールの Go 版で実行します。

```sh
(cd controller && go test -tags conformancepoc ./finalizer -run '^TestConformanceAPI$')
```

- `verify/conformance.Refine` は有限な詳細モデルと抽象モデルの対応を検査します。
  全到達遷移に対する `EXHAUSTIVE` は実装全体の同値証明ではありません。
- `replay.Distinguish` は異なる履歴の後に同じ操作列を試します。`replay.Shrink` は
  同じ不一致を保って縮約します。1 件ずつ削れなくても最短とは限りません。
  実験的な `replay.Suggest` の候補は別の履歴と元の安全条件で再検査してください。
  [組み合わせ例](../cmd/go4t/testdata/conformance/api_test.go)
- `replay.Unfold` は時相検査の反例と再生結果を照合します。`PREPARED` は実行前の判定です。
  `replay.ConformLoop` は固定した対応で実装を実行します。有限回の比較が一致しても
  無限実行の活性を証明したことにはなりません。
- `--contract` と `--receipt` はモデル側の証拠を検査します。採用が `BLOCKED` でも
  モデルの検査結果は残り、終了コードは 1 です。[ADR 0051](adr/0051-trace-conformance.md)

## 処理がいつか完了するかを調べる

[Finalizer の例](../controller/finalizer/model/lifecycle.gt)では、回収完了前に保護を
解除しない設計でも、観測のたびに再起動して計画が消えると削除が完了しません。
リポジトリのルートで次を実行します。

```sh
model=controller/finalizer/model
out=$(mktemp -d)
go4t explore "$model" --progress Cleanup --suggest-fairness > "$out/loop.json"
go4t explore "$model" --progress Cleanup --replay "$out/loop.json"
go4t explore "$model" --progress Cleanup --fairness declared
go4t explore "$model" --progress Cleanup --fairness declared --contract "$model/cleanup.json"
```

最初の 2 コマンドは反例を検出し、終了コード 1 を返します。既定の `--fairness none`
は公平性を仮定しません。`witness.prefix` のうち `pending_from` 件を実行した時点で
要求が発生し、その後 `witness.loop` を永久に繰り返せます。再生では未完了の継続、
全状態の一致、ループ内での公平性を確認します。最短の反例とは限りません。
契約なしで修正版に再生し、同じ反例にならなければ `TESTED`（終了コード 1）です。

3 番目のコマンドは、モデルで宣言した次の仮定を明示的に選びます。

```go4t
//go4t:progress Cleanup
//go4t:when deleting
//go4t:eventually released
//go4t:taken cleanupTaken
//go4t:weak Observe DeliverClose FinishClose
//go4t:strong Submit
```

`when` と `eventually` は状態の述語です。要求が成立すれば、その時点かそれ以降に
完了する必要があります。途中で要求の条件が消えても義務は消えません。
弱公平性は実行可能な状態が続く操作に、強公平性は断続的に何度も実行可能になる操作にも
実行機会を要求します。例えば `Submit` の計画は再起動で消え、再観測で復活するため、
弱公平性だけでは不十分です。対象はイベント単位で、要求 ID ごとの保証ではありません。

`allowed(State, Event) Bool` は遷移の可否、`taken(State, Event, State) Bool` は
その操作を実行済みと数えるかを表します。どちらも省略時は真です。
`enabled(State, Event) Bool` を指定した場合は、遷移可能かつ実行済みと数えられることと
一致する必要があります。省略時は自動で導出します。状態が変わらない操作も数えられます。
許容遷移がない状態では `@terminal` で永久に停止します。`--states`、`--depth`、
`--edges`、`--timeout` の上限に達して探索を完了できなければ `BOUNDED`、
要求に到達できなければ `UNKNOWN` です。

`--suggest-fairness` は元の判定を変えずに、十分な仮定を `suggestion` に出力します。
`//go4t:candidates A B` で対象を限定できます。省略時は宣言済みの操作、宣言が
なければ全イベントが候補です。各仮定を一段弱めたときの反例も確認できます。
唯一の解や最小コストを意味しません。すべて強公平性にしても解消しない反例は
`suggestion.impossible` に残ります。

最後のコマンドは、モデルが `EXHAUSTIVE` でも終了コード 1 です。
[外部前提の例](../controller/finalizer/model/cleanup.json)には検証証拠がないため、
採用判定は `BLOCKED` です。仮定の強さを変更したら以前の証拠は流用できません。
契約付き再生には元と同じモードと契約を指定します。安全性や任意人数での活性は
別の問いです。[ADR 0050](adr/0050-temporal-verification.md) に検査範囲を示します。

## 同じ規則に従う任意個の参加者を検証する

[Writer の例](../cmd/go4t/testdata/populations/writers.gt)では、過去の解放要求が
再送されても、同時に書き込める参加者は一人までという条件を証明します。

```sh
models=cmd/go4t/testdata/populations
out=$(mktemp -d)
go4t prove "$models/writers.gt" --population Writers --strengthen auto --emit-proof "$out/proof"
go4t check "$out/proof"
```

`//go4t:shared` と `//go4t:participant` で共有状態と一人分の状態の型を指定し、
`initialShared()`、`initialWorker()` と、両方の更新結果をタプルで返す
`//go4t:transition` の関数を定義します。状態は Bool、平坦な Bool レコード、
引数のない列挙型に限定します。イベントは引数のない列挙型 `Event` です。

共有状態についての `global`、任意の一人についての `local`、異なる二人を両順序で
調べる `pair`、実行直前の共有状態・実行者・イベントを調べる `effect` のうち、
少なくとも一つを指定します。値が同じでも、位置が違えば別人です。
`--candidate busyIfWriter` で補助条件を明示することもできます。

`PROVED` は、1 人以上の任意の有限人数と、毎回の実行者が異なってもよい任意の
有限長の操作列を対象とします。生成したリストの構造的帰納法まで検査します。
証明できない場合に 3 人の探索で反例を見つけることがありますが、そこで
反例が見つからなくても任意個数の証明にはなりません。

人数を固定して調べる場合は、通常探索と対称性削減を比較できます。

```sh
go4t explore "$models/delivery.gt" --population Delivery --size 3
go4t explore "$models/delivery.gt" --population Delivery --size 3 --symmetry auto
```

この例の到達状態は 216 個、入れ替えを同一視すると代表状態は 56 個です。
どちらも `EXHAUSTIVE` の範囲は 3 人だけです。反例の `trace` は並べ替え後の位置ではなく、
0 始まりの実際の参加者番号を記録します。再生は同じ名前・人数・イベント集合で、
`--symmetry` を外し `--replay report.json` を追加します。修正版でその列だけが安全なら
`TESTED`（非ゼロ終了）です。個人の識別子や固有の権限に依存する主体を同一視しないでください。

## 検証契約

`synth --against` と `explore` に `--contract FILE` を指定できます。
指定しない場合は従来どおりで、外部前提を追跡しません。契約を付けても証明の前提や探索する遷移は減りません。

```sh
fixture=cmd/go4t/testdata/retirement
out=$(mktemp -d)
go4t synth "$fixture/retirement.gt" --against "$fixture" --func decide \
  --domain "$fixture/domain.json" --contract "$fixture/contract.json" \
  --emit-go "$out/review"
```

[この契約](../cmd/go4t/testdata/retirement/contract.json)は、1,152 通りの入力について
実際に各段へ渡す値を検査します。`fact` と `expect` は個々の値が正しいか、
`preserve` は元の入力で区別したい二つの状態が同じ入力に潰れていないかを検査します。
後者では真偽の反転は許されます。違反すると `contract.projection` に入力の組と
共通の判定材料が残ります。元の Go との戻り値比較 `raw` とは別の検査です。
入力には認証情報を使わず、合成データを用意してください。

### 反例を Go の試験で再生する

```sh
fixture=cmd/go4t/testdata/contract
out=$(mktemp -d)
go4t explore "$fixture/write.gt" --contract "$fixture/receiver.json" > "$out/search.json"
go4t explore "$fixture/write.gt" --contract "$fixture/receiver.json" \
  --replay "$out/search.json" > "$out/replay.json"
```

両方とも終了コード **1**、`COUNTEREXAMPLE` が期待値です。
`Send → Revoke → Fence → Arrive` の順で、送信済みの更新が撤回後に届きます。
まず元のモデル・検査条件・コンパイラを変えずに再現してください。契約付きの探索では
`go:` import を使わないモデルを指定します。旧形式の反例や変更後のモデルでの再生は契約なしで行えます。

[Go の受信側の試験例](../cmd/go4t/contract_test.go)では、二つの JSON のバイト列を `replay.Run`
に渡します。試験側で `Reset`・`Apply`・`Observe`、全イベントの対応、違反した不変条件名を返す
判定（安全なら空文字）を用意します。同じ位置で同じ違反なら `REPRODUCED`、別の違反や位置なら
`DIVERGED`、観測不能などは `INCONCLUSIVE` です。`NOT_REPRODUCED` はこの列だけの成功
（`TESTED`）です。修正版は改めて全探索してください。

### 外部前提と採用判定

[外部前提の例](../cmd/go4t/testdata/contract/receiver.json)では、対象の試験名、実装の版、
環境の範囲を `evidence` に固定します。初回の標準出力から `contract.subject_sha256` と
`contract.contract_sha256` を取り、試験側で[観測結果の JSON](cli.md#require-evidence-before-adoption)
を作ります。再実行時に `--receipt FILE` を必要な回数だけ指定します。
ハッシュは取り違えを防ぐもので、試験の実施者や結果の信頼性を保証するものではありません。

未検証は `OPEN`、古い証拠は `STALE`、指定範囲での支持は `SUPPORTED`、反証は `REFUTED` です。
同じ範囲に対する反証を優先します。モデルが `EXHAUSTIVE` でも未解決の前提があれば
`contract.gate` は `BLOCKED` で、終了コードは非ゼロ、候補ディレクトリは作りません。
標準出力の判定と `contract.reasons` を確認してください。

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
