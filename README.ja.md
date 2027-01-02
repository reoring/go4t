# go4t — Go for types

[English](README.md)

<p align="center">
  <img src="docs/gopher-proof.svg" width="520" alt="黒板で「AならばB、BならばC。よってAならばC」の証明を仕上げるGopherくん">
</p>

**AI が法則を書き、コンパイラが実装を導く。**

go4t は、入力と出力が有限の判定なら、法則から関数を生成できます。
生成した関数が元の法則を守ることを証明し、Go にコンパイルします。
[既存の Go 関数を検証する](#go-の関数を一つ検証する)だけなら、アプリに新たな依存は増えません。
どちらも AI サービスに接続せずに使えます。

**v0.18.0 の新機能**：Z3 で[整数関数を合成して再検査](docs/cli.ja.md#整数関数を合成して再検査する)できます。
[質問に答えて履歴の要求を補う](docs/cli.ja.md#質問に答えて履歴の要求を補う)操作や
[状態機械の差分検査](docs/cli.ja.md#状態機械の意味差分を調べる)には Z3 は不要です。
実験機能として [既存 Go テストの観測と増幅](docs/cli.ja.md#既存-go-テストの観測と増幅)も試せます。

## 法則から始める

リリースの公開条件を AI に書いてもらったら、次の 3 つが返ってきたとします。
準備ができていなければ公開しない。許可が取り消されていたら公開しない。確認が済んでいなければ公開しない。
どれももっともですが、**常に `false` を返す関数でも、3 つとも守れます。**
何が足りないのでしょうか。

次の内容を `rules.gt` に保存してください。最後の法則で「いつ公開するか」を指定します。
関数の本体も証明の手順も書いていません。

```text
package publish

synth func canPublish(ready Bool, revoked Bool, confirmed Bool) Bool

law notReady(v Bool, c Bool) { canPublish(false, v, c) == false }
law revoked(r Bool, c Bool) { canPublish(r, true, c) == false }
law unconfirmed(r Bool, v Bool) { canPublish(r, v, false) == false }
law publishWhenReady() { canPublish(true, false, true) == true }
```

Go 1.22 以上で、`v0.18.0` をチェックアウトしたリポジトリのルートから実行します。

```sh
go build -o ./go4t ./cmd/go4t
./go4t synth rules.gt -o generated/publish.gt
./go4t check generated/publish.gt
./go4t eval 'canPublish(true, false, true)' generated/publish.gt
./go4t eval 'canPublish(true, true, true)' generated/publish.gt
```

順に `true`、`false` が表示されます。`generated/publish.gt` には判定関数と証明が入っています。
今度は**入力側**の `publishWhenReady` を消して、`synth` をもう一度実行してみてください。
`UNDERSPECIFIED` とともに `canPublish(true, false, true)` が示されます。
この入力だけは、どちらの答えでも法則を守れます。コンパイラは勝手に答えを選びません。

有限関数の合成に使えるのは `Bool`、引数なしの列挙型、それらをフィールドに持つ平坦なレコードです。
どの事実を入力にするか、法則が意図どおりかは人が判断します。
[法則を矛盾させてみる・生成した関数を Go から呼ぶ](docs/law-first.ja.md)

## 答えが一つに決まっても、その答えが間違っていたら？

公開すべき状態なのに、サービスが待機し続けるとします。
[アクセス判定の例](cmd/go4t/testdata/access/policy.gt)では、`rules` で答えを決めた**後に**、
次の要件を独立して検査します。

```text
invariant canPublish(o Seen)
  requires !o.revoked && !o.fault && !o.replaced
  requires o.ready
{ decide(o) == Publish }
```

`publish` 行の結果を `Wait` に変えても、すべての入力で答えは一つに決まります。
ところが今度は `canPublish` に対する反例が見つかり、新しいファイルは出力されません。

[実際に 1 行変えて反例を出す](docs/law-first.ja.md#答えを決めずに要件を検査する)手順では、
`--plan auto` が共通の判定を見つけた後も、元の 128 通りすべてを検査することを確認できます。
[選んだ操作が許されることや、条件を変えた複数の判断](docs/cli.ja.md#判定を自動分割し独立した法則を検査する)も、
証明手順を書かずに検査できます。

## 既存の Go 型を変えずに判定関数を置き換える

終了したブランチを再開するのは、**新しいリビジョン**が届いたときだけ。
ところが、法則に「同じリビジョンでも再開する」と書いたらどうなるでしょうか。
その法則を満たすことは証明できても、元のアプリとは動作が変わります。

`go4t synth --against` は、指定した入力を元の Go 関数と生成した関数の両方に渡し、戻り値を比較します。
非公開の型をそのまま使え、go4t ランタイムへの依存は増えません。元のソースも書き換えません。
[法則を 1 行変えて不一致を試す](docs/law-first.ja.md#法則の間違いを見つける) · [v0.18.0 リリースノート](https://github.com/reoring/go4t/releases/tag/v0.18.0)

[検証契約](docs/cli.ja.md#検証契約)を使うと、Go の入力から必要な情報が抜け落ちていないかを検査し、
外部の前提を証明結果と分けて扱えます。モデルで見つけた反例を Go の試験でも再生できます。

## 状態遷移から法則を発見する

[要求の件数を数える例](examples/discovery/requests.gt) には `initial` と `step` しかありません。
どの操作でも変わらない関係を探し、生成された証明を検査します。

```sh
out=$(mktemp -d)
go4t discover examples/discovery/requests.gt --family conservation --emit-proof "$out/proof"
go4t check "$out/proof"
```

見つかるのは `issued == pending + completed + cancelled` です。`Int` は64ビットで折り返します。
[変更後のモデルとの比較](docs/cli.ja.md#状態遷移から法則を発見する)では、同じ等式を再発見できるかに
頼らず、以前の等式をそのまま検査します。

## 状態が変わっても安全なことを証明する

送信済みの要求が遅れて届いたとき、閉鎖した受信側で値が再び見えてしまわないか。
[遅延書き込みの例](cmd/go4t/testdata/induction/delivery.gt)では、`go4t prove` が
「閉鎖中に保留されている要求は無効化済み」という補助条件を見つけます。
生成した法則は通常の `check` で再検査できます。

```sh
out=$(mktemp -d)
go4t prove cmd/go4t/testdata/induction/delivery.gt --strengthen auto --emit-proof "$out/proof"
go4t check "$out/proof"
```

[無効化を外した例](docs/cli.ja.md#帰納法で安全性を証明する)で、帰納法が通らない場合と、
初期状態から実際に安全条件が破れる場合の違いを確認できます。

ある受信側を閉鎖したとき、別の受信側の無効化が解除されないでしょうか。
[3 系統の保証を組み合わせる例](docs/cli.ja.md#一つのモデルで複数の保証を組み合わせる)では、
系統ごとに補助条件を探し、他の系統の操作を含む全 12 イベントで各保証を検査します。

```sh
go4t prove cmd/go4t/testdata/composition/delivery.gt --composition Delivery --strengthen auto
```

## 世代番号を列挙せずに安全性を証明する

[予約配送モデル](cmd/go4t/testdata/symbolic/reservation/model.gt) は、配送時に予約番号を比較せずに
世代を進めます。なぜ安全なのでしょうか。`go4t prove --engine cegar` は、撤回されていない
配送待ちの要求が `current + 1` を予約していることを見つけ、元モデルに対する法則と証明を生成します。

```sh
model=cmd/go4t/testdata/symbolic/reservation/model.gt
out=$(mktemp -d)
go4t prove "$model" --engine cegar --emit-proof "$out/proof"
go4t check "$out/proof"
go4t prove "$model" --engine cegar --check "$out/proof"
```

最後のコマンドでは、証明が指定したモデルと安全要求に対応していることも確認します。
どちらの再検査にも Z3 や再探索は不要です。
[対応するモデル・上限・反例](docs/cli.ja.md#詳細状態を列挙せずに安全性の証明を探す)

## 人数を決めずに安全性を証明する

同じロックを 2 人が同時に取得することはないでしょうか。
[全員が同じ規則に従う Writer の例](cmd/go4t/testdata/populations/writers.gt)では、
参加者の人数を指定せずに排他性を証明できます。参加者のリストと操作履歴についての
帰納法も、生成した法則を `check` で再検査できます。

```sh
out=$(mktemp -d)
go4t prove cmd/go4t/testdata/populations/writers.gt --population Writers --strengthen auto --emit-proof "$out/proof"
go4t check "$out/proof"
```

参加者の状態は互いに異なっても構いませんが、実行中に人数は変わりません。
[人数を固定した通常探索と対称性削減の比較](docs/cli.ja.md#同じ規則に従う任意個の参加者を検証する)とは、
保証できる範囲が異なります。

## 公開する前に承認されたか

[意図的に壊したモデル](examples/guided/publication/model.gt)は、`Waiting` から直接
`Live` になった場合も承認済みとみなします。最初のコマンドでは状態だけの検査が
通る理由を調べます。次は未承認の `Publish` を検出して終了 1 になります。

```sh
model=examples/guided/publication
go4t explore "$model" --reach Publication --analyze-vacuity --sensitivity
go4t explore "$model" --history PriorApproval
```

[履歴を検査する](docs/cli.ja.md#履歴を検査する) ·
[複数の反例を集めて再生する](docs/cli.ja.md#複数の反例を集める)

## 公開処理を一度でも検証できたか

一度も公開しない実装でも「公開時は承認済み」を満たします。
[公開状態に到達できること](docs/cli.ja.md#条件が実際に成立するか確認)も検査してから、
同じモデルで承認と公開が競合する実行を記録・再生します。

```sh
model=examples/adequacy/publication
out=$(mktemp -d)
go4t explore "$model" --reach Publication
go4t simulate "$model" --scenario Race --seed 42 --emit-evidence "$out/run"
go4t simulate "$model" --replay "$out/run"
```

最初は到達可能な状態すべてを調べます。後の二つが確認するのは明示した操作の一つの
実行順序です。[テスト入力を生成して反例を縮小する](docs/cli.ja.md#入力の生成と反例の再生)。

## 再試行で二重に請求したか

[操作履歴](examples/counterexamples/reservation/double-charge.json)には応答を失った
確定要求があります。その要求が反映された可能性を含めても、残高 80 を説明できる
正しい実行順序はありません。次のコマンドは意図的に終了コード 1 になります。

```sh
dir=examples/counterexamples/reservation
go4t linearize "$dir" --history "$dir/double-charge.json" --shrink prefix
```

[並行履歴の検査・反例の縮小・要求が見逃す変異の調べ方](docs/cli.ja.md#並行履歴を検査する)

## 回収処理はいつか完了するか

リソースの保護を維持していても、再起動のたびに回収計画を失えば削除は終わりません。
完了しない実行例と、それを防ぐのに十分な公平性の仮定を探せます。

```sh
model=controller/finalizer/model
go4t explore "$model" --progress Cleanup --suggest-fairness
go4t explore "$model" --progress Cleanup --fairness declared
```

最初のコマンドは `COUNTEREXAMPLE`（終了コード 1）です。仮定を提案しても判定は
変わりません。2 番目は宣言した仮定のもとで `EXHAUSTIVE` になりますが、実環境が
その仮定を満たすかは別に確認します。
[反例の再生と外部証拠の確認](docs/cli.ja.md#処理がいつか完了するかを調べる)

## 回収処理の検査に必要な状態はどれか

Finalizer の到達可能な 748 状態のうち、`Cleanup` の進行条件で区別できるのは 32 状態です。
小さなモデルを生成し、元モデルと照合してから、回収処理が完了するかを検査できます。

```sh
out=$(mktemp -d)
go4t abstract controller/finalizer/model --preserve-progress Cleanup --emit-model "$out/review"
go4t abstract controller/finalizer/model --preserve-progress Cleanup --check "$out/review"
go4t explore controller/finalizer/model --progress Cleanup --using-abstraction "$out/review" --fairness declared
```

[商モデル](docs/cli.ja.md#保存する情報を指定して商モデルを作る)が保存するのは指定した振る舞いです。
生成時には元モデルを全探索します。抽象化が正確でも、安全性の合格を意味しません。

## Go 実装はモデルどおりに動くか

状態が変わらない操作も含めて、Finalizer モデルの全遷移を通るトレースを生成します。

```sh
out=$(mktemp -d)
go4t explore controller/finalizer/model --conformance Cleanup \
  --coverage transitions --emit-traces "$out/review"
```

`EXHAUSTIVE` はモデルの 11,220 遷移を網羅したという意味です。まだ Controller は
実行していません。[Go のテスト用アダプターで比較](docs/cli.ja.md#モデルと-go-実装を比較する)すると、
観測結果、操作の順序と対象、呼び出し回数の上限を検査できます。全件一致しても、
実装に対する判定は実行した範囲の `TESTED` です。

## 4 本の法則から Kubernetes の Reconciler を生成する

[WebApplication](controller/example/policies/web/policy.gt) では、既存の Go API のフィールドを指定し、
休止、Database 待ち、Secret 待ち、アプリの維持を 4 本の法則で書き分けます。
go4t はこの判断を合成し、共通の制御ルールと組み合わせて検証します。
生成した Reconciler は Go ライブラリを使って依存先を監視し、
ConfigMap・Deployment・Service を管理して `Ready` を報告します。
API 型、Manager、権限はアプリ側で用意します。

生成した Go の判断関数を **172,800 通りの入力**で検査しました。
Kind では、設定を変えると Service の IP を維持したまま Pod が入れ替わりました。
[検証の再現手順と証明の範囲](docs/law-first.ja.md#controller-に使う-4-本の法則)

## Go の関数を一つ検証する

すでに実装があるときはどうでしょう。[この Go 関数](examples/direct-go/policy/decision.go)も同じ公開条件を判定します。
先頭の `//go4t:verify` は、検証する関数を go4t に伝えるコメントです。

```go
//go4t:verify
func canPublish(ready, revoked, confirmed bool) bool {
	if revoked || !ready {
		return false
	}
	return confirmed
}
```

冒頭の例なら、Go のテストで `canPublish(true, true, true)` が `false` を返すことを確かめられます。
本当に守りたいルールはもう少し広く、**許可を取り消したら、準備や確認の状況にかかわらず公開しない**ことです。

このルールを go4t では **法則**（`law`）と呼びます。[別ファイルの `check.gt`](examples/direct-go/check.gt) にこう書きます。

```text
law revokedNeverPublishes(ready Bool, confirmed Bool) {
  canPublish(ready, true, confirmed) == false
} proof {
  auto
}
```

第 2 引数の `true` は「取り消し済み」です。`ready` と `confirmed` は固定していません。
つまり、残りの 2 つがどんな組み合わせでも、答えは `false` でなければなりません。
`auto` は、この法則の証明を go4t に探させる指定です。

### 試す

Go 1.22 以上があれば、このリポジトリのルートで実行できます。上のコードは入力不要です。

```sh
go build -o ./go4t ./cmd/go4t
./go4t check examples/direct-go/...
```

```text
EXTRACTED examples/direct-go/policy:canPublish (not a proof)
```

**この表示で正常です。** `EXTRACTED` は「Go 関数を読み取れた」という報告です。
`not a proof` は、コメントを付けて関数を読み取るだけでは何も証明していない、という意味です。
この例では `check.gt` に書いた 2 つの法則も検証し、どちらも通るので終了コードは 0 です。

なぜ法則が 2 つあるのでしょうか。先ほどの法則だけなら、常に `false` を返す関数でも通ってしまいます。
そこで 2 つ目は、**準備ができ、許可が取り消されておらず、確認も済んだときに限り公開する**と定めています。

**わざと壊してみましょう。** `decision.go` の `if revoked || !ready` を `if !ready` に変えて、もう一度 `check` を実行します。
今度は検証に失敗し、最初の法則に対して次の **反例** が表示されます。

```text
counterexample: ready = true, confirmed = true
```

`revoked` は法則の中で `true` に固定しました。つまり、冒頭の `canPublish(true, true, true)` が
`true` を返してしまう、という指摘です。試したら変更を元に戻してください。

法則で表せることと表せないことは [法則: 扱える範囲と限界](docs/laws.ja.md)、
証明の前提は [検証器が信頼するもの](docs/laws-trust.md)で説明しています。

## 自分の Go プロジェクトで使う

```sh
go install github.com/reoring/go4t/cmd/go4t@v0.18.0
```

インストール先を `PATH` に追加し、対象の Go モジュールで実行します。
まず `go4t analyze ./...` で、どの関数を go4t が読み取れるか調べます。ここではまだ何も証明していません。

| 確かめたいこと | コマンド | 必要なもの |
| --- | --- | --- |
| 判定が別に定めた要件を満たすか | `go4t synth policy.gt --plan auto -o generated.gt` | 平坦な Bool レコードを使う[判定規則と独立した要件](docs/cli.ja.md#判定を自動分割し独立した法則を検査する) |
| リファクタリングで返り値が変わったか | `go4t verify --base HEAD` | HEAD と作業ツリーの差分。注釈は不要 |
| 関数がルールを守るか | `go4t check ./...` | Go 関数の `//go4t:verify` と、別ファイルに書いた法則 |
| API の応答を待つ間に判断の根拠が変わらないか | `go4t freshness policy.gt --go . --func Reconcile` | どの呼び出しで何が変わり得るかを記したファイル |
| 再試行や再起動がどの順で起きると問題になるか | `go4t explore ./...` | [初期状態、イベントごとの変化、守りたい条件](examples/verified-lifecycle/lifecycle.gt) |

`verify` は**変更前と同じ答えを返すか**を調べます。変更前からあるバグは、両方が同じ答えを返す限り見つかりません。
**答え自体が正しいか**を調べるには、先ほどのように `check` で法則を検証します。
どちらも、実際に公開処理が成功したかまでは確認しません。

`verify` は Go パッケージの初期化処理を実行することがあります。信頼できるコードだけを対象にしてください。
[コミット同士の比較、入力範囲の指定、Z3 の利用方法](docs/cli.md#keep-production-code-in-go)も参照してください。

## 判定は正しくても、時刻が古かったら？

接続を開けるのは期限前だけ、とします。[修正前の Go コード](examples/freshness/before/gate.go)は、
現在時刻を読んでから、起動要求が来ていないか問い合わせます。

1. 期限の 1 ナノ秒前に時計を読む。まだ接続を開ける。
2. 問い合わせの応答が期限ちょうどに返る。起動要求はない。
3. 先ほどの判断に従って `Open` を呼ぶ。すでに期限に達しているのに、接続を開いてしまう。

[修正後](examples/freshness/after/gate.go)は、問い合わせの**後**に時計を読みます。
同じタイミングなら、新しい接続を開かずに `Drain` を選びます。
リポジトリのルートで、最初にビルドした `./go4t` を使って両者を比較できます。

```sh
./go4t freshness examples/freshness/deadline.gt \
  --go examples/freshness/after --func Reconcile \
  --against examples/freshness/before
```

| 結果 | 意味 |
| --- | --- |
| `before.verdict: COUNTEREXAMPLE` | 修正前は、問い合わせ中に期限を迎えるとルールが破れる |
| `verdict: EXHAUSTIVE` | 修正後は、指定した前提のもとで関数内の全経路がルールを守る |

go4t は呼び出し順を Go から読み取ります。「問い合わせ中に時計は進んでも、期限は変わらない」という前提は、
人が[ファイルに書いて](examples/freshness/deadline.gt)渡します。
検査できるのは呼び出す時点までです。送信は間に合っても受信が遅れるケースは、[別のモデル](examples/verified-time/time.gt)で検証します。

## 同じ公開ルールを go4t で書く

冒頭の `canPublish(true, true, true)` は、引数の順番を知らないと意味がわかりません。
そこで、許可の状態に `Granted`（許可済み）と `Revoked`（取り消し済み）という名前を付けてみます。
次のコードを `publish.gt` に保存してください。

```go4t
package main

type Permission = Granted | Revoked

func canPublish(ready Bool, permission Permission, confirmed Bool) Bool {
  match permission {
    Granted => ready && confirmed
    Revoked => false
  }
}

law revokedNeverPublishes(ready Bool, confirmed Bool) {
  canPublish(ready, Revoked, confirmed) == false
}

func main() IO[Unit] {
  println(debug(canPublish(true, Revoked, true)))
}
```

```sh
go4t check publish.gt
go4t run publish.gt
```

`check` は法則を証明し、`run` はこの 1 例の答え `false` を表示します。

- `Permission` に `Suspended` を追加すると、`check` が `match` に足りないケースを指摘します。
- `canPublish` は渡された値だけで判断します。画面への出力は `IO[Unit]` を返す `main` が担当します。
- 証明した法則は生成する Go コードには含まれません。[Go から関数を一つだけ呼ぶ例](examples/go-decision-template)もあります。

## テストとどう使い分けるか

今回のように入力が `bool` 3 つなら、Go のテストで全 8 通りを試すのも簡単です。
では、Kubernetes の Pod の所有者一覧に、**何番目であっても** DaemonSet があれば、その Pod を退避対象から外すには？
[この例](examples/node-drain-typed/decide.gt)では、リストの長さや並び順を決めずに、判定関数が DaemonSet を見つけることを証明しています。

証明が保証するのは、法則に書いた範囲だけです。`requires` で前提を付ければ、その前提を満たす入力だけが対象です。
API が正しい所有者一覧を返すか、実際にどの Pod を退避したかは、引き続き結合テストで確かめます。

`verify`、`freshness`、`explore` の結果も、検査の範囲と一緒に読んでください。
`PROVED` は証明が成立したこと、`EXHAUSTIVE` は指定した入力範囲、解析経路、または到達可能な状態をすべて調べたことを表します。
未対応、探索の打ち切り、判定不能は成功ではありません。

## 実例と検証結果

- **判定の自動分割**：以前は手動で分割していた 11 フラグの接続判定を、一つの関数のまま合成・検証できました。生成した Go は 1,024 入力で従来のモデルと一致しました。[分割しない方がよかった理由](docs/adr/0043-observation-planning.md#measured-consequences)
- **生成した置き換え候補**：プレビュー環境を管理するコントローラの 3 関数は、27,677 入力で元の Go と一致し、既存の 27 試験に合格しました。測定した 16 経路すべてでヒープ割り当ては 0 回でした。[測定条件と限界](docs/adr/0041-native-go-synthesis.md#measured-consequences)
- **既存の Go 関数**：Kubernetes 基盤から選んだ 10 関数のうち 9 件を自動抽出できました。元の Go と生成した Go の返り値は計 13,390 入力で一致しました。うち 2 件は比較用のコードが別途必要で、抽出できなかった 1 件は未対応の外部メソッドを呼んでいました。
- **Kubernetes**：[Go にクライアントを残す例](examples/approval-controller)と、[全体を go4t で書いた例](examples/node-drain-typed)があります。後者は 3 時間の試験で 839 回の退避と復旧にすべて成功しました。
- **実行速度**：[ベンチマーク](bench/PERF.md)では、ループ内で永続 `Map` を更新する処理に、同等の Go の 19〜24 倍の時間がかかりました。読み取りだけの処理にこの倍率は当てはまりません。

[検証記録](docs/evaluation.ja.md)には、Go のランダムテスト（`rapid`）との比較や移植の手順をまとめています。

## ドキュメント

| ドキュメント | 内容 |
| --- | --- |
| [法則から Go へ](docs/law-first.ja.md) | AI が書いた法則をレビューし、関数を合成して、生成した Reconciler を試す。 |
| [CLI リファレンス](docs/cli.ja.md) | コマンド、終了コード、[観測した事実の有効期間](docs/cli.ja.md#観測した事実の有効期間)。 |
| [Go 開発者向けチュートリアル](docs/tutorial.md) | Go と比べながら型、I/O、法則を学ぶ。 |
| [初めての合成](docs/synthesis-tutorial.ja.md) | 法則から Go 関数を作り、履歴から生成した Operator をクラスタなしで試す。 |
| [法則](docs/laws.ja.md) | 法則で扱えること、扱えないこと、証明の書き方。 |
| [Go 連携](docs/go-interop.ja.md) | `--emit-go` で Go を生成する。`go:` で Go のパッケージを呼ぶ。 |
| [実行例](examples/README.ja.md) | サンプルごとの実行コマンド。 |
| [言語仕様](SPEC.md)・[標準ライブラリ](docs/stdlib.md) | 文法、型、利用できる関数。 |
| [エディタ設定](editors/README.md)・[エージェント向け手順](skills/go4t-dev/SKILL.md) | VS Code、LSP、コーディングエージェントでの使い方。 |
| [設計上の決定](docs/adr/README.md)・[設計履歴](docs/history/DESIGN.md) | 設計の背景と変更の経緯。 |

**バージョン**：このページの例は [v0.18.0](https://github.com/reoring/go4t/tree/v0.18.0) が対象です。
コンパイラとサンプルは同じ版に固定してください。1.0 までは文法や Go との連携方法が変わることがあります。[既知の制限](SPEC.md#9-known-limitations)

## ライセンス

[Apache License 2.0](LICENSE)

イラストは Renée French 作の [Go Gopher](https://go.dev/blog/gopher)（[CC BY 4.0](https://creativecommons.org/licenses/by/4.0/)）をもとに描きました。
